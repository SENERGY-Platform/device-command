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

package transport

import (
	"context"
	"errors"

	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/service-commons/pkg/kafka"
)

// TopicPublisher writes messages with a key to one kafka topic.
type TopicPublisher struct {
	producer *kafka.Producer
	cancel   context.CancelFunc
}

// NewTopicPublisher creates the topic with init_topics, if it is missing, and connects a producer.
// The topic keeps the retention of kafka_topic_configs, and is not compacted.
//
// The producer does not end with ctx: the caller may still have messages to write when its context
// ends. It ends with Close, which the caller calls after the last Publish.
func NewTopicPublisher(ctx context.Context, config configuration.Config, topic string) (*TopicPublisher, error) {
	if !isSet(config.KafkaUrl) {
		return nil, errors.New("missing kafka_url")
	}
	if config.InitTopics {
		err := initTopics(config.KafkaUrl, config.KafkaTopicConfigs, int(config.PartitionNum), int(config.ReplicationFactor), topic)
		if err != nil {
			return nil, err
		}
	}
	producerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	producer, err := kafka.NewProducer(producerCtx, kafka.Config{KafkaUrl: config.KafkaUrl}, topic)
	if err != nil {
		cancel()
		return nil, err
	}
	return &TopicPublisher{producer: producer, cancel: cancel}, nil
}

// Close ends the producer; Publish fails afterwards.
func (this *TopicPublisher) Close() {
	this.cancel()
}

func (this *TopicPublisher) Publish(key string, value []byte) error {
	return this.producer.Produce(key, value)
}
