package service

import "context"

func openAICompositePoolActive(ctx context.Context) bool {
	if _, resolved := ResolvedTargetPlatformFromContext(ctx); resolved {
		return false
	}
	return len(CompositeCandidatePlatformsFromContext(ctx)) > 0
}

func openAICompositePoolAllowsAccount(ctx context.Context, account *Account) bool {
	if account == nil || !account.IsOpenAICompatible() || compositePoolPlatformDenied(ctx, account.Platform) {
		return false
	}
	for _, platform := range CompositeCandidatePlatformsFromContext(ctx) {
		if platform == account.Platform {
			return true
		}
	}
	return false
}

// listSchedulableAccountsForCompositePool uses the existing per-platform
// scheduling path so XIASS account filtering and snapshot recovery still apply.
func (s *OpenAIGatewayService) listSchedulableAccountsForCompositePool(ctx context.Context, groupID *int64, platforms []string) ([]Account, error) {
	accounts := make([]Account, 0, len(platforms)*4)
	seen := make(map[int64]struct{}, len(platforms)*4)
	for _, platform := range platforms {
		if compositePoolPlatformDenied(ctx, platform) {
			continue
		}
		bucket, err := s.listSchedulableAccountsSinglePlatform(ctx, groupID, platform)
		if err != nil {
			return nil, err
		}
		for i := range bucket {
			account := &bucket[i]
			if account.Platform != platform || !openAICompositePoolAllowsAccount(ctx, account) {
				continue
			}
			if _, exists := seen[account.ID]; exists {
				continue
			}
			seen[account.ID] = struct{}{}
			accounts = append(accounts, *account)
		}
	}
	return accounts, nil
}
