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
	"sync"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/service-commons/pkg/kafka"
	"github.com/SENERGY-Platform/service-commons/pkg/testing/docker"
)

func TestTopicPublisherWritesAfterItsParentContextEnded(t *testing.T) {
	wg := &sync.WaitGroup{}
	defer wg.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kafkaUrl, err := docker.Kafka(ctx, wg)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	config := configuration.Config{KafkaUrl: kafkaUrl, InitTopics: true, PartitionNum: 1, ReplicationFactor: 1}

	parent, cancelParent := context.WithCancel(ctx)
	publisher, err := NewTopicPublisher(parent, config, "publisher-test")
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 1)
	err = kafka.NewConsumer(ctx, kafka.Config{KafkaUrl: kafkaUrl, ConsumerGroup: "publisher-test", StartOffset: kafka.FirstOffset, InitTopic: true}, "publisher-test", func(msg []byte) error {
		received <- string(msg)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	cancelParent()
	if err := publisher.Publish("key", []byte("after-parent-end")); err != nil {
		t.Fatalf("publish after the end of the parent context: %v", err)
	}
	select {
	case msg := <-received:
		if msg != "after-parent-end" {
			t.Error(msg)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("message not received")
	}

	publisher.Close()
	if err := publisher.Publish("key", []byte("after-close")); err == nil {
		t.Error("expected an error for a publish after Close")
	}
}
