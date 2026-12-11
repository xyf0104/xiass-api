package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVertexLocationRoutingAndPriceMultiplier(t *testing.T) {
	account := &Account{
		Type:     AccountTypeServiceAccount,
		Platform: PlatformGemini,
		Credentials: map[string]any{
			"location": "us",
		},
	}

	require.Equal(t, "us", account.VertexLocation("gemini-3.8-flash"))
	require.Equal(t, "global", account.VertexLocation("gemini-3.1-pro-preview"))
	require.Equal(t, "aiplatform.us.rep.googleapis.com", vertexAPIHost("us"))
	require.Equal(t, "us-central1-aiplatform.googleapis.com", vertexAPIHost("us-central1"))
	require.InDelta(t, 1.1, VertexUpstreamPriceMultiplier(account, "gemini-3.8-flash", ""), 1e-12)
	require.InDelta(t, 1.0, VertexUpstreamPriceMultiplier(account, "gemini-3.8-flash", "global"), 1e-12)
}

func TestVertexAPIKeyExpressMode(t *testing.T) {
	account := &Account{
		Type:     AccountTypeServiceAccount,
		Platform: PlatformGemini,
		Credentials: map[string]any{
			"auth_mode": "apikey",
			"api_key":   "test-key",
		},
	}

	require.True(t, account.IsVertexAPIKey())
	got, err := buildVertexGeminiAccountURL(account, "gemini-3.8-flash", "streamGenerateContent", true, "")
	require.NoError(t, err)
	require.Equal(t, "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini-3.8-flash:streamGenerateContent?alt=sse", got)
}
