package service

import "context"

func (s *GatewayService) upstreamPriceFactorApplies(ctx context.Context, result *ForwardResult, apiKey *APIKey, billingModel string) bool {
	return result.upstreamPriceFactor() != 1 && s.resolveChannelPricing(ctx, billingModel, apiKey) == nil
}

func applyUpstreamPriceFactor(cost *CostBreakdown, result *ForwardResult) {
	if cost == nil || (cost.BillingMode != "" && cost.BillingMode != string(BillingModeToken)) {
		return
	}
	applyCostBreakdownMultiplier(cost, result.upstreamPriceFactor())
}
