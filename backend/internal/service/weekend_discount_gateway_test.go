//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWeekendDiscountSharedGatewayPlatforms(t *testing.T) {
	for _, provider := range []struct{ platform, model string }{
		{PlatformAnthropic, "claude-sonnet-4"},
		{PlatformGemini, "gemini-2.5-flash"},
		{PlatformAntigravity, "gemini-2.5-flash"},
		{PlatformGrok, "grok-4"},
		{"deepseek", "deepseek-v4-flash"},
	} {
		t.Run(provider.platform, func(t *testing.T) {
			for _, schedule := range []struct{ config, normal, discounted string }{
				{`{"enabled":true}`, "2026-11-20T12:00:00+08:00", "2026-11-21T12:00:00+08:00"},
				{`{"enabled":true,"mode":"custom","starts_at":"2026-11-20T13:00:00+08:00"}`, "2026-11-20T12:00:00+08:00", "2026-11-20T13:00:00+08:00"},
			} {
				var normal *UsageLog
				for _, at := range []string{schedule.normal, schedule.discounted} {
					usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
					billRepo := &openAIRecordUsageBillingRepoStub{}
					svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
					if provider.platform == PlatformGemini || provider.platform == PlatformAntigravity {
						svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
							provider.model: {
								InputCostPerToken: 0.3e-6, OutputCostPerToken: 2.5e-6,
								CacheReadInputTokenCost: 0.03e-6, CacheCreationInputTokenCost: 0.3e-6,
							},
						}})
					}
					svc.settingService = NewSettingService(&panelRateLimitSettingRepo{values: map[string]string{SettingKeyWeekendDiscount: schedule.config}}, nil)
					group := &Group{ID: 1, Platform: provider.platform, RateMultiplier: .4, SubscriptionType: SubscriptionTypeSubscription}
					err := svc.RecordUsage(context.Background(), &RecordUsageInput{
						PricingAt: weekendTime(at),
						Result:    &ForwardResult{RequestID: provider.platform + at, Model: provider.model, UpstreamModel: provider.model, Usage: ClaudeUsage{InputTokens: 20_000, OutputTokens: 1000, CacheReadInputTokens: 10_000, CacheCreationInputTokens: 1000}, Duration: time.Second},
						APIKey:    &APIKey{ID: 2, GroupID: &group.ID, Group: group}, User: &User{ID: 3}, Account: &Account{ID: 4, Platform: provider.platform}, Subscription: &UserSubscription{ID: 5},
					})
					require.NoError(t, err)
					require.NotNil(t, billRepo.lastCmd)
					require.Greater(t, billRepo.lastCmd.SubscriptionCost, 0.0)
					if normal == nil {
						normal = usageRepo.lastLog
						continue
					}
					require.InDelta(t, normal.ActualCost*.8, billRepo.lastCmd.SubscriptionCost, 1e-10)
					require.InDelta(t, normal.ActualCost*.8, usageRepo.lastLog.ActualCost, 1e-10)
					require.Equal(t, normal.TotalCost, usageRepo.lastLog.TotalCost)
					require.Equal(t, normal.CacheReadCost, usageRepo.lastLog.CacheReadCost)
				}
			}
		})
	}
}
