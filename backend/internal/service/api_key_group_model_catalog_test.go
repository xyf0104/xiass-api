package service

import (
	"context"
	"sort"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
)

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

func TestModelIDsFromAvailableAccountsMergesUnmappedOAuthCatalog(t *testing.T) {
	accounts := []Account{
		{
			ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"model_mapping": map[string]any{
				"gpt-6-sol":   "gpt-6-sol",
				"gpt-6.1-sol": "gpt-6.1-sol",
			}},
		},
		{
			ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
			Status: StatusActive, Schedulable: true,
		},
	}

	models := modelIDsFromAvailableAccounts(accounts, PlatformOpenAI)
	require.Contains(t, models, "gpt-6-sol")
	require.Contains(t, models, "gpt-6.1-sol")
	for _, modelID := range openai.DefaultModelIDs() {
		require.Contains(t, models, modelID)
	}
}

func TestModelIDsFromAvailableAccountsKeepsMappedAPIKeyCatalogNarrow(t *testing.T) {
	accounts := []Account{
		{
			ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"model_mapping": map[string]any{
				"custom-chat": "upstream-custom-chat",
			}},
		},
		{
			ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
		},
	}

	models := modelIDsFromAvailableAccounts(accounts, PlatformOpenAI)
	require.Equal(t, []string{"custom-chat"}, models)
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

func (r *gatewayModelsCatalogRepoStub) schedulableAccounts() []Account {
	accounts := make([]Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Status == StatusActive && account.Schedulable {
			accounts = append(accounts, account)
		}
	}
	return accounts
}
