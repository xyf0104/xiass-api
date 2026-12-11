package dto

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountFromServiceOpenCodeGoUsage(t *testing.T) {
	account := &service.Account{
		ID:       7,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url": "https://opencode.ai/zen/go/v1",
			"api_key":  "private-api-key",
		},
		Extra: map[string]any{
			service.OpenCodeGoUsageAutoRefreshExtraKey: true,
			service.OpenCodeGoUsageSnapshotExtraKey: &service.OpenCodeGoUsageSnapshot{
				Status: service.OpenCodeGoUsageStatusOK,
				Data: &service.OpenCodeGoUsageData{
					Rolling: service.OpenCodeGoUsageWindow{Status: "ok", Percent: 6},
				},
			},
			"custom_extra": "preserved",
		},
	}
	response := AccountFromServiceShallow(account)
	require.NotNil(t, response.OpenCodeGoUsage)
	require.True(t, response.OpenCodeGoUsage.Eligible)
	require.True(t, response.OpenCodeGoUsage.AutoRefreshEnabled)
	require.Equal(t, 6.0, response.OpenCodeGoUsage.Snapshot.Data.Rolling.Percent)
	require.NotContains(t, response.Extra, service.OpenCodeGoUsageAutoRefreshExtraKey)
	require.NotContains(t, response.Extra, service.OpenCodeGoUsageSnapshotExtraKey)
	require.Equal(t, "preserved", response.Extra["custom_extra"])
	require.NotContains(t, response.Credentials, "api_key")
	require.Equal(t, response.OpenCodeGoUsage, AccountListItemFromAccount(response).OpenCodeGoUsage)
	require.Contains(t, account.Extra, service.OpenCodeGoUsageSnapshotExtraKey)
	require.Equal(t, "private-api-key", account.Credentials["api_key"])

	account.Credentials["base_url"] = "https://api.openai.com/v1"
	require.Nil(t, AccountFromServiceShallow(account).OpenCodeGoUsage)
}
