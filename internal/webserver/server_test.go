//
// Copyright (c) 2021 Intel Corporation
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

package webserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	bootstrapContainer "github.com/edgexfoundry/go-mod-bootstrap/v4/bootstrap/container"
	"github.com/edgexfoundry/go-mod-bootstrap/v4/bootstrap/interfaces/mocks"
	bootstrapConfig "github.com/edgexfoundry/go-mod-bootstrap/v4/config"
	"github.com/edgexfoundry/go-mod-bootstrap/v4/di"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/clients/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/bootstrap/container"
	"github.com/edgexfoundry/app-functions-sdk-go/v4/internal/common"
)

var dic *di.Container

func TestMain(m *testing.M) {
	dic = di.NewContainer(di.ServiceConstructorMap{
		bootstrapContainer.LoggingClientInterfaceName: func(get di.Get) interface{} {
			return logger.NewMockClient()
		},
		container.ConfigurationName: func(get di.Get) interface{} {
			return &common.ConfigurationStruct{}
		},
		bootstrapContainer.SecretProviderName: func(get di.Get) interface{} {
			return &mocks.SecretProvider{}
		},
	})

	os.Exit(m.Run())
}

func TestAddRoute(t *testing.T) {
	routePath := "/testRoute"
	testHandler := func(c echo.Context) error { return nil }

	webserver := NewWebServer(dic, echo.New(), uuid.NewString())
	webserver.AddRoute(routePath, testHandler, []string{http.MethodGet})

	// Malformed path no slash
	routePath = "testRoute"
	webserver.AddRoute(routePath, testHandler, nil)
}

func TestStartWebServerHTTPSMissingSecretData(t *testing.T) {
	tests := []struct {
		name       string
		secretData map[string]string
		wantErr    string
	}{
		{"missing cert", map[string]string{"key": "k"}, "HTTPS Cert"},
		{"missing key", map[string]string{"cert": "c"}, "HTTPS Key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := &mocks.SecretProvider{}
			provider.On("GetSecret", "https").Return(tt.secretData, nil)

			config := &common.ConfigurationStruct{
				Service:    bootstrapConfig.ServiceInfo{Host: "127.0.0.1", Port: 0, RequestTimeout: "1s"},
				HttpServer: common.HttpConfig{Protocol: "https", SecretName: "https", HTTPSCertName: "cert", HTTPSKeyName: "key"},
			}
			testDic := di.NewContainer(di.ServiceConstructorMap{
				bootstrapContainer.LoggingClientInterfaceName: func(get di.Get) interface{} { return logger.NewMockClient() },
				container.ConfigurationName:                   func(get di.Get) interface{} { return config },
				bootstrapContainer.SecretProviderName:         func(get di.Get) interface{} { return provider },
			})

			errs := make(chan error, 1)
			NewWebServer(testDic, echo.New(), uuid.NewString()).StartWebServer(errs)

			select {
			case err := <-errs:
				require.ErrorContains(t, err, tt.wantErr)
				provider.AssertExpectations(t)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for web server error")
			}
		})
	}
}

func TestSetupTriggerRoute(t *testing.T) {
	envDisableSecurity := os.Getenv("EDGEX_DISABLE_JWT_VALIDATION")
	_ = os.Setenv("EDGEX_DISABLE_JWT_VALIDATION", "true")
	defer func() {
		_ = os.Setenv("EDGEX_DISABLE_JWT_VALIDATION", envDisableSecurity)
	}()

	webserver := NewWebServer(dic, echo.New(), uuid.NewString())

	handlerFunctionNotCalled := true
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte("test"))
		require.NoError(t, err)
		handlerFunctionNotCalled = false
	}

	webserver.SetupTriggerRoute(internal.ApiTriggerRoute, handler)

	req, _ := http.NewRequest(http.MethodPost, internal.ApiTriggerRoute, nil)
	rr := httptest.NewRecorder()
	webserver.router.ServeHTTP(rr, req)

	body := rr.Body.String()

	assert.Equal(t, "test", body)
	assert.False(t, handlerFunctionNotCalled, "expected handler function to be called")
}
