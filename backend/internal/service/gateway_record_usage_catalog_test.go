//go:build unit

package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatewayRecordUsageGeminiCatalogLongContext(t *testing.T) {
	for _, withResolver := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			for _, inputTokens := range []int{250_000, 290_000, 300_000, 350_000} {
				t.Run(fmt.Sprintf("resolver=%t/enabled=%t/input=%d", withResolver, enabled, inputTokens), func(t *testing.T) {
					usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
					billingRepo := &openAIRecordUsageBillingRepoStub{}
					svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo, &openAIRecordUsageUserRepoStub{}, nil)
					svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
						"gemini-2.5-pro": {
							InputCostPerToken: 2e-6, OutputCostPerToken: 4e-6, CacheReadInputTokenCost: 0.2e-6,
							LongContextInputTokenThreshold: 300_000,
							LongContextInputCostMultiplier: 3, LongContextOutputCostMultiplier: 1.5,
						},
					}})
					if withResolver {
						svc.resolver = NewModelPricingResolver(nil, svc.billingService)
					}
					group := &Group{ID: 1, Platform: PlatformGemini, RateMultiplier: .4, LongContextPricingEnabled: enabled}
					err := svc.RecordUsage(context.Background(), &RecordUsageInput{
						Result: &ForwardResult{Model: "gemini-2.5-pro", RequestID: t.Name(), Duration: time.Second,
							Usage: ClaudeUsage{InputTokens: inputTokens, OutputTokens: 1000, CacheReadInputTokens: 10_000}},
						APIKey: &APIKey{ID: 2, GroupID: &group.ID, Group: group}, User: &User{ID: 3}, Account: &Account{ID: 4, Platform: PlatformGemini},
					})
					require.NoError(t, err)
					inputMultiplier, outputMultiplier := 1.0, 1.0
					if enabled && inputTokens+10_000 > 300_000 {
						inputMultiplier, outputMultiplier = 3, 1.5
					}
					want := (float64(inputTokens)*2e-6+10_000*0.2e-6)*inputMultiplier + 1000*4e-6*outputMultiplier
					require.InDelta(t, want, usageRepo.lastLog.TotalCost, 1e-12)
					require.InDelta(t, want*.4, usageRepo.lastLog.ActualCost, 1e-12)
					require.NotNil(t, billingRepo.lastCmd)
					require.InDelta(t, want*.4, billingRepo.lastCmd.BalanceCost, 1e-12)
				})
			}
		}
	}
}

func TestGatewayRecordUsageGeminiFlatCatalog(t *testing.T) {
	for _, model := range []string{"gemini-2.5-flash", "gemini-4-carbon"} {
		t.Run(model, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, &openAIRecordUsageBillingRepoStub{}, &openAIRecordUsageUserRepoStub{}, nil)
			svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
				"gemini-2.5-flash": {InputCostPerToken: 0.3e-6, OutputCostPerToken: 2.5e-6},
			}})
			group := &Group{ID: 1, Platform: PlatformGemini, RateMultiplier: .4, LongContextPricingEnabled: true}
			result := &ForwardResult{Model: model, RequestID: t.Name(), Usage: ClaudeUsage{InputTokens: 350_000, OutputTokens: 1000}, Duration: time.Second}
			err := svc.RecordUsage(context.Background(), &RecordUsageInput{
				Result: result, APIKey: &APIKey{ID: 2, GroupID: &group.ID, Group: group}, User: &User{ID: 3}, Account: &Account{ID: 4, Platform: PlatformGemini},
			})
			require.NoError(t, err)
			pricing, err := svc.billingService.GetModelPricing(model)
			require.NoError(t, err)
			want := 350_000*pricing.InputPricePerToken + 1000*pricing.OutputPricePerToken
			require.Positive(t, want)
			require.InDelta(t, want, usageRepo.lastLog.TotalCost, 1e-12)
			require.InDelta(t, want*.4, usageRepo.lastLog.ActualCost, 1e-12)
		})
	}
}

