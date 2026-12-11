//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayUpstreamStreamingTransportLimits(t *testing.T) {
	for _, test := range []struct {
		name     string
		maxBytes int64
		maxLines int
		body     string
	}{
		{name: "event bytes", maxBytes: 50, body: "data: " + strings.Repeat("x", 24) + "\ndata: " + strings.Repeat("y", 24) + "\n\n"},
		{name: "event lines", maxLines: 2, body: ": one\n: two\n: three\n\n"},
		{name: "unterminated event", maxBytes: 50, body: "data: " + strings.Repeat("x", 24) + "\ndata: " + strings.Repeat("y", 24)},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc := newMinimalGatewayService()
			svc.cfg.Gateway.SSEEventMaxBytes = test.maxBytes
			svc.cfg.Gateway.SSEEventMaxLines = test.maxLines
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(test.body))}
			result, err := svc.handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), "model", "model", false)
			require.ErrorIs(t, err, errSSETransportLimit)
			require.NotNil(t, result)
			require.Contains(t, rec.Body.String(), "response_too_large")
			require.NotContains(t, rec.Body.String(), "data: x")
		})
	}
}

func TestGatewayUpstreamStreamingUnterminatedFinalEvent(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(map[bool]string{false: "usage", true: "terminal"}[terminal], func(t *testing.T) {
			svc := newMinimalGatewayService()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			body := "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":17}}}\n\n" +
				"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9}}"
			if terminal {
				body += "\n\ndata: {\"type\":\"message_stop\"}"
			}
			resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
			result, err := svc.handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), "model", "model", false)
			if terminal {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "missing terminal event")
			}
			require.Equal(t, 17, result.usage.InputTokens)
			require.Equal(t, 9, result.usage.OutputTokens)
			require.Contains(t, rec.Body.String(), `"output_tokens":9`)
		})
	}
}

func TestGatewayUpstreamStreamingCompositeFastPathAndCacheUsage(t *testing.T) {
	svc := newMinimalGatewayService()
	svc.cfg.Gateway.SSEQueueMaxBytes = 16
	c, rec, _ := newToolNameSplitContext(t)
	ctx := WithCompositeRouteDecision(c.Request.Context(), CompositeRouteDecision{
		Matched: true, PublicModel: "public-model", UpstreamModel: "mapped-model", TargetPlatform: PlatformAnthropic,
	})
	c.Request = c.Request.WithContext(ctx)
	body := "data: {\"type\":\"message_start\",\n" +
		"data: \"message\":{\"model\":\"server-variant\",\"usage\":{\"input_tokens\":12,\"cached_tokens\":5,\"cache_creation_input_tokens\":7,\"cache_creation\":{\"ephemeral_5m_input_tokens\":7,\"ephemeral_1h_input_tokens\":0}}}}\n\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"data: {\"type\":\"content_block_delta\",\n" +
		"data: \"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"analyze_rea01\"}}\n\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" done\\n\"},\"sequence\":9007199254740993,\"model\":\"server-variant\"}\n\n" +
		"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":8}}\n\n" +
		"data: {\"type\":\"message_stop\"}"
	resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeOAuth,
		Extra: map[string]any{"cache_ttl_override_enabled": true, "cache_ttl_override_target": "1h"}}
	result, err := svc.handleStreamingResponse(ctx, resp, c, account, time.Now(), "public-model", "mapped-model", false)
	require.NoError(t, err)
	require.Equal(t, 12, result.usage.InputTokens)
	require.Equal(t, 5, result.usage.CacheReadInputTokens)
	require.Equal(t, 7, result.usage.CacheCreationInputTokens)
	require.Zero(t, result.usage.CacheCreation5mTokens)
	require.Equal(t, 7, result.usage.CacheCreation1hTokens)
	require.Equal(t, 8, result.usage.OutputTokens)
	require.Equal(t, "server-variant", observedUpstreamResponseModel(c))
	require.False(t, observedUpstreamResponseModelConflict(c))
	require.Contains(t, rec.Body.String(), `"model":"public-model"`)
	require.NotContains(t, rec.Body.String(), "server-variant")
	require.Contains(t, rec.Body.String(), `"sequence":9007199254740993`)
	var text strings.Builder
	for _, block := range strings.Split(rec.Body.String(), "\n\n") {
		var data []string
		for _, line := range strings.Split(block, "\n") {
			if payload, ok := extractAnthropicSSEDataLine(line); ok {
				data = append(data, payload)
			}
		}
		if len(data) == 0 {
			continue
		}
		payload := strings.Join(data, "\n")
		require.True(t, gjson.Valid(payload), payload)
		_, err := text.WriteString(gjson.Get(payload, "delta.text").String())
		require.NoError(t, err)
	}
	require.Contains(t, text.String(), "read done\n")
}

func TestGatewayUpstreamStreamingErrorPreservesUsage(t *testing.T) {
	for _, header := range []string{"", "event: error\n"} {
		svc := newMinimalGatewayService()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		body := "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":23,\"output_tokens\":3}}}\n\n" +
			header + "data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n"
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
		start := time.Now()
		result, err := svc.handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, start, "model", "model", false)
		var streamErr *sseStreamErrorEventError
		require.ErrorAs(t, err, &streamErr)
		require.Equal(t, 23, result.usage.InputTokens)
		require.Equal(t, 3, result.usage.OutputTokens)
		partial := partialStreamUsageResult(c, resp, result, "model", "model", start, err)
		require.NotNil(t, partial)
		require.Equal(t, 23, partial.Usage.InputTokens)
		require.Nil(t, partialStreamUsageResult(c, resp, result, "model", "model", start, &UpstreamFailoverError{StatusCode: 503}))
	}
}

func TestGatewayUpstreamNonStreamingCompositeModel(t *testing.T) {
	svc := newMinimalGatewayService()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	ctx := WithCompositeRouteDecision(c.Request.Context(), CompositeRouteDecision{
		Matched: true, PublicModel: "public-model", UpstreamModel: "mapped-model", TargetPlatform: PlatformAnthropic,
	})
	body := `{"model":"server-variant","usage":{"input_tokens":11,"output_tokens":4},"content":[],"sequence":9007199254740993}`
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	usage, err := svc.handleNonStreamingResponse(ctx, resp, c, &Account{ID: 1}, "public-model", "mapped-model")
	require.NoError(t, err)
	require.Equal(t, 11, usage.InputTokens)
	require.Equal(t, "public-model", gjson.Get(rec.Body.String(), "model").String())
	require.Equal(t, "server-variant", observedUpstreamResponseModel(c))
	require.Contains(t, rec.Body.String(), `"sequence":9007199254740993`)
}
