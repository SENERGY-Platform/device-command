/*
 * Copyright 2026 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

// Command asyncapi-gen writes docs/asyncapi.json, the AsyncAPI 3.0.0 description of the kafka
// topics and the mqtt topics of a gateway that the service reads and writes. The payload schemas
// are reflected from the types the service sends and reads, so a changed message changes the
// document; CI regenerates it and fails on a difference, as for the OpenAPI document.
//
// Topic names are taken from config.json as a file, without the environment variables that
// configuration.Load applies, so that the output does not depend on the shell it runs in.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"log"
	"os"
	"strings"

	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/device-command/pkg/messages"
	"github.com/SENERGY-Platform/device-command/pkg/transport"
	"github.com/SENERGY-Platform/service-commons/pkg/cache/invalidator"
	asyncapi "github.com/swaggest/go-asyncapi/reflector/asyncapi-3.0.0"
	spec "github.com/swaggest/go-asyncapi/spec-3.0.0"
)

const (
	kafkaServer = "kafka"
	mqttServer  = "gateway-mqtt"
)

type generator struct {
	reflector asyncapi.Reflector
	err       error
}

// channel adds a channel under id with the address; parameters name the {placeholders} of the
// address with their description. The id must not contain '/', it ends up in a $ref.
func (this *generator) channel(id string, address string, description string, server string, parameters ...string) spec.Reference {
	return this.reflector.AddChannel(id, func(ch *spec.Channel) {
		ch.WithAddress(address)
		ch.Description = description
		ch.Servers = []spec.Reference{{Ref: "#/servers/" + server}}
		for i := 0; i+1 < len(parameters); i += 2 {
			if ch.Parameters == nil {
				ch.Parameters = map[string]spec.ParameterOrRef{}
			}
			ch.Parameters[parameters[i]] = spec.ParameterOrRef{Parameter: &spec.Parameter{Description: parameters[i+1]}}
		}
	})
}

// operation adds what the service does on a channel: it sends or receives the sample
func (this *generator) operation(action spec.OperationAction, channel spec.Reference, sample any, name string, summary string) {
	if this.err != nil {
		return
	}
	this.err = this.reflector.AddOperation(channel, action, func(m *asyncapi.MessageSample) {
		m.Sample = sample
		m.Name = name
		m.Title = name
	}, func(op *spec.Operation) {
		op.Summary = summary
	})
}

func main() {
	configLocation := flag.String("config", "../config.json", "configuration file whose topic names are documented")
	output := flag.String("o", "asyncapi.json", "file to write")
	flag.Parse()

	config, err := readConfig(*configLocation)
	if err != nil {
		log.Fatal(err)
	}

	g := &generator{}
	doc := &spec.AsyncAPI{}
	doc.UpdateInfo(func(i *spec.Info) {
		i.Title = "Device-Command"
		i.Version = "0.1"
		i.Description = "Kafka topics in the cloud and mqtt topics on a gateway of device-command. Topic names are the defaults of config.json; " +
			"the environment variable that changes one is named in its channel. {placeholders} in addresses are channel parameters."
	})
	doc.AddServer(kafkaServer, func(s *spec.Server) {
		s.Host, s.Protocol = "kafka:9092", "kafka"
		s.Description = "KAFKA_URL; the cloud, with COM_IMPL cloud. The host is an example, config.json leaves it empty."
	})
	doc.AddServer(mqttServer, func(s *spec.Server) {
		s.Host, s.Protocol = "mqtt:1883", "mqtt"
		s.Description = "MGW_MQTT_BROKER; the broker of a gateway with COM_IMPL mgw, shared with the device connectors and other clients. " +
			"The host is an example, config.json leaves it empty."
	})
	g.reflector.Schema = doc
	send, receive := spec.OperationActionSend, spec.OperationActionReceive

	suffix := []string{"topicSuffix", "TOPIC_SUFFIX_FOR_SCALING, empty by default; the deployment sets the pod name, so that every instance reads only the replies to its own commands"}

	// device commands in the cloud
	g.operation(send, g.channel("protocolCommand", "{protocolHandler}",
		"Device commands to the connector of the protocol of the device. The topic is the handler of the protocol; a handler that is an "+
			"http(s) url gets the message as POST instead. The key is the device id. metadata.response_to and metadata.error_to name the "+
			"reply topics, METADATA_RESPONSE_TO and METADATA_ERROR_TO with TOPIC_SUFFIX_FOR_SCALING appended. "+
			"The automation-engine sends the same message to the same connectors.", kafkaServer,
		"protocolHandler", "handler of the protocol of the device, e.g. connector"),
		new(messages.ProtocolMsg), "ProtocolMsg", "send a device command")
	g.operation(receive, g.channel("commandResponse", config.ResponseTopic+"{topicSuffix}",
		"RESPONSE_TOPIC with TOPIC_SUFFIX_FOR_SCALING appended; answers of the connectors, read in the consumer group KAFKA_CONSUMER_GROUP. "+
			"Only task_info.task_id and response.output are read; a message older than one hour is skipped.", kafkaServer,
		suffix...),
		new(messages.ProtocolMsg), "ProtocolMsg", "complete a device command")
	g.operation(receive, g.channel("commandError", config.ErrorTopic+"{topicSuffix}",
		"ERROR_TOPIC with TOPIC_SUFFIX_FOR_SCALING appended; commands a connector could not execute, read in the consumer group "+
			"KAFKA_CONSUMER_GROUP. response.output carries the error. Not read if ERROR_TOPIC is an http(s) url.", kafkaServer,
		suffix...),
		new(messages.ProtocolMsg), "ProtocolMsg", "fail a device command")

	// cache invalidation, every instance reads from the latest offset without a consumer group
	g.operation(receive, g.channel("devices", config.DeviceKafkaTopic,
		"DEVICE_KAFKA_TOPIC; a message with an id clears the cached responses of the device repository that involve the device of that id, "+
			"such as the device itself and lists of devices, in every instance.", kafkaServer),
		new(invalidator.Command), "DeviceCommand", "clear cached responses of the device")
	g.operation(receive, g.channel("deviceGroups", config.DeviceGroupKafkaTopic,
		"DEVICE_GROUP_KAFKA_TOPIC; a message with an id clears the cached responses of the device repository that involve the device group of that id, "+
			"in every instance.", kafkaServer),
		new(invalidator.Command), "DeviceGroupCommand", "clear cached responses of the device group")
	for _, topic := range config.CacheInvalidationAllKafkaTopics {
		g.operation(receive, g.channel(camel(topic), topic,
			"CACHE_INVALIDATION_ALL_KAFKA_TOPICS; any message, whatever its content, clears the whole cache of the device repository in every instance.", kafkaServer),
			new(invalidator.Command), "CacheInvalidation", "clear the cache")
	}

	// device commands on a gateway
	g.operation(send, g.channel("localCommand", "command/{localDeviceId}/{localServiceId}",
		"Device commands to the device connectors of a gateway, QoS 2. command_id is MGW_CORRELATION_ID_PREFIX followed by the task id; "+
			"data is the segment MGW_PROTOCOL_SEGMENT of the marshalled input.", mqttServer,
		"localDeviceId", "local id of the device", "localServiceId", "local id of the service"),
		new(transport.MqttCommand), "MqttCommand", "send a device command")
	g.operation(receive, g.channel("localResponse", "response/{localDeviceId}/{localServiceId}",
		"Answers of the device connectors, subscribed as response/# with QoS 2. An answer whose command_id lacks MGW_CORRELATION_ID_PREFIX "+
			"belongs to another client of the broker, such as the automation-engine, and is ignored.", mqttServer,
		"localDeviceId", "local id of the device", "localServiceId", "local id of the service"),
		new(transport.MqttCommand), "MqttCommand", "complete a device command")
	g.operation(receive, g.channel("localError", "error/command/{commandId}",
		"A command a device connector could not execute, subscribed as error/command/# with QoS 2; the payload is the error text. "+
			"An error whose command id lacks MGW_CORRELATION_ID_PREFIX is ignored.", mqttServer,
		"commandId", "command_id of the command"),
		new(string), "LocalError", "fail a device command")
	if g.err != nil {
		log.Fatal(g.err)
	}

	// operation ids in the style of the channel ids, sendLocalCommand instead of the
	// send:localCommand of the reflector
	operations := map[string]spec.OperationOrRef{}
	for id, op := range doc.Operations {
		action, channel, _ := strings.Cut(id, ":")
		operations[action+capitalize(channel)] = op
	}
	doc.Operations = operations

	raw, err := doc.MarshalJSON()
	if err != nil {
		log.Fatal(err)
	}
	var formatted bytes.Buffer
	if err = json.Indent(&formatted, raw, "", "    "); err != nil {
		log.Fatal(err)
	}
	formatted.WriteString("\n")
	if err = os.WriteFile(*output, formatted.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

func readConfig(location string) (config configuration.Config, err error) {
	file, err := os.ReadFile(location)
	if err != nil {
		return config, err
	}
	err = json.Unmarshal(file, &config)
	return config, err
}

func camel(topic string) string {
	parts := strings.FieldsFunc(topic, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i := 1; i < len(parts); i++ {
		parts[i] = capitalize(parts[i])
	}
	return strings.Join(parts, "")
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
