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

package apidocs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublishAsyncApi(t *testing.T) {
	doc := []byte(`{"asyncapi":"3.0.0"}`)
	var method, path, body string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// a trailing slash in the configured url must not double the separator
	err := PublishAsyncApi(context.Background(), server.Client(), server.URL+"/", doc)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut {
		t.Errorf("expected PUT, got %v", method)
	}
	if path != "/storage/asyncapi/github_com_SENERGY-Platform_device-command" {
		t.Errorf("unexpected path %v", path)
	}
	if body != string(doc) {
		t.Errorf("expected the document as body, got %v", body)
	}
}

func TestPublishAsyncApiReportsRejection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid document", http.StatusBadRequest)
	}))
	defer server.Close()

	err := PublishAsyncApi(context.Background(), server.Client(), server.URL, []byte(`{}`))
	if err == nil {
		t.Fatal("expected an error for status 400")
	}
	if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "invalid document") {
		t.Errorf("expected status and body of the answer in the error, got %v", err)
	}
}
