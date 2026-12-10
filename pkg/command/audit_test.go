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

package command

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/command/execution"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	model "github.com/SENERGY-Platform/models/go/models"
	"github.com/SENERGY-Platform/service-commons/pkg/jwt"
)

type nopPublisher struct{}

func (nopPublisher) Publish(string, []byte) error { return nil }

func meterService(value string) model.Service {
	return model.Service{Id: "s", Attributes: []model.Attribute{{Key: "senergy/meter-reading", Value: value}}}
}

func TestAuditsExecution(t *testing.T) {
	controlling := model.Function{Id: testControllingFunctionId}
	measuring := model.Function{Id: testMeasuringFunctionId}
	tests := []struct {
		name      string
		mode      string
		comImpl   string
		publisher ExecutionPublisher
		service   model.Service
		function  model.Function
		expected  bool
	}{
		{name: "meter-reading is the default and selects a service with the attribute", service: meterService("true"), function: controlling, publisher: nopPublisher{}, expected: true},
		{name: "meter-reading skips a service without the attribute", service: model.Service{Id: "s"}, function: controlling, publisher: nopPublisher{}},
		{name: "meter-reading skips a service whose attribute is not true", service: meterService("false"), function: controlling, publisher: nopPublisher{}},
		{name: "all selects a service without the attribute", mode: "all", service: model.Service{Id: "s"}, function: controlling, publisher: nopPublisher{}, expected: true},
		{name: "off selects nothing", mode: "off", service: meterService("true"), function: controlling, publisher: nopPublisher{}},
		{name: "a gateway selects nothing", mode: "all", comImpl: "mgw", service: meterService("true"), function: controlling, publisher: nopPublisher{}},
		{name: "reading a value is not reported", mode: "all", service: meterService("true"), function: measuring, publisher: nopPublisher{}},
		{name: "without a publisher nothing is reported", mode: "all", service: meterService("true"), function: controlling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &Command{config: configuration.Config{AuditCommands: tt.mode, ComImpl: tt.comImpl}, executions: tt.publisher}
			if actual := cmd.auditsExecution(tt.service, tt.function); actual != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, actual)
			}
		})
	}
}

func TestExecutionResult(t *testing.T) {
	t.Run("keeps the output of a success as value", func(t *testing.T) {
		result := executionResult(200, 12.5)
		if result.Code != 200 || result.Value != 12.5 || result.Message != "" {
			t.Errorf("%#v", result)
		}
	})
	t.Run("keeps an error text as message", func(t *testing.T) {
		result := executionResult(408, "timeout")
		if result.Code != 408 || result.Message != "timeout" || result.Value != nil {
			t.Errorf("%#v", result)
		}
	})
	t.Run("encodes the error output of a connector as message", func(t *testing.T) {
		result := executionResult(500, map[string]string{"data": "failed"})
		if result.Code != 500 || result.Message != `{"data":"failed"}` {
			t.Errorf("%#v", result)
		}
	})
}

func TestMatchingVariables(t *testing.T) {
	service := testService("s", "inside_air")
	isTestMeasuring := func(id string) bool { return id == testMeasuringFunctionId }

	t.Run("finds the nested variable of the function", func(t *testing.T) {
		if actual := matchingVariables(service.Outputs, isTestMeasuring, testNodes("air")); len(actual) != 1 {
			t.Error(actual)
		}
	})
	t.Run("finds none for another aspect", func(t *testing.T) {
		if actual := matchingVariables(service.Outputs, isTestMeasuring, testNodes("device")); len(actual) != 0 {
			t.Error(actual)
		}
	})
	t.Run("counts every matching variable", func(t *testing.T) {
		doubled := append(append([]model.Content{}, service.Outputs...), service.Outputs...)
		if actual := matchingVariables(doubled, isTestMeasuring, nil); len(actual) != 2 {
			t.Error(actual)
		}
	})
}

func TestRequestIdIsKeptWithinAContext(t *testing.T) {
	ctx := ensureRequestId(context.Background())
	id := requestIdFromContext(ctx)
	if id == "" {
		t.Fatal("expected a generated request id")
	}
	if again := requestIdFromContext(ensureRequestId(ctx)); again != id {
		t.Errorf("request id changed from %q to %q", id, again)
	}
	if named := requestIdFromContext(ensureRequestId(ContextWithRequestId(context.Background(), "mine"))); named != "mine" {
		t.Errorf("got %q", named)
	}
}

type recordingPublisher struct {
	mux  sync.Mutex
	keys []string
}

func (this *recordingPublisher) Publish(key string, _ []byte) error {
	this.mux.Lock()
	defer this.mux.Unlock()
	this.keys = append(this.keys, key)
	return nil
}

func (this *recordingPublisher) published() []string {
	this.mux.Lock()
	defer this.mux.Unlock()
	return append([]string{}, this.keys...)
}

const unitTestToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ0ZXN0T3duZXIifQ.YQ"

func TestPublishExecutionQueue(t *testing.T) {
	token, err := jwt.Parse(unitTestToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("drops a message if the queue is full", func(t *testing.T) {
		cmd := &Command{executionQueue: make(chan queuedExecution, 1)}
		cmd.publishExecution(token, "r", time.Now(), "t1", execution.Execution{DeviceId: "d1"}, nil)
		cmd.publishExecution(token, "r", time.Now(), "t2", execution.Execution{DeviceId: "d2"}, nil)
		if len(cmd.executionQueue) != 1 {
			t.Errorf("expected 1 queued message, got %v", len(cmd.executionQueue))
		}
		if first := <-cmd.executionQueue; first.taskId != "t1" {
			t.Errorf("expected the first message to stay queued, got %v", first.taskId)
		}
	})
	t.Run("the worker writes the queued messages and works off the queue when the context ends", func(t *testing.T) {
		publisher := &recordingPublisher{}
		ctx, cancel := context.WithCancel(context.Background())
		wg := &sync.WaitGroup{}
		cmd := New(configuration.Config{}, Dependencies{Executions: publisher, Context: ctx, WaitGroup: wg})
		cmd.publishExecution(token, "r", time.Now(), "t1", execution.Execution{DeviceId: "d1"}, nil)
		cmd.publishExecution(token, "r", time.Now(), "t2", execution.Execution{DeviceId: "d2"}, nil)
		cancel()
		wg.Wait()
		if keys := publisher.published(); len(keys) != 2 {
			t.Errorf("expected both messages, got %v", keys)
		}
	})
}

func TestFilterServicesReturnsAServiceIdOnce(t *testing.T) {
	services := []model.Service{testService("s", "air"), testService("s", "air")}
	if actual := serviceIds(filterServices(testMeasuringFunctionId, nil, services)); !equalStrings(actual, []string{"s"}) {
		t.Error(actual)
	}
}
