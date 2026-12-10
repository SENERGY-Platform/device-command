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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/auth"
	"github.com/SENERGY-Platform/device-command/pkg/command/execution"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/device-command/pkg/lastvalue"
	model "github.com/SENERGY-Platform/models/go/models"
	"github.com/google/uuid"
)

// ExecutionPublisher writes the message of an executed command to the execution topic.
type ExecutionPublisher interface {
	Publish(key string, value []byte) error
}

// previousBudget limits the whole lookup of the value before a command, the search of the
// measuring service and the read of its last message together, as it delays the command.
const previousBudget = 3 * time.Second

type requestIdKey struct{}

// ContextWithRequestId returns a context whose commands are reported with the given request id, so
// that the commands of one http request can be connected.
func ContextWithRequestId(ctx context.Context, requestId string) context.Context {
	return context.WithValue(ctx, requestIdKey{}, requestId)
}

func requestIdFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIdKey{}).(string)
	return id
}

// ensureRequestId keeps the request id of ctx, or adds a new one.
func ensureRequestId(ctx context.Context) context.Context {
	if requestIdFromContext(ctx) != "" {
		return ctx
	}
	return ContextWithRequestId(ctx, uuid.NewString())
}

// auditsExecution reports whether a command is reported for the audit-log. Only commands that
// change something are: reading a value with a measuring function is not.
func (this *Command) auditsExecution(service model.Service, function model.Function) bool {
	if this.executions == nil || !isControllingFunction(function) {
		return false
	}
	switch this.config.AuditCommandsMode() {
	case configuration.AuditCommandsAll:
		return true
	case configuration.AuditCommandsMeterReading:
		for _, attribute := range service.Attributes {
			if attribute.Key == configuration.MeterReadingAttribute && attribute.Value == "true" {
				return true
			}
		}
	}
	return false
}

// previousValue reads the last message of the measuring service of the device. That is the service
// with exactly one output variable that has a measuring function of the concept of the controlling
// function and serves the aspects of the command. It returns nil if there is none or more than one,
// or if the value cannot be read: a command does not fail because of it.
//
// It has to run before the command is sent, as the device may answer with a new value right away.
func (this *Command) previousValue(ctx context.Context, token auth.Token, device model.Device, function model.Function, aspectNodes []model.AspectNode) *execution.Previous {
	logger := this.config.GetLogger().With("device_id", device.Id, "function_id", function.Id)
	if function.ConceptId == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, previousBudget)
	defer cancel()
	service, ok, err := this.findMeasuringService(ctx, token, device, function.ConceptId, aspectNodes)
	if err != nil {
		logger.Warn("unable to find the measuring service for the previous value of an audited command", "error", err)
		return nil
	}
	if !ok {
		logger.Info("measuring service for the previous value of an audited command is missing or ambiguous")
		return nil
	}
	protocol, err := this.repo.GetProtocol(ctx, token.Jwt(), service.ProtocolId)
	if err != nil {
		logger.Warn("unable to load the protocol for the previous value of an audited command", "error", err)
		return nil
	}
	remaining := previousBudget
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline)
	}
	message, err := this.lastValues.LastMessage(ctx, token, device, service, protocol, remaining)
	if err != nil {
		if !errors.Is(err, lastvalue.ErrMissing) {
			logger.Warn("unable to read the previous value of an audited command", "error", err)
		}
		return nil
	}
	result := &execution.Previous{ServiceId: service.Id, Value: message.Value}
	if parsed, err := time.Parse(time.RFC3339Nano, message.Time); err == nil {
		result.Time = &parsed
	}
	return result
}

