//go:build unit

package service

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReasoningEffortPricingPreservesConfiguration(t *testing.T) {
	for _, multipliers := range []map[string]float64{nil, {}, {"high": 1.5, "max": 2}} {
		pricing := ChannelModelPricing{ReasoningEffortMultipliers: multipliers}
		data, err := json.Marshal(pricing)
		require.NoError(t, err)
		var decoded ChannelModelPricing
		require.NoError(t, json.Unmarshal(data, &decoded))
		require.Equal(t, multipliers, decoded.ReasoningEffortMultipliers)
	}
	pricing := ChannelModelPricing{ReasoningEffortMultipliers: map[string]float64{"high": 1.5}}
	cloned := pricing.Clone()
	cloned.ReasoningEffortMultipliers["high"] = 3
	require.Equal(t, 1.5, pricing.ReasoningEffortMultipliers["high"])
}

func TestReasoningEffortPricingValidation(t *testing.T) {
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		require.NoError(t, validatePricingEntries([]ChannelModelPricing{{
			Models: []string{"model"}, ReasoningEffortMultipliers: map[string]float64{effort: 1.5},
		}}))
	}
	for _, multiplier := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		require.Error(t, validatePricingEntries([]ChannelModelPricing{{
			Models: []string{"model"}, ReasoningEffortMultipliers: map[string]float64{"high": multiplier},
		}}))
	}
	require.Error(t, validatePricingEntries([]ChannelModelPricing{{
		Models: []string{"model"}, ReasoningEffortMultipliers: map[string]float64{"invalid": 2},
	}}))
}

func TestReasoningEffortPricingKeepsLegacyMaxUnlessExplicitlyConfigured(t *testing.T) {
	pricing := &ModelPricing{MaxReasoningEffortMultiplier: testPtrFloat64(3)}
	require.Equal(t, 3.0, maxReasoningEffortBillingMultiplier("claude-fable-5.1", "max", pricing))
	pricing.ReasoningEffortMultipliers = map[string]float64{}
	require.Equal(t, 1.0, maxReasoningEffortBillingMultiplier("claude-fable-5.1", "max", pricing))
	pricing.ReasoningEffortMultipliers = map[string]float64{"high": 1.5, "max": 2}
	require.Equal(t, 1.5, maxReasoningEffortBillingMultiplier("model", " HIGH ", pricing))
	require.Equal(t, 2.0, maxReasoningEffortBillingMultiplier("model", "max", pricing))
	require.Equal(t, 1.0, maxReasoningEffortBillingMultiplier("model", "low", pricing))
}

func TestReasoningEffortPricingUnifiedModes(t *testing.T) {
	bs := newTestBillingService()
	resolver := NewModelPricingResolver(nil, bs)
	for _, mode := range []BillingMode{BillingModeToken, BillingModePerRequest, BillingModeImage, BillingModeVideo} {
		t.Run(string(mode), func(t *testing.T) {
			group := &Group{ID: 991, Platform: PlatformOpenAI, ModelPricing: []ChannelModelPricing{{
				Models: []string{"claude-sonnet-4"}, BillingMode: mode,
				InputPrice: testPtrFloat64(2e-6), OutputPrice: testPtrFloat64(4e-6),
				PerRequestPrice:            testPtrFloat64(0.05),
				ReasoningEffortMultipliers: map[string]float64{"high": 1.5},
			}}}
			input := CostInput{
				Ctx: context.Background(), Model: "claude-sonnet-4", Group: group,
				Tokens:         UsageTokens{InputTokens: 1000, OutputTokens: 100},
				RateMultiplier: 0.4, RequestCount: 2, Resolver: resolver,
			}
			base, err := bs.CalculateCostUnified(input)
			require.NoError(t, err)
			input.ReasoningEffort = "high"
			cost, err := bs.CalculateCostUnified(input)
			require.NoError(t, err)
			require.Positive(t, base.TotalCost)
			require.InDelta(t, base.TotalCost*1.5, cost.TotalCost, 1e-12)
			require.InDelta(t, base.ActualCost*1.5, cost.ActualCost, 1e-12)
		})
	}
}

func TestReasoningEffortPricingIntervalAndFinalPrice(t *testing.T) {
	bs := newTestBillingService()
	resolver := NewModelPricingResolver(nil, bs)
	card := ChannelModelPricing{
		Models: []string{"claude-sonnet-4"}, BillingMode: BillingModeToken,
		InputPrice: testPtrFloat64(2e-6), ReasoningEffortMultipliers: map[string]float64{"high": 1.5},
		Intervals: []PricingInterval{{MinTokens: 100, InputMultiplier: testPtrFloat64(2)}},
	}
	resolved := &ResolvedPricing{Mode: BillingModeToken, BasePricing: &ModelPricing{InputPricePerToken: 2e-6},
		channelPricing: &card, Intervals: card.Intervals, longContextPricingEnabled: true}
	cost, err := bs.CalculateCostUnified(CostInput{Model: "claude-sonnet-4", Tokens: UsageTokens{InputTokens: 1000},
		RateMultiplier: 0.4, ReasoningEffort: "high", Resolver: resolver, Resolved: resolved})
	require.NoError(t, err)
	require.InDelta(t, 1000*2e-6*2*1.5, cost.TotalCost, 1e-12)
	require.InDelta(t, cost.TotalCost*0.4, cost.ActualCost, 1e-12)

	card.PriceMode = PriceModeFinal
	group := &Group{ID: 992, Platform: PlatformOpenAI, LongContextPricingEnabled: true, ModelPricing: []ChannelModelPricing{card}}
	input := CostInput{Ctx: context.Background(), Model: "claude-sonnet-4", Group: group,
		Tokens: UsageTokens{InputTokens: 1000, OutputTokens: 100}, RateMultiplier: 0.4, Resolver: resolver}
	base, err := bs.CalculateCostUnified(input)
	require.NoError(t, err)
	input.ReasoningEffort = "high"
	cost, err = bs.CalculateCostUnified(input)
	require.NoError(t, err)
	require.InDelta(t, base.TotalCost, cost.TotalCost, 1e-12)
	require.InDelta(t, base.ActualCost+1000*2e-6*2*0.5, cost.ActualCost, 1e-12)
}

func TestReasoningEffortPricingAccountStats(t *testing.T) {
	channel := &Channel{AccountStatsPricingRules: []AccountStatsPricingRule{{
		AccountIDs: []int64{1}, Pricing: []ChannelModelPricing{{
			Models: []string{"claude-sonnet-4"}, Platform: PlatformAnthropic, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(2e-6), ReasoningEffortMultipliers: map[string]float64{"high": 1.5},
		}},
	}}}
	cost := tryCustomRulesForModels(channel, 1, 0, PlatformAnthropic, []string{"claude-sonnet-4"},
		UsageTokens{InputTokens: 1000}, 1, "high")
	require.NotNil(t, cost)
	require.InDelta(t, 1000*2e-6*1.5, *cost, 1e-12)
}
