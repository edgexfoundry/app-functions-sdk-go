//
// Copyright (c) 2023 Intel Corporation
// Copyright (C) 2025 IOTech Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/appfunction"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/bootstrap/container"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/common"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/runtime"
	triggerHttp "github.com/edgexfoundry/app-functions-sdk-go/v4/internal/trigger/http"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/trigger/messagebus"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/webserver"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/pkg/interfaces"
	builtin "github.com/edgexfoundry/app-functions-sdk-go/v4/pkg/transforms"

	bootstrapContainer "github.com/edgexfoundry/go-mod-bootstrap/v4/bootstrap/container"
	bootstrapInterfaces "github.com/edgexfoundry/go-mod-bootstrap/v4/bootstrap/interfaces"
	"github.com/edgexfoundry/go-mod-bootstrap/v4/bootstrap/interfaces/mocks"
	"github.com/edgexfoundry/go-mod-bootstrap/v4/config"
	"github.com/edgexfoundry/go-mod-bootstrap/v4/di"
	clients "github.com/edgexfoundry/go-mod-core-contracts/v4/clients/http"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/clients/logger"
	coreCommon "github.com/edgexfoundry/go-mod-core-contracts/v4/common"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/dtos"
	messageMocks "github.com/edgexfoundry/go-mod-messaging/v4/messaging/mocks"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var lc logger.LoggingClient
var dic *di.Container
var target *Service
var baseUrl = "http://localhost:"
var mockSecretProvider bootstrapInterfaces.SecretProvider

func TestMain(m *testing.M) {
	// No remote and no file results in STDOUT logging only
	lc = logger.NewClient("test", "DEBUG")
	mockMetricsManager := &mocks.MetricsManager{}
	mockMetricsManager.On("Register", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	mockMetricsManager.On("Unregister", mock.Anything)

	mockSecretProvider = &mocks.SecretProvider{}

	dic = di.NewContainer(di.ServiceConstructorMap{
		bootstrapContainer.LoggingClientInterfaceName: func(get di.Get) interface{} {
			return lc
		},
		container.ConfigurationName: func(get di.Get) interface{} {
			return &common.ConfigurationStruct{}
		},
		bootstrapContainer.MetricsManagerInterfaceName: func(get di.Get) interface{} {
			return mockMetricsManager
		},
		bootstrapContainer.SecretProviderName: func(get di.Get) interface{} {
			return mockSecretProvider
		},
	})

	target = NewService("unitTest", nil, "")
	target.dic = dic
	target.lc = lc

	os.Exit(m.Run())
}

func IsInstanceOf(objectPtr, typePtr interface{}) bool {
	return reflect.TypeOf(objectPtr) == reflect.TypeOf(typePtr)
}

func TestAddCustomRouteUnauthenticated(t *testing.T) {
	sdk, router := createSdkAndRouter()
	expectedPath := "/test"

	_ = sdk.AddCustomRoute(expectedPath, interfaces.Unauthenticated, func(c echo.Context) error { return nil }, http.MethodGet)
	verifyPath(t, expectedPath, router)
}

func TestAddCustomRouteAuthenticated(t *testing.T) {
	sdk, router := createSdkAndRouter()
	expectedPath := "/test"

	_ = sdk.AddCustomRoute(expectedPath, interfaces.Authenticated, func(c echo.Context) error { return nil }, http.MethodGet)
	verifyPath(t, expectedPath, router)

}

// A web server error sent after Run() returned early must not panic or block.
func TestRunEarlyReturnWebServerErrorDoesNotPanicOrBlock(t *testing.T) {
	// Hold the port so the web server's listen fails and it sends its error after Run() has returned.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = busy.Close() }()

	cfg := &common.ConfigurationStruct{
		Service: config.ServiceInfo{Host: "127.0.0.1", Port: busy.Addr().(*net.TCPAddr).Port, RequestTimeout: "1s"},
		Trigger: common.TriggerInfo{Type: "invalid"},
	}
	testDic := di.NewContainer(di.ServiceConstructorMap{
		bootstrapContainer.LoggingClientInterfaceName:  func(get di.Get) interface{} { return lc },
		bootstrapContainer.MetricsManagerInterfaceName: func(get di.Get) interface{} { return bootstrapContainer.MetricsManagerFrom(dic.Get) },
		bootstrapContainer.SecretProviderName:          func(get di.Get) interface{} { return mockSecretProvider },
		container.ConfigurationName:                    func(get di.Get) interface{} { return cfg },
	})
	svc := &Service{dic: testDic, lc: lc, config: cfg, webserver: webserver.NewWebServer(testDic, echo.New(), uuid.NewString())}

	require.EqualError(t, svc.Run(), "failed to create Trigger")

	require.Eventually(t, func() bool {
		buf := make([]byte, 1<<20)
		return !strings.Contains(string(buf[:goruntime.Stack(buf, true)]), "webserver.(*WebServer).StartWebServer.func1")
	}, 2*time.Second, 10*time.Millisecond, "web server goroutine did not exit")
}

func createSdkAndRouter() (Service, *echo.Echo) {
	router := echo.New()

	ws := webserver.NewWebServer(dic, router, uuid.NewString())

	sdk := Service{
		webserver: ws,
		dic:       dic,
	}
	return sdk, router
}

func verifyPath(t *testing.T, expectedPath string, router *echo.Echo) {
	pathFound := false
	for _, route := range router.Routes() {
		if route.Path == expectedPath {
			pathFound = true
			break
		}
	}

	assert.True(t, pathFound)
}

func TestAddBackgroundPublisherNoTopic(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{},
	}

	p, err := sdk.AddBackgroundPublisher(1)

	require.Error(t, err)
	require.Nil(t, p)
}

