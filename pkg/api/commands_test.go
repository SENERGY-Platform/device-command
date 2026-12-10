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

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/configuration"
)

func idempotencyTestConfig() configuration.Config {
	return configuration.Config{
		IdempotencyWindowDefaultDuration: 30 * time.Minute,
		IdempotencyWindowMaxDuration:     time.Hour,
		IdempotencyStoreErrorsDefault:    true,
	}
}

func TestReadIdempotency(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		query      string
		wantKey    string
		wantWindow time.Duration
		// wantStoreErrors is compared only where wantKey is set
		wantStoreErrors bool
		wantErr         bool
	}{
		{name: "without header the batch runs as before, even with a window", query: "idempotency_window=10m"},
		{name: "without window the configured default applies", key: "abc", wantKey: "abc", wantWindow: 30 * time.Minute, wantStoreErrors: true},
		{name: "a window within the maximum is taken", key: "abc", query: "idempotency_window=10m", wantKey: "abc", wantWindow: 10 * time.Minute, wantStoreErrors: true},
		{name: "a window equal to the maximum is taken", key: "abc", query: "idempotency_window=1h", wantKey: "abc", wantWindow: time.Hour, wantStoreErrors: true},
		{name: "a window above the maximum is rejected", key: "abc", query: "idempotency_window=61m", wantErr: true},
		{name: "a zero window is rejected", key: "abc", query: "idempotency_window=0s", wantErr: true},
		{name: "a negative window is rejected", key: "abc", query: "idempotency_window=-1m", wantErr: true},
		{name: "an unparsable window is rejected", key: "abc", query: "idempotency_window=soon", wantErr: true},
		{name: "a key of 255 characters is taken", key: strings.Repeat("k", 255), wantKey: strings.Repeat("k", 255), wantWindow: 30 * time.Minute, wantStoreErrors: true},
		{name: "a key above 255 characters is rejected", key: strings.Repeat("k", 256), wantErr: true},
		{name: "a key with a control character is rejected", key: "a\tb", wantErr: true},
		{name: "a key with a non ascii character is rejected", key: "schlüssel", wantErr: true},
		{name: "the key may be sent as query parameter", query: "idempotency_key=abc", wantKey: "abc", wantWindow: 30 * time.Minute, wantStoreErrors: true},
		{name: "the same key in header and query is taken", key: "abc", query: "idempotency_key=abc", wantKey: "abc", wantWindow: 30 * time.Minute, wantStoreErrors: true},
		{name: "different keys in header and query are rejected", key: "abc", query: "idempotency_key=xyz", wantErr: true},
		{name: "a key in the query is validated like the header", query: "idempotency_key=" + strings.Repeat("k", 256), wantErr: true},
		{name: "errors are not stored if the request says so", key: "abc", query: "idempotency_store_errors=false", wantKey: "abc", wantWindow: 30 * time.Minute, wantStoreErrors: false},
		{name: "an unparsable store errors flag is rejected", key: "abc", query: "idempotency_store_errors=maybe", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/commands/batch?"+tt.query, nil)
			if tt.key != "" {
				request.Header.Set(IdempotencyKeyHeader, tt.key)
			}
			got, err := readIdempotency(idempotencyTestConfig(), request)
			if (err != nil) != tt.wantErr {
				t.Fatal(err)
			}
			if tt.wantErr {
				return
			}
			if got.Key != tt.wantKey || got.Window != tt.wantWindow || (tt.wantKey != "" && got.StoreErrors != tt.wantStoreErrors) {
				t.Error(got)
			}
		})
	}
}

func TestReadIdempotencyTakesTheConfiguredStoreErrorsDefault(t *testing.T) {
	config := idempotencyTestConfig()
	config.IdempotencyStoreErrorsDefault = false
	request := httptest.NewRequest("POST", "/commands/batch", nil)
	request.Header.Set(IdempotencyKeyHeader, "abc")

	got, err := readIdempotency(config, request)
	if err != nil {
		t.Fatal(err)
	}
	if got.StoreErrors {
		t.Error("errors stored against the configured default")
	}
}

func TestDocAnswersTheOpenAPIDocumentWithoutHost(t *testing.T) {
	request := httptest.NewRequest("GET", "/doc", nil)
	recorder := httptest.NewRecorder()

	docHandler(recorder, request)

	if recorder.Code != 200 {
		t.Fatal(recorder.Code, recorder.Body.String())
	}
	doc := struct {
		Host  *string                   `json:"host"`
		Paths map[string]map[string]any `json:"paths"`
	}{}
	err := json.Unmarshal(recorder.Body.Bytes(), &doc)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Host != nil {
		t.Error("host still set:", *doc.Host)
	}
	for _, path := range []string{"/commands", "/commands/batch"} {
		if _, ok := doc.Paths[path]["post"]; !ok {
			t.Error("missing", path)
		}
	}
}

func TestValidRequestId(t *testing.T) {
	tests := map[string]bool{
		"":                       false,
		"3f2c-request":           true,
		"with space\x7f":         false,
		"line\nbreak":            false,
		strings.Repeat("a", 255): true,
		strings.Repeat("a", 256): false,
	}
	for id, expected := range tests {
		if actual := validRequestId(id); actual != expected {
			t.Errorf("validRequestId(%q) = %v, expected %v", id, actual, expected)
		}
	}
}
