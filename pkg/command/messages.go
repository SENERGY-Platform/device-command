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

import "github.com/SENERGY-Platform/device-command/pkg/model"

// The request and response types live in pkg/model, so that a client can use them without
// importing what this package needs to run a command. The aliases keep the names that callers
// of this package already use.
type (
	CommandMessage     = model.CommandMessage
	BatchRequest       = model.BatchRequest
	BatchResultElement = model.BatchResultElement
)
