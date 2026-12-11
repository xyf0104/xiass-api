package service

import (
	"context"
	"strings"
)

// Hosted providers accept Claude aliases, so catalogue prices need an explicit override.
func (s *OpenAIGatewayService) filterCNProviderBillingModelCandidates(ctx context.Context, account *Account, apiKey *APIKey, candidates []string) []string {
	if !accountServesHostedModels(account) {
		return candidates
	}
	return dropUnpricedClaudeBillingCandidates(candidates, func(model string) bool {
		return hasExplicitChannelOrGroupRate(s.resolveOpenAIChannelPricing(ctx, model, apiKey))
	})
}

func accountServesHostedModels(account *Account) bool {
	return account != nil && (account.IsCNProvider() || account.IsOpenCodeGo() || account.IsOllamaCloud())
}

func dropUnpricedClaudeBillingCandidates(candidates []string, channelPriced func(string) bool) []string {
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "claude") && !channelPriced(trimmed) {
			continue
		}
		out = append(out, candidate)
	}
	return out
}
