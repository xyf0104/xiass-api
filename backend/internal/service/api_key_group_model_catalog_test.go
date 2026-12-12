package service

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyGroupCarbonTierAdmission(t *testing.T) {
	const model = "gemini-4-carbon-medium"
	for _, tc := range []struct {
		name                                                   string
		mapping                                                map[string]any
		models                                                 []string
		disabled                                               []string
		stale, unschedulable, deny, policyError, wrongPlatform bool
		want                                                   bool
	}{
		{name: "exact", mapping: map[string]any{model: model}, models: []string{model}, want: true},
		{name: "wildcard", mapping: map[string]any{"gemini-4-carbon-*": model}, models: []string{model}, want: true},
		{name: "base upstream", mapping: map[string]any{model: model}, models: []string{"gemini-4-carbon"}, want: true},
		{name: "base mapping only", mapping: map[string]any{"gemini-4-carbon": "gemini-4-carbon"}, models: []string{model}},
		{name: "different mapping", mapping: map[string]any{"gemini-4-carbon-high": "gemini-4-carbon-high"}, models: []string{model}},
		{name: "different capability", mapping: map[string]any{model: model}, models: []string{"gemini-4-carbon-high"}},
		{name: "missing capability", mapping: map[string]any{model: model}},
		{name: "disabled tier", mapping: map[string]any{model: model}, models: []string{model}, disabled: []string{model + "-disabled"}},
		{name: "disabled family", mapping: map[string]any{model: model}, models: []string{model}, disabled: []string{"gemini-4-carbon-disabled"}},
		{name: "stale identity", mapping: map[string]any{model: model}, models: []string{model}, stale: true},
		{name: "unschedulable", mapping: map[string]any{model: model}, models: []string{model}, unschedulable: true},
		{name: "policy deny", mapping: map[string]any{model: model}, models: []string{model}, deny: true},
		{name: "policy error", mapping: map[string]any{model: model}, models: []string{model}, policyError: true},
		{name: "wrong platform", mapping: map[string]any{model: model}, models: []string{model}, wrongPlatform: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: !tc.unschedulable, Credentials: map[string]any{"model_mapping": tc.mapping, "access_token": "test-token"}}
			models := make(map[string]UpstreamModelMetadata)
			for _, id := range tc.models {
				models[id] = UpstreamModelMetadata{ID: id}
			}
			account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Source: "upstream", Models: models, DisabledModels: tc.disabled})
			if tc.stale {
				account.Credentials["access_token"] = "changed"
			}
			if tc.wrongPlatform {
				account.Platform = PlatformOpenAI
			}
			repo := &gatewayModelsCatalogRepoStub{accounts: []Account{account}}
			policy := &codexSearchCapabilityPolicy{allowed: map[int64]struct{}{1: {}}}
			if tc.deny {
				policy.allowed = nil
			}
			if tc.policyError {
				policy.err = errors.New("policy unavailable")
			}
			group := &Group{ID: 22, Platform: PlatformAntigravity}
			gateway := &GatewayService{accountRepo: repo, candidatePolicy: policy}
			openAI := &OpenAIGatewayService{accountRepo: repo, candidatePolicy: policy}
			for _, svc := range []APIKeyGroupCarbonTierAdmission{gateway, openAI} {
				allowed, err := svc.AllowsAPIKeyGroupCarbonTier(context.Background(), group, model)
				if tc.policyError {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, tc.want, allowed)
			}
		})
	}
}

func TestAPIKeyGroupCarbonTierAdmissionRespectsGroupAllowlist(t *testing.T) {
	const model = "gemini-4-carbon-medium"
	account := Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"model_mapping": map[string]any{model: model}}}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Models: map[string]UpstreamModelMetadata{model: {ID: model}}})
	svc := &GatewayService{accountRepo: &gatewayModelsCatalogRepoStub{accounts: []Account{account}}}
	group := &Group{ID: 22, Platform: PlatformAntigravity, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"gemini-4-carbon"}}}
	allowed, err := svc.AllowsAPIKeyGroupCarbonTier(context.Background(), group, model)
	require.NoError(t, err)
	require.False(t, allowed)
	group.ModelAllowlist.Models = []string{model}
	allowed, err = svc.AllowsAPIKeyGroupCarbonTier(context.Background(), group, model)
	require.NoError(t, err)
	require.True(t, allowed)
	for _, other := range []string{"gemini-4-carbon", "gemini-4-carbon-unknown", "gemini-3.7-flash-high"} {
		allowed, err = svc.AllowsAPIKeyGroupCarbonTier(context.Background(), group, other)
		require.NoError(t, err)
		require.False(t, allowed)
	}
}

