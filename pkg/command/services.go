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

import (
	"sort"

	marshallermodel "github.com/SENERGY-Platform/marshaller/lib/marshaller/model"
	model "github.com/SENERGY-Platform/models/go/models"
)

// filterServices returns the services that serve the function for the aspects, sorted by id. A
// measuring function is looked for in the outputs of a service, a controlling function in its inputs.
// A service id is returned once, the last of equal ids wins.
func filterServices(functionId string, aspectNodes []model.AspectNode, services []model.Service) (result []model.Service) {
	isFunction := func(id string) bool { return id == functionId }
	serviceIndex := map[string]model.Service{}
	for _, service := range services {
		contents := service.Inputs
		if isMeasuringFunctionId(functionId) {
			contents = service.Outputs
		}
		if len(matchingVariables(contents, isFunction, aspectNodes)) > 0 {
			serviceIndex[service.Id] = service
		}
	}
	for _, service := range serviceIndex {
		result = append(result, service)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Id < result[j].Id
	})
	return result
}

// matchingVariables returns the content variables, at any depth, whose function satisfies
// isFunction and which serve the aspects of the command. Every requested aspect has to be matched,
// by the aspect itself or by one of its descendants, the way the device-repository reads a
// filter-criteria that names several aspects; without a requested aspect the function alone decides.
func matchingVariables(contents []model.Content, isFunction func(functionId string) bool, aspectNodes []model.AspectNode) (result []model.ContentVariable) {
	for _, content := range contents {
		result = append(result, matchingSubVariables(content.ContentVariable, isFunction, aspectNodes)...)
	}
	return result
}

func matchingSubVariables(variable model.ContentVariable, isFunction func(functionId string) bool, aspectNodes []model.AspectNode) (result []model.ContentVariable) {
	if isFunction(variable.FunctionId) &&
		marshallermodel.AspectMatchLevel(marshallermodel.ContentVariableAspectIds(variable), aspectNodes) >= 0 {
		result = append(result, variable)
	}
	for _, sub := range variable.SubContentVariables {
		result = append(result, matchingSubVariables(sub, isFunction, aspectNodes)...)
	}
	return result
}