func (this *Command) findMeasuringService(ctx context.Context, token auth.Token, device model.Device, conceptId string, aspectNodes []model.AspectNode) (service model.Service, ok bool, err error) {
	deviceType, err := this.repo.GetDeviceType(ctx, token.Jwt(), device.DeviceTypeId)
	if err != nil {
		return service, false, err
	}
	conceptOfFunction := map[string]string{}
	isFunction := func(id string) bool {
		if !isMeasuringFunctionId(id) {
			return false
		}
		concept, known := conceptOfFunction[id]
		if !known {
			function, temp := this.repo.GetFunction(ctx, id)
			if temp != nil {
				err = temp
				return false
			}
			concept = function.ConceptId
			conceptOfFunction[id] = concept
		}
		return concept == conceptId
	}
	matches := 0
	for _, candidate := range deviceType.Services {
		count := len(matchingVariables(candidate.Outputs, isFunction, aspectNodes))
		if err != nil {
			return service, false, err
		}
		if count > 0 {
			service = candidate
		}
		matches += count
	}
	return service, matches == 1, nil
}

// executionQueueSize bounds the executions waiting for the producer.
const executionQueueSize = 1000

// executionDrainTimeout is how long the queue is worked off when the service ends.
const executionDrainTimeout = 2 * time.Second

type queuedExecution struct {
	key    string
	value  []byte
	taskId string
}

// runExecutionWorker writes the queued executions one by one. When ctx ends it works off what is
// queued for executionDrainTimeout, and drops the rest; the producer may already be closed by
// then, which is logged per message.
func (this *Command) runExecutionWorker(ctx context.Context, wg *sync.WaitGroup) {
	if wg != nil {
		defer wg.Done()
	}
	for {
		select {
		case item := <-this.executionQueue:
			this.writeExecution(item)
		case <-ctx.Done():
			deadline := time.Now().Add(executionDrainTimeout)
			for {
				select {
				case item := <-this.executionQueue:
					if time.Now().After(deadline) {
						this.config.GetLogger().Error("execution message dropped on shutdown", "task_id", item.taskId, "device_id", item.key)
						continue
					}
					this.writeExecution(item)
				default:
					return
				}
			}
		}
	}
}

func (this *Command) writeExecution(item queuedExecution) {
	err := this.executions.Publish(item.key, item.value)
	if err != nil {
		this.config.GetLogger().Error("unable to publish the execution message", "error", err, "task_id", item.taskId, "device_id", item.key)
	}
}

// publishExecution reports a command, without delaying the caller: the result of the command does
// not depend on it. The message is queued for a worker; a full queue drops it, and a failure is
// logged only.
func (this *Command) publishExecution(token auth.Token, requestId string, issued time.Time, taskId string, exec execution.Execution, previous *execution.Previous) {
	actor, err := model.AuditActorFromJwt(token.Jwt())
	if err != nil {
		this.config.GetLogger().Warn("unable to read the actor of a command from its token", "error", err)
		actor = model.AuditActor{Id: token.GetUserId(), Type: model.AuditActorUser}
	}
	msg := execution.Message{
		Command:   execution.CommandExecute,
		Id:        taskId,
		Execution: exec,
		Audit:     model.AuditInfo{Time: issued.UTC(), Actor: actor, RequestId: requestId},
		Previous:  previous,
	}
	value, err := json.Marshal(msg)
	if err != nil {
		this.config.GetLogger().Error("unable to marshal the execution message", "error", err, "task_id", taskId)
		return
	}
	select {
	case this.executionQueue <- queuedExecution{key: exec.DeviceId, value: value, taskId: taskId}:
	default:
		this.config.GetLogger().Error("execution queue is full, execution message dropped", "task_id", taskId, "device_id", exec.DeviceId)
	}
}

// executionResult describes the answer of a command: the output on success, otherwise the error text.
func executionResult(code int, resp interface{}) execution.Result {
	if code == http.StatusOK {
		return execution.Result{Code: code, Value: resp}
	}
	switch text := resp.(type) {
	case string:
		return execution.Result{Code: code, Message: text}
	case nil:
		return execution.Result{Code: code}
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return execution.Result{Code: code, Message: fmt.Sprintf("%v", resp)}
	}
	return execution.Result{Code: code, Message: string(encoded)}
}