func TestGatewayLegacyGeminiEntryUsesCatalogWithoutDoubleSurcharge(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, withResolver := range []bool{false, true} {
			t.Run(fmt.Sprintf("enabled=%t/resolver=%t", enabled, withResolver), func(t *testing.T) {
				usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
				svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, &openAIRecordUsageBillingRepoStub{}, &openAIRecordUsageUserRepoStub{}, nil)
				svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
					"gemini-2.5-pro": {
						InputCostPerToken: 2e-6, OutputCostPerToken: 4e-6,
						LongContextInputTokenThreshold: 300_000,
						LongContextInputCostMultiplier: 3, LongContextOutputCostMultiplier: 1.5,
					},
				}})
				if withResolver {
					svc.resolver = NewModelPricingResolver(nil, svc.billingService)
				}
				group := &Group{ID: 1, Platform: PlatformGemini, RateMultiplier: .4, LongContextPricingEnabled: enabled}
				err := svc.RecordUsageWithLongContext(context.Background(), &RecordUsageLongContextInput{
					Result: &ForwardResult{Model: "gemini-2.5-pro", RequestID: t.Name(), Duration: time.Second,
						Usage: ClaudeUsage{InputTokens: 350_000, OutputTokens: 1000}},
					APIKey: &APIKey{ID: 2, GroupID: &group.ID, Group: group}, User: &User{ID: 3}, Account: &Account{ID: 4, Platform: PlatformGemini},
					LongContextThreshold: 200_000, LongContextMultiplier: 2,
				})
				require.NoError(t, err)
				want := 350_000*2e-6 + 1000*4e-6
				if enabled {
					want = 350_000*2e-6*3 + 1000*4e-6*1.5
				}
				require.InDelta(t, want, usageRepo.lastLog.TotalCost, 1e-12)
				require.InDelta(t, want*.4, usageRepo.lastLog.ActualCost, 1e-12)
			})
		}
	}
}

func TestGatewayRecordUsageGeminiChannelPricingWithReasoningNoDoubleSurcharge(t *testing.T) {
	const model = "gemini-2.5-pro"
	const groupID int64 = 1
	threshold := 300_000
	card := &ChannelModelPricing{
		Models: []string{model}, Platform: PlatformGemini, BillingMode: BillingModeToken,
		InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(2e-6),
		ReasoningEffortMultipliers: map[string]float64{"high": 1.5},
		Intervals: []PricingInterval{
			{MinTokens: 0, MaxTokens: &threshold, InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(2e-6)},
			{MinTokens: 300_000, InputPrice: testPtrFloat64(4e-6), OutputPrice: testPtrFloat64(8e-6)},
		},
	}
	channelService := newTestChannelServiceWithCache(t, &channelCache{
		pricingByGroupModel: map[channelModelKey]*ChannelModelPricing{
			{groupID: groupID, platform: PlatformGemini, model: model}: card,
		},
		channelByGroupID: map[int64]*Channel{groupID: {ID: 1, Status: StatusActive}},
		groupPlatform:    map[int64]string{groupID: PlatformGemini},
	})
	for _, legacyEntry := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("legacy=%t/enabled=%t", legacyEntry, enabled), func(t *testing.T) {
				usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
				svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, &openAIRecordUsageBillingRepoStub{}, &openAIRecordUsageUserRepoStub{}, nil)
				svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
					model: {
						InputCostPerToken: 2e-6, OutputCostPerToken: 4e-6,
						LongContextInputTokenThreshold: 200_000,
						LongContextInputCostMultiplier: 3, LongContextOutputCostMultiplier: 1.5,
					},
				}})
				svc.resolver = NewModelPricingResolver(channelService, svc.billingService)
				group := &Group{ID: groupID, Platform: PlatformGemini, RateMultiplier: .4, LongContextPricingEnabled: enabled}
				effort := "high"
				input := &RecordUsageInput{
					Result: &ForwardResult{Model: model, RequestID: t.Name(), ReasoningEffort: &effort,
						Usage: ClaudeUsage{InputTokens: 350_000, OutputTokens: 1000}, Duration: time.Second},
					APIKey: &APIKey{ID: 2, GroupID: &group.ID, Group: group}, User: &User{ID: 3}, Account: &Account{ID: 4, Platform: PlatformGemini},
				}
				var err error
				if legacyEntry {
					err = svc.RecordUsageWithLongContext(context.Background(), &RecordUsageLongContextInput{
						Result: input.Result, APIKey: input.APIKey, User: input.User, Account: input.Account,
						LongContextThreshold: 200_000, LongContextMultiplier: 2,
					})
				} else {
					err = svc.RecordUsage(context.Background(), input)
				}
				require.NoError(t, err)
				want := (350_000*1e-6 + 1000*2e-6) * 1.5
				if enabled {
					want *= 4
				}
				require.InDelta(t, want, usageRepo.lastLog.TotalCost, 1e-12)
				require.InDelta(t, want*.4, usageRepo.lastLog.ActualCost, 1e-12)
			})
		}
	}
}
