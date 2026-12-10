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

// Package execution defines the message device-command publishes for an executed command, so that
// a consumer such as the audit-log can import it.
package execution

import (
	"time"

	"github.com/SENERGY-Platform/models/go/models"
)

// DefaultTopic is the kafka topic of the messages; the key of a message is the device id.
const DefaultTopic = "device-command-executions"

// CommandExecute is the only command so far: a command was executed.
const CommandExecute = "EXECUTE"

// Message reports one command for one device, with the result the caller got.
// Previous is null if the last value of the device before the command is unknown or ambiguous.
type Message struct {
	Command   string           `json:"command"`
	Id        string           `json:"id"` // task id of the command
	Execution Execution        `json:"execution"`
	Audit     models.AuditInfo `json:"audit"`
	Previous  *Previous        `json:"previous"`
}

type Execution struct {
	DeviceId         string      `json:"device_id"`
	ServiceId        string      `json:"service_id"`
	FunctionId       string      `json:"function_id"`
	AspectIds        []string    `json:"aspect_ids"`
	CharacteristicId string      `json:"characteristic_id"`
	Input            interface{} `json:"input"`
	Result           Result      `json:"result"`
}

// Result is the answer of the command: the http status code, with the output in Value on 200 and
// the error text in Message otherwise. Value is the single output value of the device, not the
// list the http api wraps it in; it is null for a control without output.
type Result struct {
	Code    int         `json:"code"`
	Value   interface{} `json:"value"`
	Message string      `json:"message"`
}

// Previous is the last message of the measuring service of the device, read before the command was
// sent. Value maps the content variable names of that service to their values.
type Previous struct {
	ServiceId string                 `json:"service_id"`
	Time      *time.Time             `json:"time,omitempty"`
	Value     map[string]interface{} `json:"value"`
}
