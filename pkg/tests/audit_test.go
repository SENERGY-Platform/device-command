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

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg"
	devicecommand "github.com/SENERGY-Platform/device-command/pkg/client"
	"github.com/SENERGY-Platform/device-command/pkg/command"
	"github.com/SENERGY-Platform/device-command/pkg/command/execution"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/device-command/pkg/messages"
	"github.com/SENERGY-Platform/device-command/pkg/tracing"
	"github.com/SENERGY-Platform/device-repository/v3/lib/client"
	devicerepomodel "github.com/SENERGY-Platform/device-repository/v3/lib/model"
	model "github.com/SENERGY-Platform/models/go/models"
)

const (
	auditSetBrightness = "urn:infai:ses:controlling-function:6ce74d6d-7acb-40b7-aac7-49daca214e85"
	auditGetBrightness = "urn:infai:ses:measuring-function:c51a6ea5-90c3-4223-9052-6fe4136386cd"
	auditBrightnessChr = "urn:infai:ses:characteristic:72b624b5-6edc-4ec4-9ad9-fa00b39915c0"
	auditLighting      = "urn:infai:ses:aspect:a7470d73-dde3-41fc-92bd-f16bb28f2da6"
	auditProtocolId    = "urn:infai:ses:protocol:audit-test"
	auditSegmentId     = "urn:infai:ses:protocol-segment:audit-test"
	auditHandlerTopic  = "audit-connector"
	auditSilentDevice  = "audit-silent" //the connector mock does not answer this device
)

func auditVariable(id string, functionId string) model.ContentVariable {
	return model.ContentVariable{
		Id:   id + "-root",
		Name: "struct",
		Type: model.Structure,
		SubContentVariables: []model.ContentVariable{{
			Id:               id,
			Name:             "brightness",
			Type:             model.Integer,
			CharacteristicId: auditBrightnessChr,
			FunctionId:       functionId,
			AspectIds:        []string{auditLighting},
		}},
	}
}

func auditSetService(id string, attributes []model.Attribute) model.Service {
	return model.Service{
		Id: id, LocalId: id, Name: id, Interaction: model.REQUEST, ProtocolId: auditProtocolId,
		Inputs:     []model.Content{{Id: id + "-in", ContentVariable: auditVariable(id+"-in-var", auditSetBrightness), Serialization: model.JSON, ProtocolSegmentId: auditSegmentId}},
		Attributes: attributes,
	}
}

func auditGetService(id string) model.Service {
	return model.Service{
		Id: id, LocalId: id, Name: id, Interaction: model.EVENT, ProtocolId: auditProtocolId,
		Outputs: []model.Content{{Id: id + "-out", ContentVariable: auditVariable(id+"-out-var", auditGetBrightness), Serialization: model.JSON, ProtocolSegmentId: auditSegmentId}},
	}
}

var auditMeterAttribute = []model.Attribute{{Key: "senergy/meter-reading", Value: "true", Origin: "test"}}

// the device types: a meter with one measuring service, one with two (ambiguous), and a plain
// device whose set service is no meter reading
var auditDeviceTypes = []model.DeviceType{
	{Id: "audit-type-meter", Name: "meter", Services: []model.Service{auditSetService("audit-set", auditMeterAttribute), auditGetService("audit-get")}},
	{Id: "audit-type-ambiguous", Name: "ambiguous", Services: []model.Service{auditSetService("audit-set-ambiguous", auditMeterAttribute), auditGetService("audit-get-a"), auditGetService("audit-get-b")}},
	{Id: "audit-type-plain", Name: "plain", Services: []model.Service{auditSetService("audit-set-plain", nil), auditGetService("audit-get-plain")}},
}

