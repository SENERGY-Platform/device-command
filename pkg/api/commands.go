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

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/auth"
	"github.com/SENERGY-Platform/device-command/pkg/command"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
	"github.com/SENERGY-Platform/device-command/pkg/metrics"
	"github.com/SENERGY-Platform/device-command/pkg/model"
	"github.com/google/uuid"
)

// commandHandler runs one command.
//
// @Summary      run a command
// @Description  Runs a command for a device or a device group and answers when the device answered or the timeout ended. A device command answers with a list holding the output value; a group command with a list holding one value per device that offers the function. A control without output answers with null in the list.
// @Tags         commands
// @Accept       json
// @Produce      json
// @Security     Bearer
// @Param        timeout             query  string                false  "how long to wait for the device, as Go duration (e.g. 10s); default is default_timeout of the service"
// @Param        prefer_event_value  query  bool                  false  "answer a measuring function of a service that is both event and request from the last value instead of asking the device"
// @Param        message             body   model.CommandMessage  true   "the command"
// @Success      200  {array}   object  "the output values"
// @Failure      400  {string}  string  "invalid body, token or query parameter (text/plain)"
// @Failure      408  {string}  string  "the device did not answer within the timeout"
// @Failure      500  {object}  object  "the command failed; a string, or the error output of the connector"
// @Router       /commands [POST]
func commandHandler(config configuration.Config, cmd Command, metrics *metrics.Metrics) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		token, preferEventValue, ok := readRequest(config, writer, request, metrics)
		if !ok {
			return
		}
		msg := model.CommandMessage{}
		err := json.NewDecoder(request.Body).Decode(&msg)
		if err != nil {
			respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
			return
		}
		if msg.FunctionId == "" {
			respondError(config, writer, request, token, http.StatusBadRequest, "expect function_id in body")
			return
		}
		code, result := cmd.Command(withRequestId(request), token, msg, request.URL.Query().Get("timeout"), preferEventValue)
		if code != http.StatusOK {
			config.GetLogger().Warn("error response", "request-url", request.URL.String(), "user", token.GetUserId(), "response-status-code", code, "response-body", fmt.Sprintf("%#v", result))
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		writer.WriteHeader(code)
		json.NewEncoder(writer).Encode(result)
	})
}

// batchHandler runs several commands concurrently.
//
// @Summary      run several commands
// @Description  Runs the commands concurrently and answers when all of them are done, with one result per command at the same position. Equal commands run once. The response is 200 as long as the request is valid; each command has its own status.
// @Description
// @Description  With an idempotency key a repeated batch does not run a command again that a previous request with the same key ran or still runs; it gets the stored result, or waits for it. The key belongs to each command, so a repetition may contain fewer or more commands than the first request. Without a key every command runs. See docs/idempotency-key.md in the repository.
// @Tags         commands
// @Accept       json
// @Produce      json
// @Security     Bearer
// @Param        timeout                   query   string              false  "how long to wait for each device, as Go duration (e.g. 10s); default is default_timeout of the service"
// @Param        prefer_event_value        query   bool                false  "answer a measuring function of a service that is both event and request from the last value instead of asking the device"
// @Param        Idempotency-Key           header  string              false  "key of the batch, 1 to 255 printable ascii characters"
// @Param        idempotency_key           query   string              false  "the same as the Idempotency-Key header, for clients that cannot set a header; has to equal the header if both are sent"
// @Param        idempotency_window        query   string              false  "how long the result of a command is kept after it finished, as Go duration; default and maximum are configured (1h each by default). Only read with a key"
// @Param        idempotency_store_errors  query   bool                false  "false keeps only results with status 200, so that a repetition runs a failed command again, including one that timed out and may have reached the device; default is configured (true by default). Only read with a key"
// @Param        batch                     body    model.BatchRequest  true   "the commands"
// @Success      200  {array}   model.BatchResultElement  "one result per command"
// @Failure      400  {string}  string                    "invalid body, token, key or query parameter (text/plain)"
// @Router       /commands/batch [POST]
func batchHandler(config configuration.Config, cmd Command, metrics *metrics.Metrics) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		token, preferEventValue, ok := readRequest(config, writer, request, metrics)
		if !ok {
			return
		}
		idempotency, err := readIdempotency(config, request)
		if err != nil {
			respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
			return
		}
		batch := model.BatchRequest{}
		err = json.NewDecoder(request.Body).Decode(&batch)
		if err != nil {
			respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
			return
		}
		err = batch.Validate()
		if err != nil {
			respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
			return
		}
		result := cmd.Batch(withRequestId(request), token, batch, request.URL.Query().Get("timeout"), preferEventValue, idempotency)
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(writer).Encode(result)
	})
}

