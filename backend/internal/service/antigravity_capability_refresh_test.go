//go:build unit

package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAntigravityOAuthCapabilityRefreshIdentities(t *testing.T) {
	proxyID := int64(12)
	old := map[string]any{
		"access_token": "old", "refresh_token": "old-refresh", "expires_at": "100",
		"_token_version": 1, "email": "account@example.test", "project_id": "project",
		"model_mapping": map[string]any{"gemini-4-carbon": "gemini-4-carbon"},
	}
	rotated := map[string]any{
		"access_token": "new", "refresh_token": "new-refresh", "expires_at": "200",
		"_token_version": 2, "email": "account@example.test", "project_id": "project",
		"model_mapping": map[string]any{"gemini-4-carbon": "gemini-4-carbon"},
	}
	oldID, newID := AntigravityOAuthCapabilityRefreshIdentities(old, rotated, &proxyID)
	require.NotEmpty(t, oldID)
	require.NotEmpty(t, newID)
	require.NotEqual(t, oldID, newID)
	proxyUpdated := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	account := &Account{Platform: PlatformAntigravity, Type: AccountTypeOAuth, Credentials: old, ProxyID: &proxyID, Proxy: &Proxy{ID: proxyID, UpdatedAt: proxyUpdated}}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		SyncedAt: "2026-12-10T10:01:00Z",
		Models:   map[string]UpstreamModelMetadata{"gemini-4-carbon-high": {ID: "gemini-4-carbon-high"}},
	})
	require.Equal(t, oldID, account.GetUpstreamModelMetadataSnapshot().Identity)
	account.Credentials = rotated
	require.Nil(t, account.GetUpstreamModelMetadataSnapshot())
	account.Extra[UpstreamModelMetadataExtraKey] = UpstreamModelMetadataSnapshot{
		Identity: newID, SyncedAt: "2026-12-10T10:01:00Z", Models: map[string]UpstreamModelMetadata{"gemini-4-carbon-high": {ID: "gemini-4-carbon-high"}},
	}
	require.NotNil(t, account.GetUpstreamModelMetadataSnapshot())

	for _, tc := range []struct {
		name  string
		key   string
		value any
	}{
		{"account", "email", "other@example.test"},
		{"project", "project_id", "other-project"},
		{"mapping", "model_mapping", map[string]any{"other": "other"}},
		{"plan", "plan_type", "different"},
		{"token missing", "access_token", ""},
		{"no token rotation", "access_token", "old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := shallowCopyMap(rotated)
			changed[tc.key] = tc.value
			before, after := AntigravityOAuthCapabilityRefreshIdentities(old, changed, &proxyID)
			require.Empty(t, before)
			require.Empty(t, after)
		})
	}
	missingRefresh := shallowCopyMap(old)
	delete(missingRefresh, "refresh_token")
	before, after := AntigravityOAuthCapabilityRefreshIdentities(missingRefresh, rotated, &proxyID)
	require.Empty(t, before)
	require.Empty(t, after)
	otherProxy := int64(13)
	otherOld, _ := AntigravityOAuthCapabilityRefreshIdentities(old, rotated, &otherProxy)
	require.NotEqual(t, oldID, otherOld)
}

func TestAntigravityCapabilitySyncRejectsUnboundAttempt(t *testing.T) {
	t.Run("request proxy", func(t *testing.T) {
		repo := &upstreamModelCapabilityRepo{}
		svc, account, _ := antigravityCapabilitySyncFixture(t, `{"models":{"gemini-4-carbon-high":{}}}`, repo)
		account.RequestProxy = &Proxy{ID: 99}
		_, err := svc.SyncUpstreamModelCatalog(context.Background(), account)
		require.ErrorContains(t, err, "requires the account proxy")
		require.Empty(t, repo.updates)
	})
	t.Run("cached token differs", func(t *testing.T) {
		repo := &upstreamModelCapabilityRepo{}
		svc, account, _ := antigravityCapabilitySyncFixture(t, `{"models":{"gemini-4-carbon-high":{}}}`, repo)
		repo.AccountRepository = capabilitySyncAccountReader{account: account}
		svc.antigravityGatewayService.tokenProvider.tokenCache = &antigravityCompatTokenCache{token: "another-token"}
		_, err := svc.SyncUpstreamModelCatalog(context.Background(), account)
		require.ErrorContains(t, err, "credentials changed")
		require.Empty(t, repo.updates)
	})
}

type antigravityCapabilityRefreshRepo struct {
	*refreshAPIAccountRepo
}

