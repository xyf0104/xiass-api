//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

func TestGatewaySearchAudioBilling_SelectedGroupAndDiscounts(t *testing.T) {
	searchPrice, realtimePrice, ttsPrice, sttPrice := 10.0, 0.10, 15.0, 0.50
	userRate, accountRate, requestPrice := 0.4, 0.25, 0.75
	const tokenCost = 1000*3e-6 + 100*15e-6 + 50*3.75e-6 + 10*0.3e-6
	for _, test := range []struct {
		name         string
		audio        *AudioUsage
		userOverride bool
		promotion    bool
		peak         bool
		perRequest   bool
		total        float64
		actual       float64
	}{
		{name: "search group rate", total: tokenCost + 0.03, actual: (tokenCost + 0.03) * 2},
		{name: "search user override", userOverride: true, total: tokenCost + 0.03, actual: (tokenCost + 0.03) * 0.4},
		{name: "search promotion", promotion: true, total: tokenCost + 0.03, actual: (tokenCost + 0.03) * 2 * 0.8},
		{name: "search override and promotion", userOverride: true, promotion: true, total: tokenCost + 0.03, actual: (tokenCost + 0.03) * 0.4 * 0.8},
		{name: "search peak token only", peak: true, total: tokenCost + 0.03, actual: tokenCost*6 + 0.03*2},
		{name: "search peak override promotion", peak: true, userOverride: true, promotion: true, total: tokenCost + 0.03, actual: (tokenCost*1.2 + 0.03*0.4) * 0.8},
		{name: "realtime", audio: &AudioUsage{Mode: "realtime", DurationOrUnits: 2}, total: 0.2, actual: 0.4},
		{name: "tts", audio: &AudioUsage{Mode: "tts", DurationOrUnits: 0.02}, total: 0.3, actual: 0.6},
		{name: "stt", audio: &AudioUsage{Mode: "stt", DurationOrUnits: 0.5}, total: 0.25, actual: 0.5},
		{name: "audio peak override promotion", audio: &AudioUsage{Mode: "realtime", DurationOrUnits: 2}, peak: true, userOverride: true, promotion: true, total: 0.2, actual: 0.064},
		{name: "audio channel units", audio: &AudioUsage{Mode: "realtime", DurationOrUnits: 2}, perRequest: true, total: 1.5, actual: 3},
		{name: "audio channel units override promotion", audio: &AudioUsage{Mode: "realtime", DurationOrUnits: 2}, perRequest: true, userOverride: true, promotion: true, total: 1.5, actual: 0.48},
	} {
		for _, gateway := range []string{"anthropic", "grok"} {
			t.Run(test.name+"/"+gateway, func(t *testing.T) {
				usageRepo := &openAIRecordUsageLogRepoStub{}
				billingRepo := &openAIRecordUsageBillingRepoStub{}
				svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo,
					&openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
				primaryGroup := &Group{ID: 11, Platform: PlatformOpenAI, RateMultiplier: 99, SearchPricePer1k: testPtrFloat64(999)}
				selectedGroup := &Group{
					ID: 22, Platform: PlatformAnthropic, RateMultiplier: 2,
					SearchPricePer1k: &searchPrice, AudioRealtimePricePerMin: &realtimePrice,
					AudioTTSPricePerMillionChars: &ttsPrice, AudioSTTPricePerHour: &sttPrice,
				}
				var subscription *UserSubscription
				if test.peak {
					selectedGroup.SubscriptionType = SubscriptionTypeSubscription
					selectedGroup.PeakRateEnabled = true
					selectedGroup.PeakStart, selectedGroup.PeakEnd = "00:00", "23:59"
					selectedGroup.PeakRateMultiplier = 3
					subscription = &UserSubscription{ID: 33}
				}
				if test.perRequest {
					selectedGroup.ModelPricing = []ChannelModelPricing{{
						Models: []string{"claude-sonnet-4"}, BillingMode: BillingModePerRequest, PerRequestPrice: &requestPrice,
					}}
					svc.resolver = NewModelPricingResolver(nil, svc.billingService)
				}
				if test.userOverride {
					svc.userGroupRateRepo = &userGroupRateResolverRepoStub{rate: &userRate}
					svc.userGroupRateResolver = nil
				}
				if test.promotion {
					svc.settingService = NewSettingService(&panelRateLimitSettingRepo{values: map[string]string{
						SettingKeyWeekendDiscount: `{"enabled":true,"mode":"custom"}`,
					}}, nil)
				}
				key := &APIKey{
					ID: 44, Quota: 100, RateLimit5h: 100,
					GroupID: &selectedGroup.ID, Group: selectedGroup,
					GroupIDs: []int64{primaryGroup.ID, selectedGroup.ID}, Groups: []*Group{primaryGroup, selectedGroup},
				}
				account := &Account{ID: 55, Type: AccountTypeAPIKey, Platform: PlatformAnthropic,
					RateMultiplier: &accountRate, Extra: map[string]any{"quota_limit": 100.0}}
				result := &ForwardResult{
					RequestID: "billing_" + test.name, Model: "claude-sonnet-4", AudioUsage: test.audio,
				}
				if test.audio == nil {
					result.SearchCount = 3
					result.Usage = ClaudeUsage{
						InputTokens: 1000, OutputTokens: 100, CacheReadInputTokens: 10,
						CacheCreation5mTokens: 20, CacheCreation1hTokens: 30,
					}
				}
				pricingAt := time.Date(2026, 11, 24, 12, 0, 0, 0, timezone.Location())
				var err error
				if gateway == "grok" {
					selectedGroup.Platform, account.Platform = PlatformGrok, PlatformGrok
					grokService := newOpenAIRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo,
						&openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, svc.userGroupRateRepo)
					grokService.billingService = svc.billingService
					grokService.resolver = svc.resolver
					grokService.settingService = svc.settingService
					err = grokService.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
						Result: &OpenAIForwardResult{
							RequestID: result.RequestID, Model: result.Model,
							SearchCount: result.SearchCount, AudioUsage: result.AudioUsage,
							Usage: OpenAIUsage{
								InputTokens: result.Usage.InputTokens + result.Usage.CacheReadInputTokens +
									result.Usage.CacheCreation5mTokens + result.Usage.CacheCreation1hTokens,
								OutputTokens: result.Usage.OutputTokens, CacheReadInputTokens: result.Usage.CacheReadInputTokens,
								CacheCreation5mTokens: result.Usage.CacheCreation5mTokens, CacheCreation1hTokens: result.Usage.CacheCreation1hTokens,
							},
						},
						APIKey: key, User: &User{ID: 66}, Account: account, Subscription: subscription,
						PricingAt: pricingAt, APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{},
					})
				} else {
					err = svc.RecordUsage(context.Background(), &RecordUsageInput{
						Result: result, APIKey: key, User: &User{ID: 66}, Account: account, Subscription: subscription,
						PricingAt: pricingAt, APIKeyService: &openAIRecordUsageAPIKeyQuotaStub{},
					})
				}
				require.NoError(t, err)
				require.Equal(t, 1, billingRepo.calls)
				require.NotNil(t, usageRepo.lastLog)
				require.Equal(t, selectedGroup.ID, *usageRepo.lastLog.GroupID)
				require.InDelta(t, test.total, usageRepo.lastLog.TotalCost, 1e-12)
				require.InDelta(t, test.actual, usageRepo.lastLog.ActualCost, 1e-12)
				cmd := billingRepo.lastCmd
				require.InDelta(t, QuantizeUsageBillingAmount(test.actual), cmd.APIKeyQuotaCost, 1e-12)
				require.Equal(t, cmd.APIKeyQuotaCost, cmd.APIKeyRateLimitCost)
				require.InDelta(t, QuantizeUsageBillingAmount(test.total*accountRate), cmd.AccountQuotaCost, 1e-12)
				if subscription != nil {
					require.Equal(t, cmd.APIKeyQuotaCost, cmd.SubscriptionCost)
					require.Equal(t, subscription.ID, *cmd.SubscriptionID)
					require.Zero(t, cmd.BalanceCost)
				} else {
					require.Equal(t, cmd.APIKeyQuotaCost, cmd.BalanceCost)
					require.Zero(t, cmd.SubscriptionCost)
				}
				if test.audio == nil {
					require.Equal(t, 50, usageRepo.lastLog.CacheCreationTokens)
					require.Equal(t, 50, cmd.CacheCreationTokens)
					require.Zero(t, result.Usage.CacheCreationInputTokens)
				} else {
					rate := selectedGroup.RateMultiplier
					if test.userOverride {
						rate = userRate
					}
					if test.promotion {
						rate *= WeekendDiscountMultiplier
					}
					require.InDelta(t, rate, usageRepo.lastLog.RateMultiplier, 1e-12)
				}
			})
		}
	}
}