func TestAddBackgroundPublisherMessageBus(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type:         TriggerTypeMessageBus,
				PublishTopic: "topic",
			},
		},
	}

	expectedPublishTopic := "edgex/topic"

	p, err := sdk.AddBackgroundPublisher(1)

	require.NoError(t, err)

	pub, ok := p.(*backgroundPublisher)

	if !ok {
		assert.Fail(t, fmt.Sprintf("Unexpected BackgroundPublisher implementation encountered: %T", pub))
	}

	require.NotNil(t, pub.output, "publisher should have an output channel set")
	require.NotNil(t, sdk.backgroundPublishChannel, "svc should have a background channel set for passing to trigger initialization")
	require.Equal(t, expectedPublishTopic, pub.topic)

	// compare addresses since types will not match
	assert.Equal(t, fmt.Sprintf("%p", sdk.backgroundPublishChannel), fmt.Sprintf("%p", pub.output),
		"same channel should be referenced by the BackgroundPublisher and the SDK.")
}

func TestAddBackgroundPublisher_Arbitrary(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type:         "NOT MQTT OR HTTP",
				PublishTopic: "topic",
			},
		},
	}

	expectedPublishTopic := "edgex/topic"

	p, err := sdk.AddBackgroundPublisher(1)

	require.NoError(t, err)

	pub, ok := p.(*backgroundPublisher)

	if !ok {
		assert.Fail(t, fmt.Sprintf("Unexpected BackgroundPublisher implementation encountered: %T", pub))
	}

	require.NotNil(t, pub.output, "publisher should have an output channel set")
	require.NotNil(t, sdk.backgroundPublishChannel, "svc should have a background channel set for passing to trigger initialization")
	require.Equal(t, expectedPublishTopic, pub.topic)

	// compare addresses since types will not match
	assert.Equal(t, fmt.Sprintf("%p", sdk.backgroundPublishChannel), fmt.Sprintf("%p", pub.output),
		"same channel should be referenced by the BackgroundPublisher and the SDK.")
}

func TestAddBackgroundPublisher_Custom_Topic(t *testing.T) {
	sdk := Service{config: &common.ConfigurationStruct{}}

	topic := uuid.NewString()

	p, err := sdk.AddBackgroundPublisherWithTopic(1, topic)

	expectedPublishTopic := "edgex/" + topic

	require.NoError(t, err)

	pub, ok := p.(*backgroundPublisher)

	if !ok {
		assert.Fail(t, fmt.Sprintf("Unexpected BackgroundPublisher implementation encountered: %T", pub))
	}

	require.NotNil(t, pub.output, "publisher should have an output channel set")
	require.NotNil(t, sdk.backgroundPublishChannel, "svc should have a background channel set for passing to trigger initialization")
	require.Equal(t, expectedPublishTopic, pub.topic)

	// compare addresses since types will not match
	assert.Equal(t, fmt.Sprintf("%p", sdk.backgroundPublishChannel), fmt.Sprintf("%p", pub.output),
		"same channel should be referenced by the BackgroundPublisher and the SDK.")
}

func TestAddBackgroundPublisher_MQTT(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMQTT,
			},
		}}

	pub, err := sdk.AddBackgroundPublisher(1)

	require.Error(t, err)
	require.Nil(t, pub)
}

func TestAddBackgroundPublisher_HTTP(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeHTTP,
			},
		}}

	pub, err := sdk.AddBackgroundPublisher(1)

	require.Error(t, err)
	require.Nil(t, pub)
}