func (r *antigravityCapabilityRefreshRepo) UpdateUpstreamModelMetadataIfIdentityMatches(
	_ context.Context,
	accountID int64,
	platform string,
	accountType string,
	expectedCredentials map[string]any,
	expectedProxyID *int64,
	_ *time.Time,
	expectedSnapshot json.RawMessage,
	snapshot any,
) (bool, error) {
	account := r.account
	if account == nil || account.ID != accountID || account.Platform != platform || account.Type != accountType ||
		!reflect.DeepEqual(account.Credentials, expectedCredentials) || !reflect.DeepEqual(account.ProxyID, expectedProxyID) {
		return false, nil
	}
	currentSnapshot, exists := account.Extra[UpstreamModelMetadataExtraKey]
	if expectedSnapshot == nil && exists {
		return false, nil
	}
	if expectedSnapshot != nil {
		currentJSON, err := json.Marshal(currentSnapshot)
		if err != nil || !reflect.DeepEqual(json.RawMessage(currentJSON), expectedSnapshot) {
			return false, err
		}
	}
	if account.Extra == nil {
		account.Extra = make(map[string]any)
	}
	account.Extra[UpstreamModelMetadataExtraKey] = snapshot
	return true, nil
}

func TestAntigravityCapabilitySyncRefreshesExpiredTokenBeforeFirstCatalogFetch(t *testing.T) {
	capabilityRepo := &upstreamModelCapabilityRepo{}
	svc, account, _ := antigravityCapabilitySyncFixture(
		t,
		`{"models":{"gemini-4-carbon-high":{"supportsThinking":true,"thinkingBudget":8192,"maxTokens":1048576}}}`,
		capabilityRepo,
	)
	account.Credentials["access_token"] = "expired-access-token"
	account.Credentials["refresh_token"] = "refresh-token"
	account.Credentials["expires_at"] = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	refreshRepo := &antigravityCapabilityRefreshRepo{
		refreshAPIAccountRepo: &refreshAPIAccountRepo{account: account},
	}
	executor := &refreshAPIExecutorStub{
		needsRefresh: true,
		credentials: map[string]any{
			"access_token":  "rotated-access-token",
			"refresh_token": "rotated-refresh-token",
			"expires_at":    time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
			"project_id":    "capability-test-project",
			"plan_type":     "Ultra",
		},
	}
	provider := svc.antigravityGatewayService.GetTokenProvider()
	provider.SetRefreshAPI(NewOAuthRefreshAPI(refreshRepo, nil), executor)
	svc.accountRepo = refreshRepo

	catalog, err := svc.SyncUpstreamModelCatalog(context.Background(), account)

	require.NoError(t, err)
	require.Equal(t, 1, executor.refreshCalls)
	require.Equal(t, "rotated-access-token", refreshRepo.account.GetCredential("access_token"))
	require.Contains(t, catalog.Models, "gemini-4-carbon")
	require.NotNil(t, account.GetUpstreamModelMetadataSnapshot())
	require.NotNil(t, refreshRepo.account.GetUpstreamModelMetadataSnapshot())
}

type capabilitySyncAccountReader struct {
	AccountRepository
	account *Account
}

func (r capabilitySyncAccountReader) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func TestAntigravityCapabilitySnapshotProxyRevisionAndLegacy(t *testing.T) {
	proxyID := int64(12)
	updated := time.Date(2026, 12, 10, 10, 0, 0, 123000000, time.UTC)
	account := &Account{
		Platform: PlatformAntigravity, Type: AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "token"},
		ProxyID:     &proxyID, Proxy: &Proxy{ID: proxyID, UpdatedAt: updated},
	}
	snapshot := UpstreamModelMetadataSnapshot{
		SyncedAt: "2026-12-10T10:01:00Z",
		Models:   map[string]UpstreamModelMetadata{"gemini-4-carbon-high": {ID: "gemini-4-carbon-high"}},
	}
	account.SetUpstreamModelMetadataSnapshot(snapshot)
	require.NotNil(t, account.GetUpstreamModelMetadataSnapshot(), "valid legacy snapshot remains usable")
	account.Proxy.UpdatedAt = updated.Add(2 * time.Minute)
	require.Nil(t, account.GetUpstreamModelMetadataSnapshot(), "proxy edits invalidate legacy snapshots")
	account.Proxy.UpdatedAt = updated
	snapshot.ProxyUpdatedAt = updated.Format(time.RFC3339Nano)
	account.SetUpstreamModelMetadataSnapshot(snapshot)
	require.NotNil(t, account.GetUpstreamModelMetadataSnapshot())
	account.Proxy.UpdatedAt = updated.Add(time.Nanosecond)
	require.Nil(t, account.GetUpstreamModelMetadataSnapshot())
	account.Proxy = nil
	require.Nil(t, account.GetUpstreamModelMetadataSnapshot())
}
