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

package configuration

import (
	"testing"
	"time"
)

func TestParseIdempotencyWindows(t *testing.T) {
	tests := []struct {
		name               string
		defaultWindow, max string
		wantDefault        time.Duration
		wantMax            time.Duration
		wantErr            bool
	}{
		{name: "an empty configuration selects one hour for both", wantDefault: time.Hour, wantMax: time.Hour},
		{name: "configured values are taken", defaultWindow: "5m", max: "2h", wantDefault: 5 * time.Minute, wantMax: 2 * time.Hour},
		{name: "a default above the maximum is rejected", defaultWindow: "2h", max: "1h", wantErr: true},
		{name: "a default above the implicit maximum is rejected", defaultWindow: "2h", wantErr: true},
		{name: "a zero default is rejected", defaultWindow: "0s", wantErr: true},
		{name: "an unparsable default is rejected", defaultWindow: "1 hour", wantErr: true},
		{name: "an unparsable maximum is rejected", max: "1 hour", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := Config{IdempotencyWindowDefault: tt.defaultWindow, IdempotencyWindowMax: tt.max}
			err := config.parseIdempotencyWindows()
			if (err != nil) != tt.wantErr {
				t.Fatal(err)
			}
			if tt.wantErr {
				return
			}
			if config.IdempotencyWindowDefaultDuration != tt.wantDefault || config.IdempotencyWindowMaxDuration != tt.wantMax {
				t.Error(config.IdempotencyWindowDefaultDuration, config.IdempotencyWindowMaxDuration)
			}
		})
	}
}

func TestAuditCommandsMode(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		expected string
	}{
		{name: "an empty value selects meter-reading", config: Config{}, expected: AuditCommandsMeterReading},
		{name: "all is taken", config: Config{AuditCommands: "all"}, expected: AuditCommandsAll},
		{name: "off is taken", config: Config{AuditCommands: "off"}, expected: AuditCommandsOff},
		{name: "a gateway is always off", config: Config{AuditCommands: "all", ComImpl: "mgw"}, expected: AuditCommandsOff},
		{name: "an unknown value is off", config: Config{AuditCommands: "some"}, expected: AuditCommandsOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if actual := tt.config.AuditCommandsMode(); actual != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, actual)
			}
		})
	}
}

func TestLoadRejectsAnUnknownAuditCommandsValue(t *testing.T) {
	t.Setenv("AUDIT_COMMANDS", "some")
	_, err := Load("../../config.json")
	if err == nil {
		t.Error("expected an error for audit_commands=some")
	}
}
