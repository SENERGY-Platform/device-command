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

// Package client calls the http api of device-command. It imports only the request and result
// types of pkg/model, not what the service needs to run a command.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/model"
)

type Client struct {
	baseUrl    string
	httpClient *http.Client
}

// New returns a client for the service at baseUrl, for example "http://device-command:8080".
// It uses http.DefaultClient, which has no timeout of its own: a request ends with its context or
// with the answer of the service, which waits up to Options.Timeout for the devices.
func New(baseUrl string) *Client {
	return NewWithHttpClient(baseUrl, http.DefaultClient)
}

func NewWithHttpClient(baseUrl string, httpClient *http.Client) *Client {
	return &Client{baseUrl: strings.TrimSuffix(baseUrl, "/"), httpClient: httpClient}
}

// Options are the query parameters both endpoints take.
type Options struct {
	// Timeout is how long the service waits for a device; zero leaves it to the default_timeout
	// of the service. A context deadline of the caller has to be longer, or the caller gives up
	// on commands that are still running.
	Timeout time.Duration
	// PreferEventValue answers a measuring function of a service that is both event and request
	// from the last value instead of asking the device.
	PreferEventValue bool
}

// BatchOptions are the parameters of a batch. Without IdempotencyKey every command runs, and the
// other idempotency fields are not sent.
type BatchOptions struct {
	Options
	// IdempotencyKey is sent as Idempotency-Key header. A batch repeated with the same key does not
	// run a command again that a request with this key ran or runs, and gets its result instead.
	IdempotencyKey string
	// IdempotencyWindow is how long a result is kept after its command finished; zero leaves it
	// to the default of the service.
	IdempotencyWindow time.Duration
	// IdempotencyStoreErrors set to false keeps only results with status 200, so that a
	// repetition runs a failed command again; nil leaves it to the default of the service.
	IdempotencyStoreErrors *bool
}

// Command runs one command and returns the decoded answer with the status of the service: a list
// of output values for 200, the error the service reported otherwise. err is set for every status
// other than 200, for a request that did not reach the service, and for an answer that is not
// json; code is 0 if there was no answer.
func (this *Client) Command(ctx context.Context, token string, cmd model.CommandMessage, options Options) (result interface{}, err error, code int) {
	query := options.query()
	body, code, err := this.post(ctx, token, "/commands", query, nil, cmd)
	if err != nil {
		return nil, err, code
	}
	err = json.Unmarshal(body, &result)
	if err != nil {
		if code != http.StatusOK {
			return nil, fmt.Errorf("device-command answered %v: %v", code, strings.TrimSpace(string(body))), code
		}
		return nil, fmt.Errorf("unable to decode answer of device-command: %w", err), code
	}
	if code != http.StatusOK {
		return result, fmt.Errorf("device-command answered %v: %v", code, strings.TrimSpace(string(body))), code
	}
	return result, nil, code
}

// Batch runs the commands and returns one result per command, each with its own status. err is
// set if the service rejected the request as a whole (400), for a request that did not reach
// the service, and for an answer that is not a list of results; code is 0 if there was no answer.
func (this *Client) Batch(ctx context.Context, token string, batch model.BatchRequest, options BatchOptions) (result []model.BatchResultElement, err error, code int) {
	query := options.query()
	header := http.Header{}
	if options.IdempotencyKey != "" {
		header.Set("Idempotency-Key", options.IdempotencyKey)
		if options.IdempotencyWindow != 0 {
			query.Set("idempotency_window", options.IdempotencyWindow.String())
		}
		if options.IdempotencyStoreErrors != nil {
			query.Set("idempotency_store_errors", strconv.FormatBool(*options.IdempotencyStoreErrors))
		}
	}
	body, code, err := this.post(ctx, token, "/commands/batch", query, header, batch)
	if err != nil {
		return nil, err, code
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("device-command answered %v: %v", code, strings.TrimSpace(string(body))), code
	}
	err = json.Unmarshal(body, &result)
	if err != nil {
		return nil, fmt.Errorf("unable to decode answer of device-command: %w", err), code
	}
	return result, nil, code
}

func (this Options) query() url.Values {
	query := url.Values{}
	if this.Timeout != 0 {
		query.Set("timeout", this.Timeout.String())
	}
	if this.PreferEventValue {
		query.Set("prefer_event_value", "true")
	}
	return query
}

// post sends payload as json and returns the body of the answer. An answer with any status is
// returned without error; err is set only if there was none.
func (this *Client) post(ctx context.Context, token string, path string, query url.Values, header http.Header, payload interface{}) (body []byte, code int, err error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	endpoint := this.baseUrl + path
	if len(query) > 0 {
		endpoint = endpoint + "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, 0, err
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := this.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}
