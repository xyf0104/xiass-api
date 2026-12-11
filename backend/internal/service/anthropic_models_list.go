package service

import (
	"context"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

func (s *GatewayService) listModelCatalogAccounts(ctx context.Context, groupID *int64) ([]Account, error) {
	if groupID != nil {
		return s.accountRepo.ListSchedulableByGroupID(ctx, *groupID)
	}
	if s.cfg.SimpleModeGroupIsolationEnabled() {
		return s.accountRepo.ListSchedulableUngroupedByPlatforms(ctx, domain.ConcretePlatformIDs())
	}
	return s.accountRepo.ListSchedulable(ctx)
}

func (s *GatewayService) ExpandAnthropicLongContextModels(ctx context.Context, group *Group, models []string) []string {
	var groupID *int64
	if group != nil {
		groupID = &group.ID
	}
	accounts, err := s.listModelCatalogAccounts(ctx, groupID)
	if err != nil {
		return models
	}
	accounts, err = s.filterAccountCandidates(ctx, groupID, accounts)
	if err != nil {
		return models
	}
	result := cloneStringSlice(models)
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		seen[strings.ToLower(model)] = true
	}
	for _, model := range models {
		if strings.HasSuffix(strings.ToLower(model), claudeCodeLongContextModelSuffix) || strings.Contains(model, "*") {
			continue
		}
		var routedAccountIDs []int64
		if group != nil {
			routedAccountIDs = group.GetRoutingAccountIDs(model)
		}
		for _, account := range accounts {
			if !account.IsAnthropic() || !account.IsModelSupported(model) ||
				(len(routedAccountIDs) > 0 && !slices.Contains(routedAccountIDs, account.ID)) {
				continue
			}
			metadata, ok := account.GetUpstreamModelMetadata(account.GetMappedModel(model))
			variant := model + claudeCodeLongContextModelSuffix
			if ok && metadata.ContextWindow >= 900_000 && !seen[strings.ToLower(variant)] {
				result = append(result, variant)
				seen[strings.ToLower(variant)] = true
			}
		}
	}
	return result
}