func TestModelsForAPIKeyGroupUsesExistingAvailableModelSource(t *testing.T) {
	groupID := int64(41)
	repo := &gatewayModelsCatalogRepoStub{accounts: []Account{
		{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Credentials: map[string]any{
			"model_mapping": map[string]any{"gpt-shared": "upstream-shared", "gpt-a": "upstream-a"},
		}},
		{ID: 2, Platform: PlatformOpenAI, Status: StatusDisabled, Schedulable: true, Credentials: map[string]any{
			"model_mapping": map[string]any{"gpt-disabled": "upstream-disabled"},
		}},
	}}
	svc := &GatewayService{accountRepo: repo}

	models, err := svc.ModelsForAPIKeyGroup(context.Background(), &Group{ID: groupID, Platform: PlatformOpenAI})
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-a", "gpt-shared"}, models)
}

func TestModelsForAPIKeyGroupCarbonRequiresCapableAccount(t *testing.T) {
	pro := Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeOAuth,
		Status: StatusActive, Schedulable: true, Credentials: map[string]any{"plan_type": "Pro"}}
	ultra := Account{ID: 2, Platform: PlatformAntigravity, Type: AccountTypeOAuth,
		Status: StatusActive, Schedulable: true, Credentials: map[string]any{"plan_type": "Ultra"}}
	ultra.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Source: "upstream", Models: map[string]UpstreamModelMetadata{
		"gemini-4-carbon-high": {ID: "gemini-4-carbon-high"},
	}})
	for _, platform := range []string{"", PlatformAntigravity} {
		proModels := modelIDsFromAvailableAccounts([]Account{pro}, platform)
		mixedModels := modelIDsFromAvailableAccounts([]Account{pro, ultra}, platform)
		require.NotContains(t, proModels, "gemini-4-carbon")
		require.Contains(t, mixedModels, "gemini-4-carbon")
		for _, tier := range []string{"high", "medium", "low"} {
			model := "gemini-4-carbon-" + tier
			require.NotContains(t, proModels, model)
			require.NotContains(t, mixedModels, model)
		}
		require.Contains(t, proModels, "gemini-3.7-flash-high")
	}
}

func TestModelsForAPIKeyGroupOpenAIOAuthMatchesFirstFrameCatalog(t *testing.T) {
	group := &Group{ID: 46, Platform: PlatformOpenAI}
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeAPIKey} {
		t.Run(accountType, func(t *testing.T) {
			repo := &gatewayModelsCatalogRepoStub{accounts: []Account{{ID: 1, Platform: PlatformOpenAI, Type: accountType, Status: StatusActive, Schedulable: true}}}
			gateway := &GatewayService{accountRepo: repo}
			openAI := &OpenAIGatewayService{accountRepo: repo}
			models, err := gateway.ModelsForAPIKeyGroup(context.Background(), group)
			require.NoError(t, err)
			wsModels, err := openAI.ModelsForAPIKeyGroup(context.Background(), group)
			require.NoError(t, err)
			require.Equal(t, wsModels, models)
			if accountType == AccountTypeOAuth {
				require.Contains(t, models, "gpt-5.6-luna")
			} else {
				require.Empty(t, models, "an undeclared upstream key must not inherit OAuth models")
			}
		})
	}
}

func TestModelsForAPIKeyGroupPassthroughUsesSyncedModelIDs(t *testing.T) {
	modelIDs := []string{"codex-auto-review", "gpt-6-astra", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.2-astra", "gpt-6.2-sol"}
	for _, tc := range []struct {
		name     string
		mapping  map[string]any
		metadata map[string]UpstreamModelMetadata
		mixed    bool
	}{
		{name: "no mapping or capability metadata"},
		{name: "stale mapping", mapping: map[string]any{"old-alias": "retired-model"}},
		{name: "metadata contains extra model", metadata: map[string]UpstreamModelMetadata{"metadata-only-model": {ID: "metadata-only-model"}}},
		{name: "mixed mapped account", mapping: map[string]any{"old-alias": "retired-model"}, mixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			passthrough := Account{
				ID: 649, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://provider.example/v1", "model_mapping": tc.mapping},
				Extra:       map[string]any{"openai_passthrough": true},
			}
			passthrough.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
				Source: "upstream", Models: tc.metadata, ModelIDs: modelIDs,
			})
			accounts := []Account{passthrough}
			want := append([]string(nil), modelIDs...)
			if tc.mixed {
				accounts = append(accounts, Account{
					ID: 650, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
					Credentials: map[string]any{"model_mapping": map[string]any{"custom-chat": "upstream-custom-chat", "gpt-6-sol": "gpt-6-sol"}},
				})
				want = append(want, "custom-chat")
			}
			sort.Strings(want)
			group := &Group{ID: 47, Platform: PlatformOpenAI}
			for _, order := range []string{"original", "reversed"} {
				t.Run(order, func(t *testing.T) {
					repo := &gatewayModelsCatalogRepoStub{accounts: accounts}
					for _, svc := range []APIKeyGroupModelCatalog{&GatewayService{accountRepo: repo}, &OpenAIGatewayService{accountRepo: repo}} {
						models, err := svc.ModelsForAPIKeyGroup(context.Background(), group)
						require.NoError(t, err)
						require.Equal(t, want, models, "%T must use only synced IDs and ordinary account mappings", svc)
					}
				})
				for left, right := 0, len(accounts)-1; left < right; left, right = left+1, right-1 {
					accounts[left], accounts[right] = accounts[right], accounts[left]
				}
			}
		})
	}
}