func TestSetupHTTPTrigger(t *testing.T) {
	sdk := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: "htTp",
			},
		},
	}

	testRuntime := runtime.NewFunctionPipelineRuntime("", nil, dic)
	testRuntime.SetDefaultFunctionsPipeline(nil)

	sdk.runtime = testRuntime

	trigger := sdk.setupTrigger(sdk.config)
	result := IsInstanceOf(trigger, (*triggerHttp.Trigger)(nil))
	assert.True(t, result, "Expected Instance of HTTP Trigger")
}

func TestSetupMessageBusTrigger(t *testing.T) {
	sdk := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
		},
	}
	testRuntime := runtime.NewFunctionPipelineRuntime("", nil, dic)
	testRuntime.SetDefaultFunctionsPipeline(nil)

	sdk.runtime = testRuntime

	trigger := sdk.setupTrigger(sdk.config)
	result := IsInstanceOf(trigger, (*messagebus.Trigger)(nil))
	assert.True(t, result, "Expected Instance of Message Bus Trigger")
}

func TestSetDefaultFunctionsPipelineNoTransforms(t *testing.T) {
	sdk := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
		},
	}
	err := sdk.SetDefaultFunctionsPipeline()
	require.Error(t, err, "There should be an error")
	assert.Equal(t, "no transforms provided to pipeline", err.Error())
}

func TestSetDefaultFunctionsPipelineOneTransform(t *testing.T) {
	service := Service{
		lc:      lc,
		dic:     dic,
		runtime: runtime.NewFunctionPipelineRuntime("", nil, dic),
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
		},
	}
	function := func(appContext interfaces.AppFunctionContext, data interface{}) (bool, interface{}) {
		return true, nil
	}

	err := service.SetDefaultFunctionsPipeline(function)
	require.NoError(t, err)
}

func TestService_AddFunctionsPipelineForTopics(t *testing.T) {
	service := Service{
		lc:      lc,
		dic:     dic,
		runtime: runtime.NewFunctionPipelineRuntime("", nil, dic),
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
		},
	}

	tags := builtin.NewTags(nil)

	transforms := []interfaces.AppFunction{tags.AddTags}

	err := service.SetDefaultFunctionsPipeline(transforms...)

	require.NoError(t, err)

	defaultTopics := []string{"#"}

	tests := []struct {
		name        string
		id          string
		trigger     string
		topics      []string
		transforms  []interfaces.AppFunction
		expectError bool
	}{
		{"Happy Path", "123", TriggerTypeMessageBus, defaultTopics, transforms, false},
		{"Duplicate Id", interfaces.DefaultPipelineId, TriggerTypeMessageBus, defaultTopics, transforms, true},
		{"Happy Path Custom", "124", "CUSTOM TRIGGER", defaultTopics, transforms, false},
		{"Empty Topic", "125", TriggerTypeMessageBus, []string{" "}, transforms, true},
		{"Empty Topics", "126", TriggerTypeMessageBus, nil, transforms, true},
		{"No Transforms", "127", TriggerTypeMessageBus, defaultTopics, nil, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service.config.Trigger.Type = test.trigger

			err := service.AddFunctionsPipelineForTopics(test.id, test.topics, test.transforms...)
			if test.expectError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			actual := service.runtime.GetPipelineById(test.id)
			assert.Equal(t, transforms, actual.Transforms)
		})
	}
}

func TestService_SetFunctionsPipelineTopics(t *testing.T) {
	service := Service{
		lc:      lc,
		dic:     dic,
		runtime: runtime.NewFunctionPipelineRuntime("", nil, dic),
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
			MessageBus: config.MessageBusInfo{
				BaseTopicPrefix: "base/two",
			},
		},
	}

	tags := builtin.NewTags(nil)

	transforms := []interfaces.AppFunction{tags.AddTags}
	topics := []string{"a/b", "a/c"}
	bustopics := []string{"base/two/a/b", "base/two/a/c"}
	err := service.AddFunctionsPipelineForTopics("pl", topics, transforms...)
	require.NoError(t, err)
	assert.Equal(t, bustopics, service.runtime.GetPipelineById("pl").Topics)

	topics = append(topics, "c/d/e")
	bustopics = append(bustopics, "base/two/c/d/e")
	err = service.SetFunctionsPipelineTopics("pl", topics)
	require.NoError(t, err)
	assert.Equal(t, bustopics, service.runtime.GetPipelineById("pl").Topics)
	err = service.SetFunctionsPipelineTopics("pl", nil)
	require.Error(t, err)
	assert.Equal(t, bustopics, service.runtime.GetPipelineById("pl").Topics)
	topics = append(topics, "")
	err = service.SetFunctionsPipelineTopics("pl", topics)
	require.Error(t, err)
	assert.Equal(t, bustopics, service.runtime.GetPipelineById("pl").Topics)
}

