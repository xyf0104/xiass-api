package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContentModerationLegacyUserAllowlistDoesNotBypassBlocks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(moderationAPIResponse{
			Results: []moderationAPIResult{{CategoryScores: map[string]float64{"sexual": 0.99}}},
		})
	}))
	defer server.Close()

	for _, tc := range []struct {
		name      string
		allowlist string
		action    string
	}{
		{name: "keyword", allowlist: "12", action: ContentModerationActionKeywordBlock},
		{name: "hash", allowlist: "12", action: ContentModerationActionHashBlock},
		{name: "api", allowlist: "12", action: ContentModerationActionBlock},
		{name: "invalid legacy setting", allowlist: "invalid", action: ContentModerationActionBlock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultContentModerationConfig()
			cfg.Enabled = true
			cfg.Mode = ContentModerationModePreBlock
			cfg.BaseURL = server.URL
			cfg.APIKeys = []string{"sk-test"}
			cfg.KeywordBlockingMode = ContentModerationKeywordModeAPIOnly
			cache := &contentModerationTestHashCache{}
			if tc.action == ContentModerationActionKeywordBlock {
				cfg.KeywordBlockingMode = ContentModerationKeywordModeKeywordOnly
				cfg.BlockedKeywords = []string{"contains:blocked"}
			}
			if tc.action == ContentModerationActionHashBlock {
				cfg.PreHashCheckEnabled = true
				cache.hasResult, cache.hasResultUsed = true, true
			}
			raw, err := json.Marshal(cfg)
			require.NoError(t, err)
			repo := &contentModerationTestRepo{}
			svc := NewContentModerationService(&contentModerationTestSettingRepo{values: map[string]string{
				SettingKeyRiskControlEnabled:      "true",
				SettingKeyContentModerationConfig: string(raw),
				"cyber_policy_user_allowlist":     tc.allowlist,
			}}, repo, cache, nil, nil, nil, nil, nil)
			t.Cleanup(svc.Stop)

			decision, err := svc.Check(context.Background(), ContentModerationCheckInput{
				UserID: 12, APIKeyID: 3, Protocol: ContentModerationProtocolOpenAIChat,
				Body: []byte(`{"messages":[{"role":"user","content":"blocked prompt"}]}`),
			})
			require.NoError(t, err)
			require.False(t, decision.Allowed)
			require.True(t, decision.Blocked)
			require.Equal(t, tc.action, decision.Action)
			logs := requireContentModerationLogCount(t, repo, 1)
			require.Equal(t, ContentModerationModePreBlock, logs[0].Mode)
			require.Equal(t, tc.action, logs[0].Action)
		})
	}
}

func TestCyberPolicyLegacyUserAllowlistDoesNotBypassEnforcement(t *testing.T) {
	repo := &banCountArgsTestRepo{}
	svc := NewContentModerationService(&contentModerationTestSettingRepo{values: map[string]string{
		SettingKeyRiskControlEnabled:  "true",
		"cyber_policy_user_allowlist": "12",
	}}, repo, nil, nil, nil, nil, nil, nil)
	t.Cleanup(svc.Stop)

	svc.RecordCyberPolicyEvent(context.Background(), CyberPolicyRecordInput{
		UserID: 12, Model: "gpt-5", UpstreamMessage: "blocked",
	})
	require.Equal(t, []bool{false}, repo.snapshotCountCalls())
	logs := repo.snapshotLogs()
	require.Len(t, logs, 1)
	require.Equal(t, "post_upstream", logs[0].Mode)
	require.Equal(t, ContentModerationActionCyberPolicy, logs[0].Action)
	require.GreaterOrEqual(t, logs[0].ViolationCount, 1)
}
