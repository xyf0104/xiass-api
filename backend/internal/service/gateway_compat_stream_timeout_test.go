//go:build unit

package service

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAnthropicCompatStreamIdleTimeout(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		for _, stream := range []bool{false, true} {
			for _, partial := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stream=%t/partial=%t", endpoint, stream, partial), func(t *testing.T) {
					t.Parallel()
					body, writer := io.Pipe()
					t.Cleanup(func() { _ = body.Close(); _ = writer.Close() })
					if partial {
						go func() {
							_, _ = io.WriteString(writer, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_partial\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":10}}}\n\n")
						}()
					}
					upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
						StatusCode: http.StatusOK, Header: make(http.Header), Body: body,
					}}
					svc := &GatewayService{
						cfg:          &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}},
						httpUpstream: upstream,
					}
					account := &Account{ID: 42, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
					request := fmt.Sprintf(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
					if endpoint == "responses" {
						request = fmt.Sprintf(`{"model":"claude-sonnet-4-5","input":"hello","stream":%t}`, stream)
					}
					recorder := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(recorder)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, strings.NewReader(request))
					var result *ForwardResult
					var err error
					if endpoint == "responses" {
						result, err = svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(request), nil)
					} else {
						result, err = svc.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(request), nil)
					}
					require.ErrorIs(t, err, errCompatStreamIdleTimeout)
					require.Contains(t, recorder.Body.String(), `"stream_timeout"`)
					require.NotContains(t, recorder.Body.String(), "[DONE]")
					require.NotContains(t, recorder.Body.String(), "response.completed")
					if stream {
						require.Equal(t, http.StatusOK, recorder.Code)
						if partial {
							require.NotNil(t, result)
							require.Equal(t, 10, result.Usage.InputTokens)
						}
					} else {
						require.Equal(t, http.StatusGatewayTimeout, recorder.Code)
						require.Nil(t, result)
					}
				})
			}
		}
	}
}

func TestAnthropicCompatBufferedStopsAtMessageStop(t *testing.T) {
	for _, endpoint := range []string{"chat/completions", "responses"} {
		t.Run(endpoint, func(t *testing.T) {
			t.Parallel()
			body, writer := io.Pipe()
			t.Cleanup(func() { _ = body.Close(); _ = writer.Close() })
			go func() { _, _ = io.WriteString(writer, namespaceToolAnthropicStream()) }()
			upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: make(http.Header), Body: body,
			}}
			svc := &GatewayService{
				cfg:          &config.Config{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: 1}},
				httpUpstream: upstream,
			}
			account := &Account{ID: 42, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
			request := `{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`
			if endpoint == "responses" {
				request = `{"model":"claude-sonnet-4-5","input":"hello"}`
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, strings.NewReader(request))
			var err error
			if endpoint == "responses" {
				_, err = svc.ForwardAsResponses(c.Request.Context(), c, account, []byte(request), nil)
			} else {
				_, err = svc.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(request), nil)
			}
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, recorder.Code)
		})
	}
}