func TestService_RemoveAllFunctionPipelines(t *testing.T) {
	service := Service{
		lc:      lc,
		dic:     dic,
		runtime: runtime.NewFunctionPipelineRuntime("", nil, dic),
		config: &common.ConfigurationStruct{
			Trigger: common.TriggerInfo{
				Type: TriggerTypeMessageBus,
			},
		},
	}

	id := "121"
	tags := builtin.NewTags(nil)
	transforms := []interfaces.AppFunction{tags.AddTags, tags.AddTags}
	defaultTopics := []string{"#"}

	err := service.AddFunctionsPipelineForTopics(id, defaultTopics, transforms...)
	require.NoError(t, err)

	service.RemoveAllFunctionPipelines()
	actual := service.runtime.GetPipelineById(id)
	require.Nil(t, actual)
}

func TestApplicationSettings(t *testing.T) {
	expectedSettingKey := "ApplicationName"
	expectedSettingValue := "simple-filter-xml"

	sdk := Service{
		config: &common.ConfigurationStruct{
			ApplicationSettings: map[string]string{
				"ApplicationName": "simple-filter-xml",
			},
		},
	}

	appSettings := sdk.ApplicationSettings()
	require.NotNil(t, appSettings, "returned application settings is nil")

	actual, ok := appSettings[expectedSettingKey]
	require.True(t, ok, "expected application setting key not found")
	assert.Equal(t, expectedSettingValue, actual, "actual application setting value not as expected")
}

func TestApplicationSettingsNil(t *testing.T) {
	sdk := Service{
		config: &common.ConfigurationStruct{},
	}

	appSettings := sdk.ApplicationSettings()
	require.Nil(t, appSettings, "returned application settings expected to be nil")
}

func TestGetAppSetting(t *testing.T) {
	goodSettingName := "ExportUrl"
	expectedGoodValue := "http:/somewhere.com"
	badSettingName := "DeviceName"

	svc := Service{
		config: &common.ConfigurationStruct{
			ApplicationSettings: map[string]string{
				goodSettingName: expectedGoodValue,
			},
		},
	}

	actual, err := svc.GetAppSetting(goodSettingName)
	require.NoError(t, err)
	assert.EqualValues(t, expectedGoodValue, actual, "actual application setting values not as expected")

	_, err = svc.GetAppSetting(badSettingName)
	require.Error(t, err)
	assert.EqualError(t, err, fmt.Sprintf("%s setting not found in ApplicationSettings section", badSettingName))

	svc.config.ApplicationSettings = nil
	_, err = svc.GetAppSetting(goodSettingName)
	require.Error(t, err)
	assert.EqualError(t, err, fmt.Sprintf("%s setting not found: ApplicationSettings section is missing", goodSettingName))
}

func TestGetAppSettingStrings(t *testing.T) {
	setting := "DeviceNames"
	expected := []string{"dev1", "dev2"}

	sdk := Service{
		config: &common.ConfigurationStruct{
			ApplicationSettings: map[string]string{
				"DeviceNames": "dev1,   dev2",
			},
		},
	}

	actual, err := sdk.GetAppSettingStrings(setting)
	require.NoError(t, err, "unexpected error")
	assert.EqualValues(t, expected, actual, "actual application setting values not as expected")
}

func TestGetAppSettingStringsSettingMissing(t *testing.T) {
	setting := "DeviceNames"
	expected := "setting not found in ApplicationSettings"

	sdk := Service{
		config: &common.ConfigurationStruct{
			ApplicationSettings: map[string]string{},
		},
	}

	_, err := sdk.GetAppSettingStrings(setting)
	require.Error(t, err, "Expected an error")
	assert.Contains(t, err.Error(), expected, "Error not as expected")
}

func TestGetAppSettingStringsNoAppSettings(t *testing.T) {
	setting := "DeviceNames"
	expected := "ApplicationSettings section is missing"

	sdk := Service{
		config: &common.ConfigurationStruct{},
	}

	_, err := sdk.GetAppSettingStrings(setting)
	require.Error(t, err, "Expected an error")
	assert.Contains(t, err.Error(), expected, "Error not as expected")
}

