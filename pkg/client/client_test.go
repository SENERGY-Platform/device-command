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

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/api"
	"github.com/SENERGY-Platform/device-command/pkg/auth"
	"github.com/SENERGY-Platform/device-command/pkg/command"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/device-command/pkg/metrics"
	"github.com/SENERGY-Platform/device-command/pkg/model"
	"github.com/SENERGY-Platform/device-command/pkg/tracing"
	"github.com/golang-jwt/jwt/v5"
)

// fakeCommand records what the handler passed on and answers with fixed results.
type fakeCommand struct {
	mux              sync.Mutex
	timeout          string
	preferEventValue bool
	idempotency      command.Idempotency
	user             string

	commandCode   int
	commandResult interface{}
}

func (this *fakeCommand) Command(_ context.Context, token auth.Token, cmd model.CommandMessage, timeout string, preferEventValue bool) (int, interface{}) {
	this.mux.Lock()
	defer this.mux.Unlock()
	this.timeout, this.preferEventValue, this.user = timeout, preferEventValue, token.GetUserId()
	return this.commandCode, this.commandResult
}

func (this *fakeCommand) Batch(_ context.Context, token auth.Token, batch model.BatchRequest, timeout string, preferEventValue bool, idempotency command.Idempotency) []model.BatchResultElement {
	this.mux.Lock()
	defer this.mux.Unlock()
	this.timeout, this.preferEventValue, this.idempotency, this.user = timeout, preferEventValue, idempotency, token.GetUserId()
	result := []model.BatchResultElement{}
	for _, cmd := range batch {
		result = append(result, model.BatchResultElement{StatusCode: 200, Message: []interface{}{cmd.DeviceId}})
	}
	return result
}

func newTestService(t *testing.T, cmd *fakeCommand) *Client {
	config := configuration.Config{
		RequestUserIdp:                   "jwt",
		OtelEndpoint:                     tracing.Off,
		IdempotencyWindowDefaultDuration: time.Hour,
		IdempotencyWindowMaxDuration:     time.Hour,
		IdempotencyStoreErrorsDefault:    true,
	}
	handler, err := api.NewHandler(config, cmd, metrics.New())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return New(server.URL + "/")
}

func testToken(t *testing.T) string {
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "test-user"}).SignedString([]byte("test"))
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + token
}

var testCommand = model.CommandMessage{
	FunctionId: "urn:infai:ses:controlling-function:on",
	DeviceId:   "lamp",
	ServiceId:  "setOn",
}

func TestCommandReturnsTheResultAndPassesTheOptions(t *testing.T) {
	cmd := &fakeCommand{commandCode: 200, commandResult: []interface{}{13}}
	client := newTestService(t, cmd)

	result, err, code := client.Command(context.Background(), testToken(t), testCommand, Options{Timeout: 15 * time.Second, PreferEventValue: true})

	if err != nil || code != 200 {
		t.Fatal(err, code)
	}
	if !reflect.DeepEqual(result, []interface{}{float64(13)}) {
		t.Error(result)
	}
	if cmd.timeout != "15s" || !cmd.preferEventValue || cmd.user != "test-user" {
		t.Error(cmd.timeout, cmd.preferEventValue, cmd.user)
	}
}

func TestCommandSendsNoOptionsByDefault(t *testing.T) {
	cmd := &fakeCommand{commandCode: 200, commandResult: []interface{}{}}
	client := newTestService(t, cmd)

	_, err, _ := client.Command(context.Background(), testToken(t), testCommand, Options{})

	if err != nil {
		t.Fatal(err)
	}
	if cmd.timeout != "" || cmd.preferEventValue {
		t.Error(cmd.timeout, cmd.preferEventValue)
	}
}

func TestCommandReturnsTheErrorResultWithItsStatus(t *testing.T) {
	cmd := &fakeCommand{commandCode: http.StatusRequestTimeout, commandResult: "timeout"}
	client := newTestService(t, cmd)

	result, err, code := client.Command(context.Background(), testToken(t), testCommand, Options{})

	if err == nil || code != http.StatusRequestTimeout {
		t.Fatal(err, code)
	}
	if result != "timeout" {
		t.Error(result)
	}
}

func TestCommandReportsARejectedRequest(t *testing.T) {
	client := newTestService(t, &fakeCommand{})

	_, err, code := client.Command(context.Background(), testToken(t), model.CommandMessage{DeviceId: "lamp"}, Options{})

	if err == nil || code != http.StatusBadRequest {
		t.Error(err, code)
	}
}

func TestBatchReturnsOneResultPerCommand(t *testing.T) {
	cmd := &fakeCommand{}
	client := newTestService(t, cmd)
	other := testCommand
	other.DeviceId = "other"

	result, err, code := client.Batch(context.Background(), testToken(t), model.BatchRequest{testCommand, other}, BatchOptions{})

	if err != nil || code != 200 {
		t.Fatal(err, code)
	}
	expected := []model.BatchResultElement{
		{StatusCode: 200, Message: []interface{}{"lamp"}},
		{StatusCode: 200, Message: []interface{}{"other"}},
	}
	if !reflect.DeepEqual(result, expected) {
		t.Error(result)
	}
	if cmd.idempotency != (command.Idempotency{}) {
		t.Error("idempotency without a key", cmd.idempotency)
	}
}

func TestBatchPassesTheIdempotencyOptions(t *testing.T) {
	cmd := &fakeCommand{}
	client := newTestService(t, cmd)
	storeErrors := false

	_, err, _ := client.Batch(context.Background(), testToken(t), model.BatchRequest{testCommand}, BatchOptions{
		Options:                Options{Timeout: 10 * time.Second},
		IdempotencyKey:         "batch-1",
		IdempotencyWindow:      30 * time.Minute,
		IdempotencyStoreErrors: &storeErrors,
	})

	if err != nil {
		t.Fatal(err)
	}
	expected := command.Idempotency{Key: "batch-1", Window: 30 * time.Minute, StoreErrors: false}
	if cmd.idempotency != expected || cmd.timeout != "10s" {
		t.Error(cmd.idempotency, cmd.timeout)
	}
}

func TestBatchLeavesUnsetIdempotencyOptionsToTheService(t *testing.T) {
	cmd := &fakeCommand{}
	client := newTestService(t, cmd)

	_, err, _ := client.Batch(context.Background(), testToken(t), model.BatchRequest{testCommand}, BatchOptions{IdempotencyKey: "batch-1"})

	if err != nil {
		t.Fatal(err)
	}
	expected := command.Idempotency{Key: "batch-1", Window: time.Hour, StoreErrors: true}
	if cmd.idempotency != expected {
		t.Error(cmd.idempotency)
	}
}

func TestBatchReportsARejectedRequest(t *testing.T) {
	client := newTestService(t, &fakeCommand{})

	_, err, code := client.Batch(context.Background(), testToken(t), model.BatchRequest{testCommand}, BatchOptions{IdempotencyKey: "batch-1", IdempotencyWindow: 2 * time.Hour})

	if err == nil || code != http.StatusBadRequest {
		t.Error(err, code)
	}
}

func TestRequestWithoutServiceReturnsCodeZero(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client := New(server.URL)

	_, err, code := client.Batch(context.Background(), "", model.BatchRequest{testCommand}, BatchOptions{})

	if err == nil || code != 0 {
		t.Error(err, code)
	}
}
