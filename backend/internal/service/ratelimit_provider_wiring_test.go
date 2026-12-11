//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBedrockErrorWiring(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		message  string
		failover bool
		disable  bool
		cooldown bool
	}{
		{"blocked account", 400, "Operation not allowed", true, true, false},
		{"missing use case", 404, "Model use case details have not been submitted for this account.", true, true, false},
		{"model throttle", 429, "Too many requests, please wait before trying again.", true, false, true},
		{"content filter", 500, "Output blocked by content filtering policy", false, false, false},
		{"validation echo", 400, "Malformed request: extraneous key [Operation not allowed]", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &commandCodeRateLimitRepo{}
			cfg := &config.Config{}
			svc := &GatewayService{cfg: cfg, rateLimitService: NewRateLimitService(repo, nil, cfg, nil, nil)}
			account := &Account{ID: 77, Platform: PlatformAnthropic, Type: AccountTypeBedrock}
			resp := &http.Response{
				StatusCode: tc.status,
				Header:     http.Header{},
				Body:       io.NopCloser(bytes.NewBufferString(`{"message":"` + tc.message + `"}`)),
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			_, err := svc.handleBedrockUpstreamErrors(context.Background(), resp, c, account, "claude-sonnet-4-5")
			require.Error(t, err)
			var failover *UpstreamFailoverError
			require.Equal(t, tc.failover, errors.As(err, &failover))
			require.Equal(t, tc.disable, repo.setErrorCalls > 0)
			require.Zero(t, repo.tempCalls)
			if tc.cooldown {
				require.Len(t, repo.modelLimits, 1)
				require.WithinDuration(t, time.Now().Add(defaultRateLimit429CooldownSeconds*time.Second), repo.modelLimits["claude-sonnet-4-5"], 2*time.Second)
			} else {
				require.Empty(t, repo.modelLimits)
			}
			if !tc.failover {
				require.Equal(t, http.StatusBadRequest, rec.Code)
				require.Contains(t, rec.Body.String(), tc.message)
			}
		})
	}
}

func TestBedrockSchedulingKeyUsesClientModel(t *testing.T) {
	account := &Account{Credentials: map[string]any{"model_mapping": map[string]any{"client-model": "scheduled-model"}}}
	ctx := WithGatewaySchedulingModel(context.Background(), "client-model")
	require.Equal(t, "scheduled-model", bedrockSchedulingModelKey(ctx, account, "forward-model"))
}

func TestCommandCodeUsageErrorWiring(t *testing.T) {
	for _, status := range []int{http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			repo := &commandCodeRateLimitRepo{}
			svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			account := &Account{ID: 88, Platform: PlatformCommandCode, Type: AccountTypeAPIKey}
			disable := svc.HandleUpstreamError(context.Background(), account, status, http.Header{},
				[]byte(`{"error":{"message":"You've reached your 5-hour usage limit. Resets in 2h 41m"}}`), "glm-5")
			require.Equal(t, status != http.StatusTooManyRequests, disable)
			require.Equal(t, 1, repo.tempCalls)
			require.Zero(t, repo.setErrorCalls)
			require.Contains(t, repo.lastTempReason, commandCodeUsageLimitReason)
			require.WithinDuration(t, time.Now().Add(2*time.Hour+41*time.Minute), repo.tempUntil, 2*time.Second)
		})
	}
}

func TestGatewayErrorAfterKeepaliveUsesSSE(t *testing.T) {
	svc := &GatewayService{cfg: &config.Config{}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Header("Content-Type", "text/event-stream")
	c.SSEvent("ping", "")
	c.Writer.Flush()
	resp := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{},
		Body: io.NopCloser(bytes.NewBufferString(`{"error":{"type":"invalid_request_error","message":"Invalid field"}}`))}
	_, err := svc.handleErrorResponse(context.Background(), resp, c, &Account{Platform: PlatformAnthropic})
	require.Error(t, err)
	require.Contains(t, rec.Body.String(), "event:error")
	require.Contains(t, rec.Body.String(), "Invalid field")
	require.Equal(t, http.StatusOK, rec.Code)
}
