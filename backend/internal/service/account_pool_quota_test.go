package service

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPoolQuotaRefreshReadsOnlyUsageAndSavesBoundWindows(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		ok, weekly bool
	}{
		{"both reversed", `{"primary_window":{"limit_window_seconds":604800,"used_percent":12,"reset_after_seconds":42000},"secondary_window":{"limit_window_seconds":18000,"used_percent":0,"reset_after_seconds":3600}}`, true, false},
		{"weekly", `{"primary_window":{"limit_window_seconds":604800,"used_percent":12,"reset_after_seconds":42000},"secondary_window":null}`, true, true},
		{"weekly and zero placeholder", `{"primary_window":{"limit_window_seconds":604800,"used_percent":12,"reset_after_seconds":42000},"secondary_window":{"limit_window_seconds":0,"used_percent":0,"reset_after_seconds":0}}`, true, true},
		{"invalid placeholder", `{"primary_window":{"limit_window_seconds":604800,"used_percent":12,"reset_after_seconds":42000},"secondary_window":{}}`, false, false},
		{"duplicate week", `{"primary_window":{"limit_window_seconds":604800,"used_percent":12,"reset_after_seconds":42000},"secondary_window":{"limit_window_seconds":604800,"used_percent":0}}`, false, false},
		{"no percentage", `{"primary_window":{"limit_window_seconds":604800,"reset_after_seconds":1200}}`, false, false},
		{"broken percentage", `{"primary_window":{"limit_window_seconds":604800,"used_percent":110,"reset_after_seconds":1200}}`, false, false},
		{"incomplete", `{"primary_window":{"limit_window_seconds":18000,"used_percent":0}}`, false, false},
		{"empty", `{}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			q, repo, account := newQuotaAuthService(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/backend-api/wham/usage" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"rate_limit":%s}`, tc.body)
			})
			require.Equal(t, tc.ok, q.refreshPoolWindows(context.Background(), account.ID))
			require.Equal(t, int32(1), calls.Load())
			require.Empty(t, repo.authCalls)
			extra := repo.extraUpdates[account.ID]
			if !tc.ok {
				require.Empty(t, extra)
				return
			}
			require.Equal(t, 12.0, extra["codex_7d_used_percent"])
			require.Equal(t, 10080, extra["codex_primary_window_minutes"])
			require.Equal(t, tc.weekly, poolSnapshotWeeklyOnly(extra))
			require.NotContains(t, extra, "codex_reset_credit_snapshot")
			if !tc.weekly {
				require.Equal(t, 0.0, extra["codex_5h_used_percent"])
			}
		})
	}
}

func TestPoolQuotaUpdatesIdleWindowHasNoInventedResetTime(t *testing.T) {
	now := time.Now().UTC()
	extra := poolQuotaUpdates(&OpenAIRateLimit{
		PrimaryWindow:   &OpenAIRateLimitWindow{LimitWindowSeconds: 18000, UsedPercent: 0},
		SecondaryWindow: &OpenAIRateLimitWindow{LimitWindowSeconds: 604800, UsedPercent: 7, ResetAfterSeconds: 3600},
	}, now)
	require.Equal(t, 300, extra["codex_primary_window_minutes"])
	require.Equal(t, 10080, extra["codex_secondary_window_minutes"])
	require.False(t, poolSnapshotWeeklyOnly(extra))
	window := poolViewWindow(extra, "5h", now)
	require.Nil(t, window.ResetAt)
	require.False(t, window.ResetPassed)
	require.Equal(t, 100.0, *window.Remaining)
}

type poolQuotaViewerRepo struct {
	UserRepository
	PoolViewRepository
	accounts []PoolViewAccount
	revoked  bool
}

func (r *poolQuotaViewerRepo) PoolViewAccounts(_ context.Context, user, scope int64) ([]PoolViewAccount, error) {
	if r.revoked || user != 12 || scope != 7 {
		return nil, ErrAccountPoolNotFound
	}
	return r.accounts, nil
}

func TestPoolQuotaRefreshScopeCooldownPartialFailureAndRevocation(t *testing.T) {
	repo := &poolQuotaViewerRepo{accounts: []PoolViewAccount{
		{Account: Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}},
		{Account: Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"codex_7d_used_percent": 70.0}}},
		{Account: Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}},
	}}
	s := NewUserService(repo, nil, nil, nil)
	p := NewPoolQuotaRefresher(nil)
	var calls atomic.Int32
	p.refresh = func(ctx context.Context, id int64) bool {
		calls.Add(1)
		return id == 1
	}
	run := func() ([]PoolViewMember, error) {
		return s.RefreshPoolViewMembers(context.Background(), 12, 7, OpsOpenAIAccountQuotaAutoPauseSettings{}, p)
	}
	_, err := s.RefreshPoolViewMembers(context.Background(), 13, 7, OpsOpenAIAccountQuotaAutoPauseSettings{}, p)
	require.ErrorIs(t, err, ErrAccountPoolNotFound)
	require.Zero(t, calls.Load())
	rows, err := run()
	require.NoError(t, err)
	require.Equal(t, "updated", rows[0].RefreshResult)
	require.Equal(t, "failed", rows[1].RefreshResult)
	require.Equal(t, 30.0, *rows[1].SevenDay.Remaining)
	require.False(t, rows[2].Refreshable)
	rows, err = run()
	require.NoError(t, err)
	require.Equal(t, "recent", rows[0].RefreshResult)
	require.Equal(t, int32(2), calls.Load())
	p.recent.Flush()
	repo.accounts = repo.accounts[:1]
	p.refresh = func(context.Context, int64) bool { repo.revoked = true; return true }
	rows, err = run()
	require.ErrorIs(t, err, ErrAccountPoolNotFound)
	require.Nil(t, rows)
}

func TestPoolQuotaUpdatesUsesAbsoluteResetTime(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(24 * time.Hour)
	extra := poolQuotaUpdates(&OpenAIRateLimit{PrimaryWindow: &OpenAIRateLimitWindow{
		LimitWindowSeconds: 604800, UsedPercent: 30, ResetAt: reset.Unix(), ResetAfterSeconds: 123,
	}}, now)
	require.Equal(t, reset.Format(time.RFC3339), extra["codex_7d_reset_at"])
}