// IdempotencyKeyHeader names the key of a batch, which may also be sent as the query parameter
// IdempotencyKeyQuery. A repeated batch with the same key does not run a command again that the
// first one ran or runs; it gets that result instead. See docs/idempotency-key.md.
const IdempotencyKeyHeader = "Idempotency-Key"
const IdempotencyKeyQuery = "idempotency_key"

const maxIdempotencyKeyLength = 255

// readIdempotency reads the idempotency key from the header or the query, and the query parameters
// idempotency_window and idempotency_store_errors. Without a key the parameters are not read and
// the batch runs as without the feature.
func readIdempotency(config configuration.Config, request *http.Request) (result command.Idempotency, err error) {
	query := request.URL.Query()
	result.Key = request.Header.Get(IdempotencyKeyHeader)
	if fromQuery := query.Get(IdempotencyKeyQuery); fromQuery != "" {
		if result.Key != "" && result.Key != fromQuery {
			return result, fmt.Errorf("%v header and %v query parameter differ", IdempotencyKeyHeader, IdempotencyKeyQuery)
		}
		result.Key = fromQuery
	}
	if result.Key == "" {
		return command.Idempotency{}, nil
	}
	if len(result.Key) > maxIdempotencyKeyLength {
		return result, fmt.Errorf("%v exceeds %v characters", IdempotencyKeyHeader, maxIdempotencyKeyLength)
	}
	for _, c := range []byte(result.Key) {
		if c < 0x20 || c > 0x7e {
			return result, fmt.Errorf("%v may contain printable ascii characters only", IdempotencyKeyHeader)
		}
	}
	result.Window = config.IdempotencyWindowDefaultDuration
	if value := query.Get("idempotency_window"); value != "" {
		result.Window, err = time.ParseDuration(value)
		if err != nil {
			return result, fmt.Errorf("invalid idempotency_window: %w", err)
		}
		if result.Window <= 0 {
			return result, errors.New("idempotency_window has to be positive")
		}
		if result.Window > config.IdempotencyWindowMaxDuration {
			return result, fmt.Errorf("idempotency_window exceeds the maximum of %v", config.IdempotencyWindowMaxDuration)
		}
	}
	result.StoreErrors = config.IdempotencyStoreErrorsDefault
	if value := query.Get("idempotency_store_errors"); value != "" {
		result.StoreErrors, err = strconv.ParseBool(value)
		if err != nil {
			return result, fmt.Errorf("invalid idempotency_store_errors: %w", err)
		}
	}
	return result, nil
}

// readRequest reads what both endpoints take besides the body: the token and the
// prefer_event_value query parameter. It answers the request itself if one of them is invalid.
func readRequest(config configuration.Config, writer http.ResponseWriter, request *http.Request, metrics *metrics.Metrics) (token auth.Token, preferEventValue bool, ok bool) {
	token, err := auth.GetParsedToken(request)
	if err != nil {
		respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
		return token, false, false
	}
	metrics.LogRequest(token.GetUserId(), request.Pattern)
	if value := request.URL.Query().Get("prefer_event_value"); value != "" {
		preferEventValue, err = strconv.ParseBool(value)
		if err != nil {
			respondError(config, writer, request, token, http.StatusBadRequest, err.Error())
			return token, false, false
		}
	}
	return token, preferEventValue, true
}

func respondError(config configuration.Config, writer http.ResponseWriter, request *http.Request, token auth.Token, code int, message string) {
	config.GetLogger().Warn("error response", "request-url", request.URL.String(), "user", token.GetUserId(), "response-status-code", code, "response-body", message)
	http.Error(writer, message, code)
}

// RequestIdHeader names the id of a request that connects the executions reported for it; a valid
// value of the caller is taken, otherwise a new id is generated for each request.
const RequestIdHeader = "X-Request-Id"

func withRequestId(request *http.Request) context.Context {
	id := request.Header.Get(RequestIdHeader)
	if !validRequestId(id) {
		id = uuid.NewString()
	}
	return command.ContextWithRequestId(request.Context(), id)
}

func validRequestId(id string) bool {
	if id == "" || len(id) > maxRequestIdLength {
		return false
	}
	for _, c := range []byte(id) {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

const maxRequestIdLength = 255
