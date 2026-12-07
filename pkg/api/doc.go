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
	"net/http"
	"strings"

	_ "github.com/SENERGY-Platform/device-command/docs"
	"github.com/swaggo/swag"
)

//go:generate go tool swag init --instanceName devicecommand -o ../../docs -d .,../model -g doc.go

// docInstanceName has to match --instanceName of the go:generate line above.
const docInstanceName = "devicecommand"

// @title         Device-Command API
// @version       0.1
// @description   Runs a command for a device or a device group and waits for its answer: a controlling function sets a value, a measuring function reads one. A measuring function of an event service is answered from the last value instead of asking the device.
// @license.name  Apache 2.0
// @license.url   http://www.apache.org/licenses/LICENSE-2.0.html
// @BasePath      /
// @securityDefinitions.apikey Bearer
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and JWT token. On a gateway the service sets the token itself.

// docHandler answers the generated OpenAPI document, which api-docs-provider fetches from every
// service behind the gateway.
func docHandler(writer http.ResponseWriter, request *http.Request) {
	doc, err := swag.ReadDoc(docInstanceName)
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	//without a host the provider sets its own; it reads the document as text, so the line is removed
	//rather than the field deleted from the parsed object (as in device-repository)
	doc = strings.Replace(doc, `"host": "",`, "", 1)
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = writer.Write([]byte(doc))
}
