/*
 * Copyright 2022 InfAI (CC SES)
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

package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/maphash"
	"strconv"
)

// CommandMessage is one command, either for a device with one of its services or for a device
// group. Set device_id and service_id, or group_id.
type CommandMessage struct {
	// FunctionId is the function to run: a controlling function sets a value, a measuring
	// function reads one. Mandatory.
	FunctionId string `json:"function_id"`
	// AspectId is deprecated, use AspectIds; it is read as a list with one element.
	AspectId string `json:"aspect_id,omitempty"`
	// AspectIds restricts the command to the parts of the device these aspects describe.
	// Several aspects have to be served all at once. Optional.
	AspectIds []string `json:"aspect_ids,omitempty"`
	// Input is the value of a controlling function, in the characteristic CharacteristicId;
	// empty for a measuring function.
	Input interface{} `json:"input"`

	// DeviceId names the device of a device command, together with ServiceId.
	DeviceId string `json:"device_id,omitempty"`
	// ServiceId names the service of the device that runs the function.
	ServiceId string `json:"service_id,omitempty"`

	// GroupId names the target of a group command: every device of the group with a service
	// that offers FunctionId with the aspects.
	GroupId string `json:"group_id,omitempty"`

	// DeviceClassId restricts a group command to the devices of this class. Optional.
	DeviceClassId string `json:"device_class_id,omitempty"`
	// CharacteristicId is the characteristic of Input or of the answer; default is the base
	// characteristic of the concept of the function.
	CharacteristicId string `json:"characteristic_id,omitempty"`
}

func (this CommandMessage) Validate() error {
	if this.FunctionId == "" {
		return errors.New("expect function_id in body")
	}

	if this.DeviceId != "" && this.ServiceId != "" {
		return nil
	}

	if this.GroupId != "" {
		return nil
	}

	return errors.New("missing device_id, service_id or group_id")
}

func (this CommandMessage) Hash(seed maphash.Seed) uint64 {
	var b bytes.Buffer
	json.NewEncoder(&b).Encode(this)
	return maphash.Bytes(seed, b.Bytes()) //base64.StdEncoding.EncodeToString(b.Bytes())
}

// BatchRequest is a list of commands that run concurrently; equal commands run once.
type BatchRequest []CommandMessage

func (this BatchRequest) Validate() error {
	for i, req := range this {
		err := req.Validate()
		if err != nil {
			return errors.New("[" + strconv.Itoa(i) + "]: " + err.Error())
		}
	}
	return nil
}

// BatchResultElement is the result of the command at the same position of the batch.
type BatchResultElement struct {
	// StatusCode is the status of this command: 200, 408 for a device that did not answer within
	// the timeout, 500 for an error.
	StatusCode int `json:"status_code"`
	// Message is the answer: for 200 a list of output values, one for a device command and one
	// per device for a group command (null for a control without output); otherwise the error.
	Message interface{} `json:"message"`
	// Time is when a value read from the last values was stored (RFC3339, UTC); absent for an
	// answer of the device and for group commands.
	Time string `json:"time,omitempty"`
}