func TestLoadConfigurableFunctionPipelinesDefaultNotFound(t *testing.T) {
	service := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Writable: common.WritableInfo{
				Pipeline: common.PipelineInfo{
					ExecutionOrder:    "Bogus",
					PerTopicPipelines: make(map[string]common.TopicPipeline),
					Functions:         make(map[string]common.PipelineFunction),
				},
			},
		},
	}

	tests := []struct {
		name                   string
		defaultExecutionOrder  string
		perTopicExecutionOrder string
	}{
		{"Default Not Found", "Bogus", ""},
		{"PerTopicNotFound", "", "Bogus"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := service.config.SetWritableInfo("Pipeline.ExecutionOrder", test.defaultExecutionOrder)
			assert.NoError(t, err)
			if len(test.perTopicExecutionOrder) > 0 {
				service.config.GetWritableInfo().Pipeline.PerTopicPipelines["bogus"] = common.TopicPipeline{
					Id:             "bogus",
					Topics:         "#",
					ExecutionOrder: test.perTopicExecutionOrder,
				}
			}

			appFunctions, err := service.LoadConfigurableFunctionPipelines()
			require.Error(t, err, "expected error for function not found in config")
			assert.Contains(t, err.Error(), "function 'Bogus' configuration not found in Pipeline.Functions section")
			assert.Nil(t, appFunctions, "expected app functions list to be nil")

		})
	}
}

func TestLoadConfigurableFunctionPipelinesNotABuiltInSdkFunction(t *testing.T) {
	functions := make(map[string]common.PipelineFunction)
	functions["Bogus"] = common.PipelineFunction{}

	sdk := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Writable: common.WritableInfo{
				Pipeline: common.PipelineInfo{
					ExecutionOrder: "Bogus",
					Functions:      functions,
				},
			},
		},
	}

	appFunctions, err := sdk.LoadConfigurableFunctionPipelines()
	require.Error(t, err, "expected error")
	assert.Contains(t, err.Error(), "function Bogus is not a built in SDK function")
	assert.Nil(t, appFunctions, "expected app functions list to be nil")
}

func TestLoadConfigurableFunctionPipelinesNumFunctions(t *testing.T) {
	expectedPipelinesCount := 2
	expectedTransformsCount := 3
	perTopicPipelineId := "pre-topic"

	transforms := make(map[string]common.PipelineFunction)
	transforms["FilterByDeviceName"] = common.PipelineFunction{
		Parameters: map[string]string{"DeviceNames": "Random-Float-Device, Random-Integer-Device"},
	}
	transforms["Transform"] = common.PipelineFunction{
		Parameters: map[string]string{TransformType: TransformXml},
	}
	transforms["SetResponseData"] = common.PipelineFunction{}

	sdk := Service{
		lc:  lc,
		dic: dic,
		config: &common.ConfigurationStruct{
			Writable: common.WritableInfo{
				Pipeline: common.PipelineInfo{
					ExecutionOrder: "FilterByDeviceName, Transform, SetResponseData",
					PerTopicPipelines: map[string]common.TopicPipeline{
						perTopicPipelineId: {
							Id:             perTopicPipelineId,
							Topics:         "#",
							ExecutionOrder: "FilterByDeviceName, Transform, SetResponseData",
						},
					},
					Functions: transforms,
				},
			},
		},
	}

	pipelines, err := sdk.LoadConfigurableFunctionPipelines()
	require.NoError(t, err)
	require.NotNil(t, pipelines, "expected app pipelines list to be set")
	assert.Equal(t, expectedPipelinesCount, len(pipelines))

	pipeline, found := pipelines[interfaces.DefaultPipelineId]
	require.True(t, found)
	assert.Equal(t, expectedTransformsCount, len(pipeline.Transforms))

	pipeline, found = pipelines[perTopicPipelineId]
	require.True(t, found)
	assert.Equal(t, expectedTransformsCount, len(pipeline.Transforms))
}

func TestTargetType(t *testing.T) {
	functions := make(map[string]common.PipelineFunction)
	functions["Compress"] = common.PipelineFunction{
		Parameters: map[string]string{Algorithm: CompressGZIP},
	}
	functions["SetResponseData"] = common.PipelineFunction{}
	tests := []struct {
		name               string
		targetTypeName     string
		expectedTargetType interface{}
		expectErr          bool
	}{
		{"raw", rawTargetType, &[]byte{}, false},
		{"metric", metricTargetType, &dtos.Metric{}, false},
		{"event", eventTargetType, &dtos.Event{}, false},
		{"empty", emptyTargetType, &dtos.Event{}, false},
		{"raW wrong case", "raW", &[]byte{}, false},
		{"eveNt wrong case", "eveNt", &dtos.Event{}, false},
		{"meTric wrong case", "meTric", &dtos.Metric{}, false},
		{"wrong value", "meric", nil, true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sdk := Service{
				lc:  lc,
				dic: dic,
				config: &common.ConfigurationStruct{
					Writable: common.WritableInfo{
						Pipeline: common.PipelineInfo{
							ExecutionOrder: "Compress, SetResponseData",
							TargetType:     test.targetTypeName,
							Functions:      functions,
						},
					},
				},
			}

			_, err := sdk.LoadConfigurableFunctionPipelines()
			if (err != nil) != test.expectErr {
				t.Errorf("sdk.LoadConfigurableFunctionPipelines() error = %v, wantErr %v", err, test.expectErr)
				return
			}
			if sdk.targetType != nil {
				assert.Equal(t, reflect.Pointer, reflect.TypeOf(sdk.targetType).Kind())
				assert.Equal(t, test.expectedTargetType, sdk.targetType)
			}

		})
	}

}