var auditDevices = []model.Device{
	{Id: "audit-meter-1", LocalId: "audit-meter-1", Name: "meter 1", DeviceTypeId: "audit-type-meter"},
	{Id: "audit-meter-2", LocalId: "audit-meter-2", Name: "meter 2", DeviceTypeId: "audit-type-meter"},
	{Id: auditSilentDevice, LocalId: auditSilentDevice, Name: "silent", DeviceTypeId: "audit-type-meter"},
	{Id: "audit-ambiguous", LocalId: "audit-ambiguous", Name: "ambiguous", DeviceTypeId: "audit-type-ambiguous"},
	{Id: "audit-plain", LocalId: "audit-plain", Name: "plain", DeviceTypeId: "audit-type-plain"},
}

// auditEnv starts the service with a connector mock and a consumer of the execution topic.
type auditEnv struct {
	config configuration.Config
	mux    sync.Mutex
	msgs   []execution.Message
}

func startAuditEnv(t *testing.T, ctx context.Context, wg *sync.WaitGroup, mode string) *auditEnv {
	t.Helper()
	config, err := configuration.Load("../../config.json")
	if err != nil {
		t.Fatal(err)
	}
	config.OtelEndpoint = tracing.Off //no collector in the tests
	config.Debug = true
	config.InitTopics = true
	config.AuditCommands = mode
	config.ServerPort, err = GetFreePort()
	if err != nil {
		t.Fatal(err)
	}
	config, err = timescaleCloudEnv(config, ctx, wg, map[string]map[string]map[string]interface{}{
		"audit-meter-1":   {"audit-get": {"struct": map[string]interface{}{"brightness": 40}}},
		"audit-meter-2":   {"audit-get": {"struct": map[string]interface{}{"brightness": 41}}},
		auditSilentDevice: {"audit-get": {"struct": map[string]interface{}{"brightness": 42}}},
		"audit-plain":     {"audit-get-plain": {"struct": map[string]interface{}{"brightness": 43}}},
		"audit-ambiguous": {
			"audit-get-a": {"struct": map[string]interface{}{"brightness": 44}},
			"audit-get-b": {"struct": map[string]interface{}{"brightness": 45}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	config, c, db, err := iotEnv(config, ctx, wg, export1)
	if err != nil {
		t.Fatal(err)
	}
	err = db.SetProtocol(ctx, model.Protocol{Id: auditProtocolId, Name: "audit", Handler: auditHandlerTopic, ProtocolSegments: []model.ProtocolSegment{{Id: auditSegmentId, Name: "data"}}}, NilCallback[model.Protocol])
	if err != nil {
		t.Fatal(err)
	}
	for _, deviceType := range auditDeviceTypes {
		err = db.SetDeviceType(ctx, deviceType, NilCallback[model.DeviceType])
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, device := range auditDevices {
		err = db.SetDevice(ctx, devicerepomodel.DeviceWithConnectionState{Device: device}, func(old devicerepomodel.DeviceWithConnectionState, new devicerepomodel.DeviceWithConnectionState) error {
			_, err, _ := c.GetPermissionsClient().SetPermission(client.InternalAdminToken, "devices", new.Id, client.ResourcePermissions{
				UserPermissions: map[string]client.PermissionsMap{"testOwner": {Read: true, Write: true, Execute: true, Administrate: true}},
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	err = db.SetDeviceGroup(ctx, model.DeviceGroup{Id: "audit-group", DeviceIds: []string{"audit-meter-1", "audit-meter-2"}}, func(dg model.DeviceGroup, user string) error {
		_, err, _ := c.GetPermissionsClient().SetPermission(client.InternalAdminToken, "device-groups", dg.Id, client.ResourcePermissions{
			UserPermissions: map[string]client.PermissionsMap{user: {Read: true, Write: true, Execute: true, Administrate: true}},
		})
		return err
	}, "testOwner")
	if err != nil {
		t.Fatal(err)
	}

	config, err = kafkaEnv(config, ctx, wg)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)

	env := &auditEnv{}
	producer := newTestProducer(ctx, config.KafkaUrl)
	err = testConsumer(ctx, config.KafkaUrl, "test-audit-connector-mock", auditHandlerTopic, func(msg []byte) error {
		message := messages.ProtocolMsg{}
		if err := json.Unmarshal(msg, &message); err != nil {
			t.Error(err)
			return nil
		}
		if message.Metadata.Device.Id == auditSilentDevice {
			return nil
		}
		resp, err := json.Marshal(message)
		if err != nil {
			t.Error(err)
			return nil
		}
		if err := producer.ProduceWithKey(message.Metadata.ResponseTo, "key", string(resp)); err != nil {
			t.Error(err)
		}
		return nil
	}, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}

	config.ComImpl = "cloud"
	config.MarshallerImpl = "mgw"
	config.IotImpl = "cloud"
	config.TimescaleImpl = "cloud"
	err = pkg.Start(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	env.config = config

	//after pkg.Start, which creates the topic as a topic with expiry
	err = testConsumer(ctx, config.KafkaUrl, "test-audit-executions", config.GetExecutionTopic(), func(msg []byte) error {
		message := execution.Message{}
		if err := json.Unmarshal(msg, &message); err != nil {
			t.Error(err)
			return nil
		}
		env.mux.Lock()
		defer env.mux.Unlock()
		env.msgs = append(env.msgs, message)
		return nil
	}, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	return env
}

func (this *auditEnv) all() []execution.Message {
	this.mux.Lock()
	defer this.mux.Unlock()
	return append([]execution.Message{}, this.msgs...)
}

func (this *auditEnv) forDevice(deviceId string) (result []execution.Message) {
	for _, msg := range this.all() {
		if msg.Execution.DeviceId == deviceId {
			result = append(result, msg)
		}
	}
	return result
}

// waitForDevice waits for count messages of the device and returns them.
func (this *auditEnv) waitForDevice(t *testing.T, deviceId string, count int) []execution.Message {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if msgs := this.forDevice(deviceId); len(msgs) >= count {
			return msgs
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("expected %v execution messages of %v, got %v", count, deviceId, this.forDevice(deviceId))
	return nil
}

// assertNone gives a message that is not to come time to arrive.
func (this *auditEnv) assertNone(t *testing.T, deviceId string) {
	t.Helper()
	time.Sleep(3 * time.Second)
	if msgs := this.forDevice(deviceId); len(msgs) > 0 {
		t.Errorf("unexpected execution messages of %v: %#v", deviceId, msgs)
	}
}

func auditSet(deviceId string, serviceId string, input int) command.CommandMessage {
	return command.CommandMessage{FunctionId: auditSetBrightness, DeviceId: deviceId, ServiceId: serviceId, Input: input, AspectIds: []string{auditLighting}}
}

func TestAuditCommands(t *testing.T) {
	wg := &sync.WaitGroup{}
	defer wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := startAuditEnv(t, ctx, wg, "")

	t.Run("reports a meter reading with the previous value and its time", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, auditSet("audit-meter-1", "audit-set", 55), devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		msgs := env.waitForDevice(t, "audit-meter-1", 1)
		if len(msgs) != 1 {
			t.Fatal(msgs)
		}
		msg := msgs[0]
		if msg.Command != "EXECUTE" || msg.Id == "" {
			t.Error(msg)
		}
		e := msg.Execution
		if e.ServiceId != "audit-set" || e.FunctionId != auditSetBrightness || e.CharacteristicId != auditBrightnessChr || e.Input != float64(55) || e.Result.Code != 200 || e.Result.Message != "" {
			t.Errorf("%#v", e)
		}
		if len(e.AspectIds) != 1 || e.AspectIds[0] != auditLighting {
			t.Errorf("%#v", e.AspectIds)
		}
		if msg.Audit.Actor.Id != "testOwner" || msg.Audit.Actor.Type != model.AuditActorUser || msg.Audit.RequestId == "" || msg.Audit.Time.IsZero() {
			t.Errorf("%#v", msg.Audit)
		}
		if msg.Previous == nil || msg.Previous.ServiceId != "audit-get" || msg.Previous.Time == nil || !msg.Previous.Time.Equal(time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)) {
			t.Fatalf("%#v", msg.Previous)
		}
		assertJson(t, `{"struct":{"brightness":40}}`, msg.Previous.Value)
	})

	t.Run("reports a timeout with code 408", func(t *testing.T) {
		_, _, code := testClient(env.config).Command(ctx, testToken, auditSet(auditSilentDevice, "audit-set", 7), devicecommand.Options{Timeout: time.Second})
		if code != 408 {
			t.Fatal(code)
		}
		msgs := env.waitForDevice(t, auditSilentDevice, 1)
		if msgs[0].Execution.Result.Code != 408 || msgs[0].Execution.Result.Message != "timeout" || msgs[0].Execution.Result.Value != nil {
			t.Errorf("%#v", msgs[0].Execution.Result)
		}
		if msgs[0].Previous == nil {
			t.Error("the previous value is read for a command that timed out too")
		}
	})

	t.Run("reports nothing for a service without the meter reading attribute", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, auditSet("audit-plain", "audit-set-plain", 5), devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		env.assertNone(t, "audit-plain")
	})

	t.Run("reports previous null if the measuring service is ambiguous", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, auditSet("audit-ambiguous", "audit-set-ambiguous", 5), devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		msgs := env.waitForDevice(t, "audit-ambiguous", 1)
		if msgs[0].Previous != nil || msgs[0].Execution.Result.Code != 200 {
			t.Errorf("%#v", msgs[0])
		}
	})

	t.Run("reports a group command once per device with the same request id", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, command.CommandMessage{FunctionId: auditSetBrightness, GroupId: "audit-group", Input: 66, AspectIds: []string{auditLighting}}, devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		first := env.waitForDevice(t, "audit-meter-1", 2)
		second := env.waitForDevice(t, "audit-meter-2", 1)
		if len(second) != 1 || len(first) != 2 {
			t.Fatal(first, second)
		}
		groupFirst := first[1]
		if groupFirst.Execution.Input != float64(66) || second[0].Execution.Input != float64(66) {
			t.Error(groupFirst, second[0])
		}
		if groupFirst.Audit.RequestId == "" || groupFirst.Audit.RequestId != second[0].Audit.RequestId {
			t.Errorf("request ids %q and %q", groupFirst.Audit.RequestId, second[0].Audit.RequestId)
		}
		if groupFirst.Id == second[0].Id {
			t.Error("each sub command has its own task id")
		}
		if second[0].Previous == nil || second[0].Previous.Value == nil {
			t.Errorf("%#v", second[0].Previous)
		}
	})

	t.Run("takes the request id of the X-Request-Id header", func(t *testing.T) {
		before := len(env.forDevice("audit-meter-2"))
		body, _ := json.Marshal(auditSet("audit-meter-2", "audit-set", 9))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost:"+env.config.ServerPort+"/commands?timeout=15s", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", testToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-Id", "request-from-caller")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode)
		}
		msgs := env.waitForDevice(t, "audit-meter-2", before+1)
		if msgs[len(msgs)-1].Audit.RequestId != "request-from-caller" {
			t.Errorf("%#v", msgs[len(msgs)-1].Audit)
		}
	})
}

func TestAuditCommandsAll(t *testing.T) {
	wg := &sync.WaitGroup{}
	defer wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := startAuditEnv(t, ctx, wg, "all")

	t.Run("reports a command of a service without the meter reading attribute", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, auditSet("audit-plain", "audit-set-plain", 5), devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		msgs := env.waitForDevice(t, "audit-plain", 1)
		if msgs[0].Previous == nil || msgs[0].Previous.ServiceId != "audit-get-plain" {
			t.Errorf("%#v", msgs[0].Previous)
		}
	})
}

func TestAuditCommandsOff(t *testing.T) {
	wg := &sync.WaitGroup{}
	defer wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := startAuditEnv(t, ctx, wg, "off")

	t.Run("reports nothing", func(t *testing.T) {
		_, err, code := testClient(env.config).Command(ctx, testToken, auditSet("audit-meter-1", "audit-set", 55), devicecommand.Options{Timeout: testCommandTimeout})
		if err != nil || code != 200 {
			t.Fatal(code, err)
		}
		env.assertNone(t, "audit-meter-1")
	})
}