func TestModelsForAPIKeyGroupUnsyncedPassthroughRetainsExistingCatalog(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		name := "passthrough only"
		accounts := []Account{{
			ID: 649, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"model_mapping": map[string]any{"old-alias": "retired-model"}},
			Extra:       map[string]any{"openai_passthrough": true},
		}}
		var want []string
		if mixed {
			name = "mixed mapped account"
			accounts = append(accounts, Account{
				ID: 650, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
				Credentials: map[string]any{"model_mapping": map[string]any{"custom-chat": "upstream-custom-chat"}},
			})
			want = append(openai.DefaultModelIDs(), "custom-chat")
			sort.Strings(want)
		}
		t.Run(name, func(t *testing.T) {
			repo := &gatewayModelsCatalogRepoStub{accounts: accounts}
			for _, svc := range []APIKeyGroupModelCatalog{&GatewayService{accountRepo: repo}, &OpenAIGatewayService{accountRepo: repo}} {
				models, err := svc.ModelsForAPIKeyGroup(context.Background(), &Group{ID: 47, Platform: PlatformOpenAI})
				require.NoError(t, err)
				require.Equal(t, want, models, "%T", svc)
			}
		})
	}
}

func TestModelsForAPIKeyGroupPassthroughRejectsStaleSnapshotIdentity(t *testing.T) {
	for _, credential := range []string{"api_key", "base_url"} {
		t.Run(credential, func(t *testing.T) {
			account := Account{
				ID: 649, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://provider.example/v1"},
				Extra:       map[string]any{"openai_passthrough": true},
			}
			account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{Source: "upstream", ModelIDs: []string{"gpt-6.2-sol"}})
			account.Credentials[credential] = "changed"
			repo := &gatewayModelsCatalogRepoStub{accounts: []Account{account}}
			for _, svc := range []APIKeyGroupModelCatalog{&GatewayService{accountRepo: repo}, &OpenAIGatewayService{accountRepo: repo}} {
				models, err := svc.ModelsForAPIKeyGroup(context.Background(), &Group{ID: 47, Platform: PlatformOpenAI})
				require.NoError(t, err)
				require.Empty(t, models, "%T must reject the previous upstream identity", svc)
			}
		})
	}
}

type gatewayModelsCatalogRepoStub struct {
	AccountRepository
	accounts []Account
}

func TestModelsForAPIKeyGroupNativeGeminiChecksCompositeDestination(t *testing.T) {
	for _, platform := range []string{PlatformOpenAI, PlatformAnthropic, PlatformGrok, PlatformGemini, PlatformAntigravity} {
		for _, explicit := range []bool{false, true} {
			t.Run(platform+map[bool]string{false: "/account", true: "/explicit"}[explicit], func(t *testing.T) {
				const model = "gemini-3.7-flash-high"
				accountPlatform := platform
				var resolver *CompositeRouteResolver
				if explicit {
					// Explicit routes must win even when a same-named account
					// mapping belongs to a different provider.
					accountPlatform = PlatformOpenAI
					resolver = NewCompositeRouteResolver(compositeRouteRepoStub{routes: []CompositeModelRoute{{ID: 1, GroupID: 1, PublicModel: model, MatchType: CompositeRouteMatchExact, TargetPlatform: platform, Endpoint: CompositeRouteEndpointGemini, Enabled: true}}})
				}
				repo := &gatewayModelsCatalogRepoStub{accounts: []Account{{ID: 1, Platform: accountPlatform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Credentials: map[string]any{"model_mapping": map[string]any{model: model}}}}}
				svc := &GatewayService{accountRepo: repo, compositeResolver: resolver}
				allowed, err := svc.SupportsAPIKeyGroupGeminiModel(context.Background(), &Group{ID: 1, Platform: PlatformComposite}, model)
				require.NoError(t, err)
				require.Equal(t, platform == PlatformGemini || platform == PlatformAntigravity, allowed)
			})
		}
	}
}

func (r *gatewayModelsCatalogRepoStub) ListSchedulableByGroupID(context.Context, int64) ([]Account, error) {
	return r.schedulableAccounts(), nil
}

func (r *gatewayModelsCatalogRepoStub) ListSchedulable(context.Context) ([]Account, error) {
	return r.schedulableAccounts(), nil
}

func (r *gatewayModelsCatalogRepoStub) ListModelAvailabilityCandidates(_ context.Context, _ *int64, platforms []string, _ bool) ([]Account, error) {
	var candidates []Account
	for _, account := range r.schedulableAccounts() {
		for _, platform := range platforms {
			if account.Platform == platform {
				candidates = append(candidates, account)
				break
			}
		}
	}
	return candidates, nil
}

func (r *gatewayModelsCatalogRepoStub) schedulableAccounts() []Account {
	accounts := make([]Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Status == StatusActive && account.Schedulable {
			accounts = append(accounts, account)
		}
	}
	return accounts
}