func TestSetServiceKey(t *testing.T) {
	sdk := Service{
		lc:                       lc,
		serviceKey:               "MyAppService",
		profileSuffixPlaceholder: interfaces.ProfileSuffixPlaceholder,
	}

	tests := []struct {
		name                          string
		profile                       string
		profileEnvVar                 string
		profileEnvValue               string
		serviceKeyEnvValue            string
		serviceKeyCommandLineOverride string
		originalServiceKey            string
		expectedServiceKey            string
	}{
		{
			name:               "No profile",
			originalServiceKey: "MyAppService" + interfaces.ProfileSuffixPlaceholder,
			expectedServiceKey: "MyAppService",
		},
		{
			name:               "Profile specified, no override",
			profile:            "mqtt-export",
			originalServiceKey: "MyAppService-" + interfaces.ProfileSuffixPlaceholder,
			expectedServiceKey: "MyAppService-mqtt-export",
		},
		{
			name:               "Profile specified with override",
			profile:            "rules-engine",
			profileEnvVar:      envProfile,
			profileEnvValue:    "rules-engine-redis",
			originalServiceKey: "MyAppService-" + interfaces.ProfileSuffixPlaceholder,
			expectedServiceKey: "MyAppService-rules-engine-redis",
		},
		{
			name:               "No profile specified with override",
			profileEnvVar:      envProfile,
			profileEnvValue:    "http-export",
			originalServiceKey: "MyAppService-" + interfaces.ProfileSuffixPlaceholder,
			expectedServiceKey: "MyAppService-http-export",
		},
		{
			name:               "No ProfileSuffixPlaceholder with override",
			profileEnvVar:      envProfile,
			profileEnvValue:    "my-profile",
			originalServiceKey: "MyCustomAppService",
			expectedServiceKey: "MyCustomAppService",
		},
		{
			name:               "No ProfileSuffixPlaceholder with profile specified, no override",
			profile:            "my-profile",
			originalServiceKey: "MyCustomAppService",
			expectedServiceKey: "MyCustomAppService",
		},
		{
			name:                          "Service Key command-line override, no profile",
			serviceKeyCommandLineOverride: "MyCustomAppService",
			originalServiceKey:            "AppService",
			expectedServiceKey:            "MyCustomAppService",
		},
		{
			name:                          "Service Key command-line override, with profile",
			serviceKeyCommandLineOverride: "AppService-<profile>-MyCloud",
			profile:                       "http-export",
			originalServiceKey:            "AppService",
			expectedServiceKey:            "AppService-http-export-MyCloud",
		},
		{
			name:               "Service Key ENV override, no profile",
			serviceKeyEnvValue: "MyCustomAppService",
			originalServiceKey: "AppService",
			expectedServiceKey: "MyCustomAppService",
		},
		{
			name:               "Service Key ENV override, with profile",
			serviceKeyEnvValue: "AppService-<profile>-MyCloud",
			profile:            "http-export",
			originalServiceKey: "AppService",
			expectedServiceKey: "AppService-http-export-MyCloud",
		},
	}

	// Just in case...
	os.Clearenv()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if len(test.profileEnvVar) > 0 && len(test.profileEnvValue) > 0 {
				err := os.Setenv(test.profileEnvVar, test.profileEnvValue)
				require.NoError(t, err)
			}
			if len(test.serviceKeyEnvValue) > 0 {
				err := os.Setenv(envServiceKey, test.serviceKeyEnvValue)
				require.NoError(t, err)
			}
			defer os.Clearenv()

			if len(test.serviceKeyCommandLineOverride) > 0 {
				sdk.commandLine.serviceKeyOverride = test.serviceKeyCommandLineOverride
			}

			sdk.serviceKey = test.originalServiceKey
			sdk.setServiceKey(test.profile)

			assert.Equal(t, test.expectedServiceKey, sdk.serviceKey)
		})
	}
}

func TestStop(t *testing.T) {
	stopCalled := false

	sdk := Service{
		ctx: contextGroup{
			stop: func() {
				stopCalled = true
			},
		},
		lc: logger.NewMockClient(),
	}

	sdk.Stop()
	require.True(t, stopCalled, "Cancel function set at svc.stop should be called if set")

	sdk.ctx.stop = nil
	sdk.Stop() //should avoid nil pointer
}

