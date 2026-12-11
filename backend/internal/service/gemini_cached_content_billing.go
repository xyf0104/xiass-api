package service

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// cacheStoragePrice follows the billing model, then the upstream and requested models.
func (s *GatewayService) cacheStoragePrice(result *ForwardResult, billingModel string) float64 {
	if s.billingService == nil {
		return 0
	}
	for _, model := range []string{billingModel, result.UpstreamModel, result.Model} {
		if strings.TrimSpace(model) == "" {
			continue
		}
		if price := s.billingService.CacheStoragePricePerTokenHour(model); price > 0 {
			return price
		}
	}
	return 0
}

func (s *GatewayService) cacheStorageCost(result *ForwardResult, billingModel string) float64 {
	if result.CacheStorageTokenHours <= 0 {
		return 0
	}
	return result.CacheStorageTokenHours * s.cacheStoragePrice(result, billingModel)
}

// A TTL extension has storage usage without making another inference request.
func isCacheStorageOnlyResult(result *ForwardResult) bool {
	u := result.Usage
	return result.CacheStorageTokenHours > 0 && u.InputTokens == 0 && u.OutputTokens == 0 &&
		u.CacheCreationInputTokens == 0 && u.CacheReadInputTokens == 0 &&
		u.CacheCreation5mTokens == 0 && u.CacheCreation1hTokens == 0 && u.ImageOutputTokens == 0 &&
		result.ImageCount == 0 && result.AudioUsage == nil && result.SearchCount == 0
}

// CacheStoragePriced checks the same model candidates used by usage billing.
func (s *GatewayService) CacheStoragePriced(ctx context.Context, input *RecordUsageInput) bool {
	billingModel := s.recordUsageBillingModel(ctx, input.APIKey, input.Account, input.Result, input.ChannelUsageFields)
	return s.cacheStoragePrice(input.Result, billingModel) > 0
}

// QuoteUsageCost uses XIASS's request-time pricing and user/group multipliers.
func (s *GatewayService) QuoteUsageCost(ctx context.Context, input *RecordUsageInput) float64 {
	user := input.User
	if user == nil {
		user = input.APIKey.User
	}
	quotaPlatform := input.QuotaPlatform
	if quotaPlatform == "" {
		quotaPlatform = PlatformFromAPIKey(input.APIKey)
		if quotaPlatform == PlatformComposite && input.Account != nil {
			quotaPlatform = input.Account.Platform
		}
	}
	ctx = usagePricingContext(ctx, input.APIKey, quotaPlatform)
	baseMultiplier := 1.0
	if s.cfg != nil {
		baseMultiplier = s.cfg.Default.RateMultiplier
	}
	if input.APIKey.GroupID != nil && input.APIKey.Group != nil {
		baseMultiplier = input.APIKey.Group.RateMultiplier
		if user != nil {
			baseMultiplier = s.ResolveUserGroupRateMultiplier(ctx, user.ID, *input.APIKey.GroupID, baseMultiplier)
		}
	}
	pricingAt := input.PricingAt
	if pricingAt.IsZero() {
		pricingAt = timezone.Now()
	}
	multiplier, imageMultiplier := computePeakAwareMultipliers(input.APIKey, baseMultiplier, pricingAt)
	billingModel := s.recordUsageBillingModel(ctx, input.APIKey, input.Account, input.Result, input.ChannelUsageFields)
	cost := s.calculateRecordUsageCostAt(ctx, input.Result, input.APIKey, billingModel,
		multiplier, imageMultiplier, baseMultiplier, pricingAt, &recordUsageOpts{})
	if cost == nil {
		return 0
	}
	return cost.ActualCost
}

// Account pricing rules cover tokens. Storage retains its separate catalog price.
func addCacheStorageToAccountStatsCost(usageLog *UsageLog, storageCost float64) {
	if usageLog == nil || usageLog.AccountStatsCost == nil || storageCost <= 0 {
		return
	}
	cost := *usageLog.AccountStatsCost + storageCost
	usageLog.AccountStatsCost = &cost
}
