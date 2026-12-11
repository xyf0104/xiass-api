//go:build unit

package service

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	openAICheapFixtureModel  = "gpt-5.4-nano"
	openAIPriceyFixtureModel = "gpt-5.5"
)

func orderedResponseBillingModels(t *testing.T, svc *BillingService, tokens UsageTokens, a, b string) (string, string, *CostBreakdown, *CostBreakdown) {
	t.Helper()
	costA, err := svc.CalculateCost(a, tokens, 1.1)
	require.NoError(t, err)
	costB, err := svc.CalculateCost(b, tokens, 1.1)
	require.NoError(t, err)
	require.NotEqual(t, costA.TotalCost, costB.TotalCost, "fixture prices for %s and %s must differ", a, b)
	require.True(t, svc.HasIdentifiedTokenPricing(a))
	require.True(t, svc.HasIdentifiedTokenPricing(b))
	if costA.TotalCost < costB.TotalCost {
		return a, b, costA, costB
	}
	return b, a, costB, costA
}

func nativeAnthropicTestAccount() *Account {
	return nativeAnthropicReasoningTestAccount()
}

func nativeAnthropicStreamResponse() *http.Response {
	return nativeAnthropicReasoningStreamResponse()
}

func chatMetaStreamUpstream() *httpUpstreamRecorder {
	return &httpUpstreamRecorder{resp: nativeAnthropicStreamResponse()}
}

func chatMetaContext(body []byte) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}