func TestFindMatchingFunction(t *testing.T) {
	svc := Service{
		lc:                       lc,
		dic:                      dic,
		serviceKey:               "MyAppService",
		profileSuffixPlaceholder: interfaces.ProfileSuffixPlaceholder,
	}

	configurable := reflect.ValueOf(NewConfigurable(svc.lc, svc.SecretProvider()))

	tests := []struct {
		Name         string
		FunctionName string
		ExpectError  bool
	}{
		{"valid exact match AddTags", "AddTags", false},
		{"valid exact match HTTPExport", "HTTPExport", false},
		{"valid starts with match AddTags", "AddTagsExtra", false},
		{"valid starts with match HTTPExport", "HTTPExport2", false},
		{"invalid no match", "Bogus", true},
		{"invalid doesn't start with", "NextHTTPExport", true},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			_, _, err := svc.findMatchingFunction(configurable, test.FunctionName)
			if test.ExpectError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
		})
	}
}

func TestService_EventClient(t *testing.T) {
	actual := target.EventClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.EventClientName: func(get di.Get) interface{} {
			return clients.NewEventClient(baseUrl+"59880", nil, false)
		},
	})

	actual = target.EventClient()
	assert.NotNil(t, actual)
}

func TestService_ReadingClient(t *testing.T) {
	actual := target.ReadingClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.ReadingClientName: func(get di.Get) interface{} {
			return clients.NewReadingClient(baseUrl+"59880", nil, false)
		},
	})

	actual = target.ReadingClient()
	assert.NotNil(t, actual)
}

func TestService_CommandClient(t *testing.T) {
	actual := target.CommandClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.CommandClientName: func(get di.Get) interface{} {
			return clients.NewCommandClient(baseUrl+"59882", nil, false)
		},
	})

	actual = target.CommandClient()
	assert.NotNil(t, actual)
}

func TestService_DeviceServiceClient(t *testing.T) {
	actual := target.DeviceServiceClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.DeviceServiceClientName: func(get di.Get) interface{} {
			return clients.NewDeviceServiceClient(baseUrl+"59881", nil, false)
		},
	})

	actual = target.DeviceServiceClient()
	assert.NotNil(t, actual)

}

func TestService_DeviceProfileClient(t *testing.T) {
	actual := target.DeviceProfileClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.DeviceProfileClientName: func(get di.Get) interface{} {
			return clients.NewDeviceProfileClient(baseUrl+"59881", nil, false)
		},
	})

	actual = target.DeviceProfileClient()
	assert.NotNil(t, actual)
}

func TestService_DeviceClient(t *testing.T) {
	actual := target.DeviceClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.DeviceClientName: func(get di.Get) interface{} {
			return clients.NewDeviceClient(baseUrl+"59881", nil, false)
		},
	})

	actual = target.DeviceClient()
	assert.NotNil(t, actual)

}

func TestService_NotificationClient(t *testing.T) {
	actual := target.NotificationClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.NotificationClientName: func(get di.Get) interface{} {
			return clients.NewNotificationClient(baseUrl+"59860", nil, false)
		},
	})

	actual = target.NotificationClient()
	assert.NotNil(t, actual)

}

func TestService_SubscriptionClient(t *testing.T) {
	actual := target.SubscriptionClient()
	assert.Nil(t, actual)

	dic.Update(di.ServiceConstructorMap{
		bootstrapContainer.SubscriptionClientName: func(get di.Get) interface{} {
			return clients.NewSubscriptionClient(baseUrl+"59860", nil, false)
		},
	})

	actual = target.SubscriptionClient()
	assert.NotNil(t, actual)
}

func TestService_MetricsManager(t *testing.T) {
	// MetricsManager Mock added to DIC in TestMain()
	actual := target.MetricsManager()
	assert.NotNil(t, actual)
}

func TestService_LoggingClient(t *testing.T) {
	actual := target.LoggingClient()
	assert.NotNil(t, actual)
}

func TestService_BuildContext(t *testing.T) {
	sdk := Service{
		dic: dic,
	}

	correlationId := uuid.NewString()

	contentType := uuid.NewString()

	appCtx := sdk.BuildContext(correlationId, contentType)

	require.NotNil(t, appCtx)

	require.Equal(t, correlationId, appCtx.CorrelationID())
	require.Equal(t, contentType, appCtx.InputContentType())

	castCtx := appCtx.(*appfunction.Context)

	require.NotNil(t, castCtx)
	require.Equal(t, dic, castCtx.Dic)
}

