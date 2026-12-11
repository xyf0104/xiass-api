package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAICompactFallbackPassthroughEntry(t *testing.T) {
	for _, mode := range []string{"http", "stream", "sse-to-json"} {
		t.Run(mode, func(t *testing.T) {
			stream := mode == "stream"
			body := []byte(fmt.Sprintf(`{"model":"gpt-5.4","stream":%t,"input":[{"type":"compaction_trigger"}]}`, stream))
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
			MarkOpenAINativeCompactionV2(c)
			failure := `{"error":{"code":"model_not_found","message":"model not found"}}`
			first := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(failure))}
			if mode != "http" {
				first.StatusCode = http.StatusOK
				first.Header.Set("Content-Type", "text/event-stream")
				first.Body = io.NopCloser(strings.NewReader("event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"model_not_found\",\"message\":\"model not found\"}}}\n\n"))
			}
			successBody := `{"id":"resp_ok","model":"gpt-6.1","status":"completed","output":[],"usage":{"input_tokens":4,"output_tokens":2}}`
			contentType := "application/json"
			if stream {
				contentType = "text/event-stream"
				successBody = "data: {\"type\":\"response.completed\",\"response\":" + successBody + "}\n\ndata: [DONE]\n\n"
			}
			upstream := &httpUpstreamRecorder{responses: []*http.Response{first, {StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(successBody))}}}
			svc := openAIClientToolsTestService(upstream)
			svc.cfg.Gateway.OpenAICompactModel = "gpt-6.1"
			account := &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
			result, err := svc.forwardOpenAIPassthrough(context.Background(), c, account, body, body, "gpt-5.4", false, stream, time.Now())
			require.NoError(t, err)
			require.Len(t, upstream.bodies, 2)
			require.Equal(t, "gpt-6.1", gjson.GetBytes(upstream.bodies[1], "model").String())
			require.Equal(t, 4, result.Usage.InputTokens)
			require.Contains(t, recorder.Body.String(), "gpt-5.4")
		})
	}
}

func TestOpenAICompactFallbackSignalUnwrap(t *testing.T) {
	signal := &openAICompactFallbackSignal{message: "model not found"}
	for _, err := range []error{signal, fmt.Errorf("stream failed: %w", signal)} {
		got, ok := asOpenAICompactFallbackSignal(err)
		require.True(t, ok)
		require.Same(t, signal, got)
	}
	var typedNil *openAICompactFallbackSignal
	for _, err := range []error{nil, errors.New("other failure"), typedNil} {
		got, ok := asOpenAICompactFallbackSignal(err)
		require.False(t, ok)
		require.Nil(t, got)
	}
}

func TestOpenAICompactFallbackHTTPErrorEnvelope(t *testing.T) {
	signal := &openAICompactFallbackSignal{payload: []byte(`{"type":"response.failed","response":{"error":{"code":"unsupported_model","message":"unavailable"}}}`)}
	resp, body := openAICompactFallbackErrorResponse(&http.Response{Header: http.Header{"X-Request-Id": {"req_keep"}}}, signal)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.Equal(t, "req_keep", resp.Header.Get("x-request-id"))
	require.Equal(t, "application/json", resp.Header.Get("content-type"))
	require.Equal(t, "unsupported_model", gjson.GetBytes(body, "error.code").String())
	require.False(t, gjson.GetBytes(body, "response").Exists())
	require.True(t, gjson.GetBytes(signal.payload, "response").Exists())
	for _, upstream := range []*http.Response{nil, {}} {
		response, payload := openAICompactFallbackErrorResponse(upstream, signal)
		require.Equal(t, "application/json", response.Header.Get("content-type"))
		require.Equal(t, body, payload)
		require.NoError(t, response.Body.Close())
	}
}

func TestOpenAICompactFallbackRetryGuards(t *testing.T) {
	body := []byte(`{"model":"gpt-5.4","previous_response_id":"resp_keep","service_tier":"priority","input":[{"type":"message","content":"hello"},{"type":"compaction_trigger"}]}`)
	errorBody := []byte(`{"error":{"code":"model_not_found","message":"model not found"}}`)
	for _, tc := range []struct {
		name, path, fallback string
		body                 []byte
		status               int
		account              *Account
		alreadyRetried       bool
		wantRetry            bool
	}{
		{name: "native", path: "/v1/responses", fallback: "gpt-6.1", body: body, status: 400, wantRetry: true},
		{name: "legacy compact", path: "/v1/responses/compact", fallback: "gpt-6.1", body: []byte(`{"model":"gpt-5.4","input":[]}`), status: 404, wantRetry: true},
		{name: "ordinary request", path: "/v1/responses", fallback: "gpt-6.1", body: []byte(`{"model":"gpt-5.4","input":[]}`), status: 400},
		{name: "already retried", path: "/v1/responses", fallback: "gpt-6.1", body: body, status: 400, alreadyRetried: true},
		{name: "same model", path: "/v1/responses", fallback: "gpt-5.4", body: body, status: 400},
		{name: "unconfigured", path: "/v1/responses", body: body, status: 400},
		{name: "unauthorized", path: "/v1/responses", fallback: "gpt-6.1", body: body, status: 401},
		{name: "forbidden", path: "/v1/responses", fallback: "gpt-6.1", body: body, status: 403},
		{name: "rate limited", path: "/v1/responses", fallback: "gpt-6.1", body: body, status: 429},
		{name: "retired oauth target", path: "/v1/responses", fallback: "gpt-5.5", body: body, status: 400, account: &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
			svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{OpenAICompactModel: tc.fallback}}}
			got, model, retry := svc.prepareOpenAICompactFallbackRetry(c, tc.account, "gpt-5.4", tc.body, tc.status, "model not found", errorBody, tc.alreadyRetried)
			require.Equal(t, tc.wantRetry, retry)
			require.Equal(t, tc.path, c.Request.URL.Path)
			if retry {
				require.Equal(t, tc.fallback, model)
				require.Equal(t, model, gjson.GetBytes(got, "model").String())
				for _, path := range []string{"previous_response_id", "service_tier", "input"} {
					require.Equal(t, gjson.GetBytes(tc.body, path).Raw, gjson.GetBytes(got, path).Raw)
				}
			} else {
				require.Empty(t, model)
				require.Equal(t, tc.body, got)
			}
		})
	}
}

func TestOpenAICompactModelFailurePreservesBusinessErrors(t *testing.T) {
	for _, tc := range []struct {
		payload string
		want    bool
	}{
		{`{"response":{"status":"failed","error":null}}`, true},
		{`{"response":{"status":"failed","error":{"type":"permission_error","message":"workspace denied"}}}`, false},
		{`{"error":{"message":"This model output format is not supported"}}`, false},
		{`{"error":{"message":"The model gpt-test does not exist"}}`, true},
		{`{"response":{"status":"failed","error":{"message":"The model gpt-test does not exist"}}}`, true},
		{`{"error":{"code":"context_length_exceeded"}}`, true},
	} {
		require.Equal(t, tc.want, isOpenAICompactModelFailure(http.StatusBadRequest, "", []byte(tc.payload)), tc.payload)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		require.False(t, isOpenAICompactModelFailure(status, "context length exceeded", []byte(`{"error":{"code":"context_length_exceeded"}}`)))
	}
}
