package service

import "context"

func openAISchedulingPlatformMatchesAccount(ctx context.Context, account *Account, platform string) bool {
	if openAICompositePoolActive(ctx) {
		return openAICompositePoolAllowsAccount(ctx, account)
	}
	return account != nil && account.Platform == NormalizeOpenAICompatiblePlatform(platform)
}

func openAISchedulingModelSupported(ctx context.Context, account *Account, requestedModel string, requireCompact bool) bool {
	if account == nil || requestedModel == "" {
		return true
	}
	claimModel := requestedModel
	if openAICompositePoolActive(ctx) {
		if publicModel, ok := RequestedPublicModelFromContext(ctx); ok && publicModel != "" {
			claimModel = publicModel
		}
		passthroughUnfiltered := account.IsOpenAIPassthroughEnabled() && !account.IsOpenAIPassthroughModelFilterEnabled() && !account.IsOpenAIOAuthLike()
		if !CompositeAccountMeetsClaimTier(ctx, account, claimModel) && !passthroughUnfiltered {
			return false
		}
	}
	if claimModel != requestedModel && supportsOpenAIRequestModel(account, claimModel, requireCompact) {
		return true
	}
	return supportsOpenAIRequestModel(account, requestedModel, requireCompact)
}