func TestService_SecretProvider(t *testing.T) {
	sdk := Service{
		dic: dic,
	}

	actual := sdk.SecretProvider()
	require.NotNil(t, actual)
	assert.Equal(t, mockSecretProvider, actual)
}

func TestService_AppContext(t *testing.T) {
	expected, cancel := context.WithCancel(context.Background())
	sdk := Service{
		ctx: contextGroup{
			appCtx: expected,
		},
	}

	actual := sdk.AppContext()
	assert.Equal(t, expected, actual)
	// Linter requires use cancel function
	cancel()
}

func TestService_Publish(t *testing.T) {
	tests := []struct {
		name          string
		message       string
		publishErr    error
		config        *common.ConfigurationStruct
		expectedError error
		expectedTopic string
	}{
		{
			name: "No message bus config",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled: true,
				},
			},
			message:       "test",
			expectedError: errors.New(messageBusDisabledErr),
		},
		{
			name: "valid publish",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled:        false,
					BaseTopicPrefix: "test",
				},
				Trigger: common.TriggerInfo{
					PublishTopic: "test",
				},
			},
			expectedTopic: "test/test",
			message:       "test",
			publishErr:    nil,
			expectedError: nil,
		},
		{
			name: "publish error",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled:        false,
					BaseTopicPrefix: "test",
				},
				Trigger: common.TriggerInfo{
					PublishTopic: "test",
				},
			},
			expectedTopic: "test/test",
			message:       "test",
			publishErr:    errors.New("failed"),
			expectedError: fmt.Errorf("%v: failed", publishDataErr),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mockMessageClient *messageMocks.MessageClient
			if !tt.config.MessageBus.Disabled {
				mockMessageClient = &messageMocks.MessageClient{}
				mockMessageClient.On("Connect").Return(nil)
				mockMessageClient.On("Publish", mock.Anything, tt.expectedTopic).Return(tt.publishErr)
			}

			publishDic := di.NewContainer(di.ServiceConstructorMap{
				bootstrapContainer.LoggingClientInterfaceName: func(get di.Get) interface{} {
					return logger.NewMockClient()
				},
				bootstrapContainer.MessagingClientName: func(get di.Get) interface{} {
					if mockMessageClient == nil {
						return nil
					}
					return mockMessageClient
				},
			})

			svc := &Service{
				dic:    publishDic,
				config: tt.config,
			}

			err := svc.Publish(tt.message, coreCommon.ContentTypeJSON)
			require.Equal(t, tt.expectedError, err)
		})
	}
}

func TestService_PublishWithTopic(t *testing.T) {
	tests := []struct {
		name          string
		topic         string
		message       string
		publishErr    error
		expectedTopic string
		expectedError error
		config        *common.ConfigurationStruct
		wantErr       bool
	}{
		{
			name: "No message bus config",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled: true,
				},
			},
			message:       "test",
			expectedError: errors.New(messageBusDisabledErr),
			wantErr:       true,
		},
		{
			name: "valid publish",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled:        false,
					BaseTopicPrefix: "test",
				},
			},
			topic:         "test_topic",
			expectedTopic: "test/test_topic",
			message:       "test",
			publishErr:    nil,
			wantErr:       false,
		},
		{
			name: "publish error",
			config: &common.ConfigurationStruct{
				MessageBus: config.MessageBusInfo{
					Disabled:        false,
					BaseTopicPrefix: "test",
				},
			},
			topic:         "test_topic",
			expectedTopic: "test/test_topic",
			message:       "test",
			publishErr:    errors.New("failed"),
			expectedError: fmt.Errorf("%v: failed", publishDataErr),
			wantErr:       true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mockMessageClient *messageMocks.MessageClient
			if !tt.config.MessageBus.Disabled {
				mockMessageClient = &messageMocks.MessageClient{}
				mockMessageClient.On("Connect").Return(nil)
				mockMessageClient.On("Publish", mock.Anything, tt.expectedTopic).Return(tt.publishErr)
			}

			publishDic := di.NewContainer(di.ServiceConstructorMap{
				bootstrapContainer.LoggingClientInterfaceName: func(get di.Get) interface{} {
					return logger.NewMockClient()
				},
				bootstrapContainer.MessagingClientName: func(get di.Get) interface{} {
					// ensures nil is returned in PublishWIthTopic
					if mockMessageClient == nil {
						return nil
					}
					return mockMessageClient
				},
			})

			svc := &Service{
				dic:    publishDic,
				config: tt.config,
			}

			err := svc.PublishWithTopic(tt.topic, tt.message, coreCommon.ContentTypeJSON)
			require.Equal(t, tt.expectedError, err)

		})
	}
}