func TestGatewaySearchAudioBilling_FinalTokenTierAndSearch(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{}
	billingRepo := &openAIRecordUsageBillingRepoStub{}
	svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, billingRepo,
		&openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	svc.settingService = NewSettingService(&panelRateLimitSettingRepo{values: map[string]string{
		SettingKeyWeekendDiscount: `{"enabled":true,"mode":"custom"}`,
	}}, nil)
	group := &Group{ID: 22, Platform: PlatformAnthropic, RateMultiplier: 9, LongContextPricingEnabled: true,
		SearchPricePer1k: testPtrFloat64(10), ModelPricing: []ChannelModelPricing{{
			Models: []string{"claude-sonnet-4"}, BillingMode: BillingModeToken, PriceMode: PriceModeFinal,
			InputPrice: testPtrFloat64(2e-6), OutputPrice: testPtrFloat64(10e-6),
			CacheWritePrice: testPtrFloat64(2.5e-6), CacheReadPrice: testPtrFloat64(0.2e-6),
			Intervals: []PricingInterval{{MinTokens: 272_000,
				InputMultiplier: testPtrFloat64(2), OutputMultiplier: testPtrFloat64(1.5),
				CacheWriteMultiplier: testPtrFloat64(2), CacheReadMultiplier: testPtrFloat64(2),
			}},
		}}}
	usage := ClaudeUsage{InputTokens: 272_001, OutputTokens: 100, CacheCreationInputTokens: 100, CacheReadInputTokens: 100}
	base, err := svc.billingService.CalculateCost("claude-sonnet-4", usage.billingUsageTokens(), 1)
	require.NoError(t, err)
	err = svc.RecordUsage(context.Background(), &RecordUsageInput{
		Result: &ForwardResult{RequestID: "final_tier_search", Model: "claude-sonnet-4", Usage: usage, SearchCount: 3},
		APIKey: &APIKey{ID: 44, GroupID: &group.ID, Group: group}, User: &User{ID: 66}, Account: &Account{ID: 55},
		PricingAt: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)
	expected := (272_001*4e-6 + 100*15e-6 + 100*5e-6 + 100*0.4e-6 + 0.03*9) * 0.8
	require.InDelta(t, expected, usageRepo.lastLog.ActualCost, 1e-12)
	require.InDelta(t, base.TotalCost+0.03, usageRepo.lastLog.TotalCost, 1e-12)
	require.InDelta(t, QuantizeUsageBillingAmount(expected), billingRepo.lastCmd.BalanceCost, 1e-12)
}

func TestGatewayCacheBilling_AccountStatsUseCreationDetails(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{}
	svc := newGatewayRecordUsageServiceWithBillingRepoForTest(usageRepo, &openAIRecordUsageBillingRepoStub{},
		&openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
	pricing := ChannelModelPricing{
		Models: []string{"claude-sonnet-4"}, BillingMode: BillingModeToken,
		InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(2e-6),
		CacheWritePrice: testPtrFloat64(3e-6), CacheWrite1hPrice: testPtrFloat64(7e-6), CacheReadPrice: testPtrFloat64(0.5e-6),
	}
	channel := &Channel{ID: 13, Status: StatusActive, ApplyPricingToAccountStats: true,
		AccountStatsPricingRules: []AccountStatsPricingRule{{AccountIDs: []int64{55}, Pricing: []ChannelModelPricing{pricing}}}}
	svc.channelService = newTestChannelServiceForStats(t, channel, 22, PlatformAnthropic)
	group := &Group{ID: 22, Platform: PlatformAnthropic, RateMultiplier: 1}
	err := svc.RecordUsage(context.Background(), &RecordUsageInput{
		Result: &ForwardResult{RequestID: "cache_details_stats", Model: "claude-sonnet-4", Usage: ClaudeUsage{
			InputTokens: 40, OutputTokens: 5, CacheReadInputTokens: 10, CacheCreation5mTokens: 20, CacheCreation1hTokens: 30,
		}},
		APIKey: &APIKey{ID: 44, GroupID: &group.ID, Group: group}, User: &User{ID: 66}, Account: &Account{ID: 55},
	})
	require.NoError(t, err)
	require.Equal(t, 50, usageRepo.lastLog.CacheCreationTokens)
	require.NotNil(t, usageRepo.lastLog.AccountStatsCost)
	require.InDelta(t, 40e-6+5*2e-6+20*3e-6+30*7e-6+10*0.5e-6, *usageRepo.lastLog.AccountStatsCost, 1e-12)
}
