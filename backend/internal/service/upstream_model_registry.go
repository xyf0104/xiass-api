package service

import (
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
)

func upstreamModelRegistryBaseURL(account *Account) string {
	if account == nil {
		return ""
	}
	switch {
	case account.IsOpenAI() || account.IsMultiProtocolAPIKey():
		return account.GetOpenAIFormatBaseURL()
	case account.IsGrok():
		return account.GetGrokBaseURL()
	case account.IsGemini():
		return account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
	case account.IsAnthropic():
		if baseURL := strings.TrimSpace(account.GetCredential("base_url")); baseURL != "" {
			return baseURL
		}
		return "https://api.anthropic.com"
	case account.Platform == PlatformAntigravity:
		return account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
	default:
		return strings.TrimSpace(account.GetCredential("base_url"))
	}
}
