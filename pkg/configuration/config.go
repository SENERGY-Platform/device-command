/*
 * Copyright 2021 InfAI (CC SES)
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
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	struct_logger "github.com/SENERGY-Platform/go-service-base/struct-logger"
	"github.com/segmentio/kafka-go"
)

type Config struct {
	ServerPort          string `json:"server_port"`
	Debug               bool   `json:"debug"`
	MarshallerUrl       string `json:"marshaller_url"`
	DeviceRepositoryUrl string `json:"device_repository_url"`

	CacheExpiration                 string   `json:"cache_expiration"`
	CacheInvalidationAllKafkaTopics []string `json:"cache_invalidation_all_kafka_topics"`
	DeviceKafkaTopic                string   `json:"device_kafka_topic"`
	DeviceGroupKafkaTopic           string   `json:"device_group_kafka_topic"`

	TimescaleWrapperUrl string `json:"timescale_wrapper_url"`
	TimescaleImpl       string `json:"timescale_impl"` //"mgw" || "cloud" defaults to "cloud"

	KafkaUrl               string        `json:"kafka_url"`
	DefaultTimeout         string        `json:"default_timeout"`
	DefaultTimeoutDuration time.Duration `json:"-"`

	//how long the results of a batch sent with an Idempotency-Key header are kept: the default if the
	//request names no idempotency_window, and the largest window a request may name
	IdempotencyWindowDefault         string        `json:"idempotency_window_default"`
	IdempotencyWindowDefaultDuration time.Duration `json:"-"`
	IdempotencyWindowMax             string        `json:"idempotency_window_max"`
	IdempotencyWindowMaxDuration     time.Duration `json:"-"`
	//whether a result with a status other than 200 is kept, if the request names no idempotency_store_errors
	IdempotencyStoreErrorsDefault bool `json:"idempotency_store_errors_default"`

	KafkaConsumerGroup string `json:"kafka_consumer_group"`
	ResponseTopic      string `json:"response_topic"`

	MetadataResponseTo string `json:"metadata_response_to"`

	//partitions and replication factor of a command topic this service creates; only with InitTopics
	PartitionNum      int64 `json:"partition_num"`
	ReplicationFactor int64 `json:"replication_factor"`

	MetadataErrorTo string `json:"metadata_error_to"`
	ErrorTopic      string `json:"error_topic"`

	TopicSuffixForScaling string `json:"topic_suffix_for_scaling"` //only for kafka & cloud

	KafkaTopicConfigs map[string][]kafka.ConfigEntry `json:"kafka_topic_configs"`

	MgwCorrelationIdPrefix string `json:"mgw_correlation_id_prefix"`
	MgwProtocolSegment     string `json:"mgw_protocol_segment"`
	MgwMqttBroker          string `json:"mgw_mqtt_broker"`
	MgwMqttClientId        string `json:"mgw_mqtt_client_id"`
	MgwMqttUser            string `json:"mgw_mqtt_user" config:"secret"`
	MgwMqttPw              string `json:"mgw_mqtt_pw" config:"secret"`
	ComImpl                string `json:"com_impl"`        //"mgw" || "cloud" defaults to "cloud"
	MarshallerImpl         string `json:"marshaller_impl"` //"mgw" || "cloud" defaults to "cloud"
	IotImpl                string `json:"iot_impl"`        //"mgw" || "cloud" defaults to "cloud"

	MgwConceptRepoRefreshInterval int64 `json:"mgw_concept_repo_refresh_interval"` //in seconds

	RequestUserIdp string `json:"request_user_idp"` //"jwt" -> user is identified by request jwt || "mgw:<url>" -> user is identified by local mgw service

	AuthExpirationTimeBuffer float64 `json:"auth_expiration_time_buffer"`
	AuthEndpoint             string  `json:"auth_endpoint"`
	AuthClientId             string  `json:"auth_client_id" config:"secret"`
	AuthUserName             string  `json:"auth_user_name" config:"secret"`
	AuthPassword             string  `json:"auth_password" config:"secret"`

	InitTopics bool `json:"init_topics"`

	//which commands are reported to execution_topic for the audit-log: "meter-reading" (default; only
	//services with the attribute senergy/meter-reading=true), "all" or "off". Always off with com_impl "mgw".
	AuditCommands string `json:"audit_commands"`
	//kafka topic of the reported commands; empty selects "device-command-executions"
	ExecutionTopic string `json:"execution_topic"`

	//collector of the traces; empty selects the default of gin-middleware/otelx, "off" disables tracing
	OtelEndpoint string `json:"otel_endpoint"`

	//api-docs-provider, which gets docs/asyncapi.json on start; empty or "-" skips the upload, as on a gateway
	ApiDocsProviderBaseUrl string `json:"api_docs_provider_base_url"`

	//WaitForClusterRouting is waited before the service starts, so that cluster routing and DNS can settle;
	//a duration string like "5s". Empty or "-" starts at once.
	WaitForClusterRouting string `json:"wait_for_cluster_routing"`

	LogLevel string       `json:"log_level"`
	logger   *slog.Logger `json:"-"`
}

// loads config from json in location and used environment variables (e.g ZookeeperUrl --> ZOOKEEPER_URL)
func Load(location string) (config Config, err error) {
	file, error := os.Open(location)
	if error != nil {
		log.Println("error on config load: ", error)
		return config, error
	}
	decoder := json.NewDecoder(file)
	error = decoder.Decode(&config)
	if error != nil {
		log.Println("invalid config json: ", error)
		return config, error
	}
	handleEnvironmentVars(&config)
	config.DefaultTimeoutDuration, err = time.ParseDuration(config.DefaultTimeout)
	if err != nil {
		return config, err
	}
	err = config.parseIdempotencyWindows()
	if err != nil {
		return config, err
	}
	if config.AuditCommands != "" && !isAuditCommandsMode(config.AuditCommands) {
		return config, fmt.Errorf("invalid audit_commands %q, expected %q, %q or %q", config.AuditCommands, AuditCommandsMeterReading, AuditCommandsAll, AuditCommandsOff)
	}
	return config, nil
}

const (
	AuditCommandsMeterReading = "meter-reading"
	AuditCommandsAll          = "all"
	AuditCommandsOff          = "off"
)

// MeterReadingAttribute marks a service whose commands set a meter reading.
const MeterReadingAttribute = "senergy/meter-reading"

func isAuditCommandsMode(mode string) bool {
	return mode == AuditCommandsMeterReading || mode == AuditCommandsAll || mode == AuditCommandsOff
}

// AuditCommandsMode returns the effective audit_commands: "meter-reading" if unset, and "off" with
// com_impl "mgw" or for a value that is not known.
func (this Config) AuditCommandsMode() string {
	if this.ComImpl == "mgw" {
		return AuditCommandsOff
	}
	switch this.AuditCommands {
	case "":
		return AuditCommandsMeterReading
	case AuditCommandsMeterReading, AuditCommandsAll:
		return this.AuditCommands
	}
	return AuditCommandsOff
}

// GetExecutionTopic returns execution_topic, "device-command-executions" if unset.
func (this Config) GetExecutionTopic() string {
	if this.ExecutionTopic == "" {
		return "device-command-executions"
	}
	return this.ExecutionTopic
}

// defaultIdempotencyWindow applies to idempotency_window_default and idempotency_window_max if the
// configuration leaves them empty, as a config.json from before these fields does.
const defaultIdempotencyWindow = time.Hour

func (this *Config) parseIdempotencyWindows() (err error) {
	this.IdempotencyWindowDefaultDuration = defaultIdempotencyWindow
	if this.IdempotencyWindowDefault != "" {
		this.IdempotencyWindowDefaultDuration, err = time.ParseDuration(this.IdempotencyWindowDefault)
		if err != nil {
			return fmt.Errorf("invalid idempotency_window_default: %w", err)
		}
	}
	this.IdempotencyWindowMaxDuration = defaultIdempotencyWindow
	if this.IdempotencyWindowMax != "" {
		this.IdempotencyWindowMaxDuration, err = time.ParseDuration(this.IdempotencyWindowMax)
		if err != nil {
			return fmt.Errorf("invalid idempotency_window_max: %w", err)
		}
	}
	if this.IdempotencyWindowDefaultDuration <= 0 {
		return fmt.Errorf("idempotency_window_default has to be positive")
	}
	if this.IdempotencyWindowDefaultDuration > this.IdempotencyWindowMaxDuration {
		return fmt.Errorf("idempotency_window_default %v exceeds idempotency_window_max %v", this.IdempotencyWindowDefaultDuration, this.IdempotencyWindowMaxDuration)
	}
	return nil
}

// WithScalingSuffix appends topic_suffix_for_scaling to the reply topics, so that every instance
// reads replies only to its own commands. Instances of a scaled deployment share the consumer group,
// and on a shared topic they would take each other's replies.
func (this Config) WithScalingSuffix() Config {
	this.MetadataResponseTo = this.MetadataResponseTo + this.TopicSuffixForScaling
	this.MetadataErrorTo = this.MetadataErrorTo + this.TopicSuffixForScaling
	this.ResponseTopic = this.ResponseTopic + this.TopicSuffixForScaling
	this.ErrorTopic = this.ErrorTopic + this.TopicSuffixForScaling
	return this
}

func (this Config) AuthEnabled() bool {
	return this.AuthEndpoint != "" && this.AuthEndpoint != "-"
}

var camel = regexp.MustCompile("(^[^A-Z]*|[A-Z]*)([A-Z][^A-Z]+|$)")

func fieldNameToEnvName(s string) string {
	var a []string
	for _, sub := range camel.FindAllStringSubmatch(s, -1) {
		if sub[1] != "" {
			a = append(a, sub[1])
		}
		if sub[2] != "" {
			a = append(a, sub[2])
		}
	}
	return strings.ToUpper(strings.Join(a, "_"))
}

// preparations for docker
func handleEnvironmentVars(config *Config) {
	configValue := reflect.Indirect(reflect.ValueOf(config))
	configType := configValue.Type()
	for index := 0; index < configType.NumField(); index++ {
		fieldName := configType.Field(index).Name
		fieldConfig := configType.Field(index).Tag.Get("config")
		envName := fieldNameToEnvName(fieldName)
		envValue := os.Getenv(envName)
		if envValue != "" {
			loggedEnvValue := envValue
			if strings.Contains(fieldConfig, "secret") {
				loggedEnvValue = "***"
			}
			fmt.Println("use environment variable: ", envName, " = ", loggedEnvValue)
			if configValue.FieldByName(fieldName).Kind() == reflect.Int64 {
				i, _ := strconv.ParseInt(envValue, 10, 64)
				configValue.FieldByName(fieldName).SetInt(i)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.String {
				configValue.FieldByName(fieldName).SetString(envValue)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Bool {
				b, _ := strconv.ParseBool(envValue)
				configValue.FieldByName(fieldName).SetBool(b)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Float64 {
				f, _ := strconv.ParseFloat(envValue, 64)
				configValue.FieldByName(fieldName).SetFloat(f)
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Slice {
				val := []string{}
				for _, element := range strings.Split(envValue, ",") {
					val = append(val, strings.TrimSpace(element))
				}
				configValue.FieldByName(fieldName).Set(reflect.ValueOf(val))
			}
			if configValue.FieldByName(fieldName).Kind() == reflect.Map {
				value := map[string]string{}
				for _, element := range strings.Split(envValue, ",") {
					keyVal := strings.Split(element, ":")
					key := strings.TrimSpace(keyVal[0])
					val := strings.TrimSpace(keyVal[1])
					value[key] = val
				}
				configValue.FieldByName(fieldName).Set(reflect.ValueOf(value))
			}
		}
	}
}

func (this *Config) GetLogger() *slog.Logger {
	if this.logger == nil {
		if this.Debug {
			this.LogLevel = "debug"
		}
		info, ok := debug.ReadBuildInfo()
		project := ""
		org := ""
		if ok {
			if parts := strings.Split(info.Main.Path, "/"); len(parts) > 2 {
				project = strings.Join(parts[2:], "/")
				org = strings.Join(parts[:2], "/")
			}
		}
		this.logger = struct_logger.New(
			struct_logger.Config{
				Handler:    struct_logger.JsonHandlerSelector,
				Level:      this.LogLevel,
				TimeFormat: time.RFC3339Nano,
				TimeUtc:    true,
				AddMeta:    true,
			},
			os.Stdout,
			org,
			project,
		).With("project-group", "smart-service")
		slog.SetDefault(this.logger)
		slog.SetLogLoggerLevel(slog.LevelInfo)
	}
	return this.logger
}
