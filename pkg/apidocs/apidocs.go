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

// Package apidocs uploads the AsyncAPI document of the service to api-docs-provider, which shows
// it in API Docs of the web-ui. The OpenAPI document needs no upload: the provider fetches it from
// GET /doc of every service behind the gateway.
package apidocs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/SENERGY-Platform/device-command/docs"
	"github.com/SENERGY-Platform/device-command/pkg/configuration"
)

// AsyncApiDocId names the document at api-docs-provider, by the convention of the platform services
const AsyncApiDocId = "github_com_SENERGY-Platform_device-command"

const uploadTimeout = 30 * time.Second

// PublishAsyncApi uploads an AsyncAPI document to api-docs-provider at baseUrl. A later upload
// replaces it.
func PublishAsyncApi(ctx context.Context, client *http.Client, baseUrl string, doc []byte) error {
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	u, err := url.JoinPath(baseUrl, "storage", "asyncapi", AsyncApiDocId)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(doc))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("api-docs-provider answered %v: %s", resp.StatusCode, body)
	}
	return nil
}

// Publish uploads docs/asyncapi.json once, if api_docs_provider_base_url is set. A gateway has no
// provider and leaves it empty.
func Publish(ctx context.Context, config configuration.Config) {
	if config.ApiDocsProviderBaseUrl == "" || config.ApiDocsProviderBaseUrl == "-" {
		return
	}
	err := PublishAsyncApi(ctx, http.DefaultClient, config.ApiDocsProviderBaseUrl, docs.AsyncApiDoc)
	if err != nil {
		// API Docs lack the document until the next start; commands are not affected
		config.GetLogger().Warn("unable to upload the asyncapi document to api-docs-provider", "error", err)
		return
	}
	config.GetLogger().Info("uploaded the asyncapi document to api-docs-provider", "id", AsyncApiDocId)
}
