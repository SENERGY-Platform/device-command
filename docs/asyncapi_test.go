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

package docs

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestAsyncApiDoc pins the embedded document: a channel added, renamed or dropped in
// asyncapi-gen fails here as well as in the diff of the CI step, and the list below is the
// place to see what the service reads and writes.
func TestAsyncApiDoc(t *testing.T) {
	var doc struct {
		Asyncapi   string                     `json:"asyncapi"`
		Channels   map[string]json.RawMessage `json:"channels"`
		Operations map[string]json.RawMessage `json:"operations"`
	}
	if err := json.Unmarshal(AsyncApiDoc, &doc); err != nil {
		t.Fatalf("AsyncApiDoc is not valid json: %v", err)
	}
	if doc.Asyncapi != "3.0.0" {
		t.Errorf("expected asyncapi version 3.0.0, got %q", doc.Asyncapi)
	}

	expectedChannels := []string{
		// device commands in the cloud
		"protocolCommand", "commandResponse", "commandError",
		// cache invalidation
		"devices", "deviceGroups",
		"deviceTypes", "protocols", "concepts", "characteristics", "functions", "aspects",
		// device commands on a gateway
		"localCommand", "localResponse", "localError",
	}
	if got := sortedKeys(doc.Channels); !slices.Equal(got, sorted(expectedChannels)) {
		t.Errorf("expected channels %v, got %v", sorted(expectedChannels), got)
	}
	expectedOperations := []string{
		"sendProtocolCommand", "receiveCommandResponse", "receiveCommandError",
		"receiveDevices", "receiveDeviceGroups",
		"receiveDeviceTypes", "receiveProtocols", "receiveConcepts", "receiveCharacteristics", "receiveFunctions", "receiveAspects",
		"sendLocalCommand", "receiveLocalResponse", "receiveLocalError",
	}
	if got := sortedKeys(doc.Operations); !slices.Equal(got, sorted(expectedOperations)) {
		t.Errorf("expected operations %v, got %v", sorted(expectedOperations), got)
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return sorted(keys)
}

func sorted(list []string) []string {
	result := slices.Clone(list)
	slices.Sort(result)
	return result
}
