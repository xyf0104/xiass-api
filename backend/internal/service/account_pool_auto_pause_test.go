//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountPoolAutoPauseAdmission(t *testing.T) {
	p := AccountPool{ID: 42, OpenAIAutoPausePercent: 95}
	ctx := context.Background()
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	r := &accountPoolRepoStub{pool: p, accounts: []*Account{a}}
	s := &adminServiceImpl{accountRepo: r}
	_, err := s.AssignOAuthAccountPool(ctx, p.ID, a.ID, nil)
	require.NoError(t, err)
	require.Len(t, r.updates, 1)
	update := r.updates[0]
	require.Nil(t, update.Schedulable)
	require.True(t, hasPoolQuotaPolicy(update.Extra))
	for _, window := range []string{"5h", "7d"} {
		require.Equal(t, 0.95, update.Extra["auto_pause_"+window+"_threshold"])
		require.Equal(t, false, update.Extra["auto_pause_"+window+"_disabled"])
	}
	other := AccountPool{ID: 15}
	require.Equal(t, map[string]any{AccountPoolExtraKey: "15"}, other.memberDefaults(true))
	require.Equal(t, map[string]any{AccountPoolExtraKey: "42"}, p.memberDefaults(false))
}

func TestAccountPoolAutoPauseResetAndIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	p := AccountPool{ID: 42, OpenAIAutoPausePercent: 95}
	for _, window := range []string{"5h", "7d"} {
		t.Run(window, func(t *testing.T) {
			e := p.memberDefaults(true)
			a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Extra: e}
			e["codex_usage_updated_at"] = now.Add(-3 * time.Hour).Format(time.RFC3339)
			reset := "codex_" + window + "_reset_at"
			used := "codex_" + window + "_used_percent"
			e[reset] = now.Add(time.Hour).Format(time.RFC3339)
			e[used] = 94.99
			require.Equal(t, "active", poolViewStatus(ctx, a))
			e[used] = 95.0
			paused, decision := shouldAutoPauseOpenAIAccountByQuota(ctx, a)
			require.True(t, paused)
			require.Equal(t, window, decision.window)
			require.Equal(t, "quota", poolViewStatus(ctx, a))
			require.False(t, isOpenAICompatibleAccountEligibleForRequest(ctx, a, PlatformOpenAI, "", false, ""))
			require.True(t, EvaluateAccountSchedulingThreshold(a, map[string]int{PlatformOpenAI: 95}, now).ShouldPause)
			e[AccountPoolExtraKey] = "other"
			require.Equal(t, "active", poolViewStatus(ctx, a))
			e[AccountPoolExtraKey] = "42"
			e[reset] = now.Format(time.RFC3339Nano)
			require.Equal(t, "active", poolViewStatus(ctx, a))
			e[reset] = "invalid"
			e["codex_"+window+"_reset_after_seconds"] = 14400
			require.Equal(t, "quota", poolViewStatus(ctx, a))
			e["codex_"+window+"_reset_after_seconds"] = 0
			require.Equal(t, "quota", poolViewStatus(ctx, a))
			e["codex_usage_updated_at"] = now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)
			require.Equal(t, "active", poolViewStatus(ctx, a))
		})
	}
	e := p.memberDefaults(true)
	e["codex_5h_used_percent"], e["codex_7d_used_percent"] = 96.0, 97.0
	e["codex_usage_updated_at"] = now.Add(-4 * time.Hour).Format(time.RFC3339)
	e["codex_5h_reset_at"] = now.Add(-time.Minute).Format(time.RFC3339)
	e["codex_7d_reset_at"] = now.Add(5 * 24 * time.Hour).Format(time.RFC3339)
	e[openAICreditsEnabledExtraKey] = true
	e[openaiQuotaCreditsKey] = &openAICreditsSnapshot{Credits: ordinaryCredit("100"), FetchedAt: now.Unix()}
	paused, decision := shouldAutoPauseOpenAIAccountByQuota(ctx, &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: e})
	require.True(t, paused)
	require.Equal(t, "7d", decision.window)
}

func TestAccountPoolAutoPauseBypassesThrottleAtThreshold(t *testing.T) {
	for _, tc := range []struct {
		window, used string
		want         bool
	}{
		{"300", "94", false}, {"300", "95", true}, {"10080", "96", true},
	} {
		repo := &snapshotUpdateAccountRepo{updateExtraCalls: make(chan map[string]any, 1)}
		s := &OpenAIGatewayService{accountRepo: repo, codexSnapshotThrottle: newAccountWriteThrottle(time.Minute)}
		p := AccountPool{ID: 42, OpenAIAutoPausePercent: 95}
		a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: p.memberDefaults(true)}
		h := http.Header{}
		h.Set("x-codex-primary-used-percent", tc.used)
		h.Set("x-codex-primary-window-minutes", tc.window)
		h.Set("x-codex-primary-reset-after-seconds", "600")
		require.True(t, s.codexSnapshotThrottle.Allow(a.ID, time.Now()))
		s.UpdateCodexUsageSnapshotFromHeaders(context.Background(), a, h)
		require.Equal(t, tc.want, len(repo.updateExtraCalls) > 0)
		require.NotContains(t, a.Extra, "codex_usage_updated_at")
	}
}

func TestPoolViewSlowHintDoesNotOverrideScheduling(t *testing.T) {
	ctx := context.Background()
	later := time.Now().Add(time.Hour)
	repo := &poolQuotaViewerRepo{accounts: []PoolViewAccount{{
		SlowFirstTokens: true,
		Account: Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 5,
			Extra: map[string]any{"auto_pause_5h_threshold": 0.95, "codex_5h_used_percent": 20.0}},
	}}}
	s := NewUserService(repo, nil, nil, nil)
	a := &repo.accounts[0].Account
	check := func(status string, suspected bool) {
		t.Helper()
		rows, err := s.PoolViewMembers(ctx, 12, 7, OpsOpenAIAccountQuotaAutoPauseSettings{})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, status, rows[0].Status)
		require.Equal(t, suspected, rows[0].SuspectedRateLimit)
		require.Equal(t, a.Schedulable, rows[0].Schedulable)
		require.Equal(t, 5, rows[0].Concurrency)
	}
	check("active", true)
	a.Extra["codex_5h_used_percent"] = 95.0
	check("quota", false)
	a.RateLimitResetAt = &later
	check("limited", false)
	a.RateLimitResetAt, a.OverloadUntil = nil, &later
	check("limited", false)
	a.OverloadUntil, a.Schedulable = nil, false
	check("paused", false)
	a.Status = StatusError
	check("error", false)
}

func TestPoolViewQuotaPauseWindow(t *testing.T) {
	settings := OpsOpenAIAccountQuotaAutoPauseSettings{DefaultThreshold5h: .95, DefaultThreshold7d: .95}
	now := time.Now().UTC()
	later := now.Add(time.Hour)
	for _, tc := range []struct {
		name, status, window string
		short, week          float64
		extra                map[string]any
	}{
		{"below threshold", "active", "", 94.99, 94.99, nil},
		{"short threshold", "quota", "5h", 95, 35, nil},
		{"weekly threshold", "quota", "7d", 0, 95, nil},
		{"weekly wins", "quota", "7d", 100, 95, nil},
		{"short with real limit", "limited", "5h", 100, 91, nil},
		{"weekly with real limit", "limited", "7d", 95, 100, nil},
		{"manual pause", "paused", "", 10, 20, nil},
		{"manual with week", "paused", "7d", 96, 98, nil},
		{"override not reached", "quota", "5h", 95, 98, map[string]any{"auto_pause_7d_threshold": 1.0}},
		{"disabled rule", "quota", "5h", 97, 99, map[string]any{"auto_pause_7d_disabled": true}},
		{"expired week", "quota", "5h", 96, 100, map[string]any{"codex_7d_reset_at": now.Add(-time.Minute).Format(time.RFC3339)}},
		{"weekly only", "quota", "7d", 0, 97, map[string]any{"codex_5h_used_percent": nil, "codex_7d_window_minutes": 10080}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]any{"codex_usage_updated_at": now.Format(time.RFC3339), "codex_5h_used_percent": tc.short, "codex_7d_used_percent": tc.week}
			for k, v := range tc.extra {
				extra[k] = v
			}
			a := Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: tc.status != "paused", Extra: extra}
			if tc.status == "limited" {
				a.RateLimitResetAt = &later
			}
			repo := &poolQuotaViewerRepo{accounts: []PoolViewAccount{{Account: a}}}
			rows, err := NewUserService(repo, nil, nil, nil).PoolViewMembers(context.Background(), 12, 7, settings)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, tc.status, rows[0].Status)
			require.Equal(t, tc.window, rows[0].QuotaPauseWindow)
		})
	}
}

type poolConcurrencyStub struct {
	ConcurrencyCache
	ids    []int64
	viewer int64
	groups []int64
	err    error
}

func (c *poolConcurrencyStub) GetAccountConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	c.ids = ids
	return map[int64]int{11: 5, 12: 0, 13: 3, 14: 0}, c.err
}

func (c *poolConcurrencyStub) GetPoolViewerConcurrency(_ context.Context, viewer int64, groups []int64) (map[int64]int, error) {
	c.viewer, c.groups = viewer, groups
	return map[int64]int{11: 2, 13: 2}, c.err
}

func TestPoolViewScopedConcurrencyAndMissingReadings(t *testing.T) {
	ctx := context.Background()
	for _, admin := range []bool{false, true} {
		cache := &poolConcurrencyStub{}
		s := NewConcurrencyService(cache)
		rows := []PoolViewMember{
			{ID: 11, Status: "active", SuspectedRateLimit: true, concurrencyGroups: []int64{47, 48}},
			{ID: 12, Status: "active"}, {ID: 13, Status: "quota", concurrencyGroups: []int64{49}}, {ID: 14, Status: "limited"},
		}
		for i := range rows {
			rows[i].viewerID, rows[i].viewerIsAdmin = 42, admin
		}
		s.PopulatePoolConcurrency(ctx, rows)
		require.NotNil(t, rows[0].CurrentConcurrency)
		require.NotNil(t, rows[1].CurrentConcurrency)
		require.Zero(t, *rows[1].CurrentConcurrency)
		require.NotNil(t, rows[2].CurrentConcurrency)
		require.NotNil(t, rows[3].CurrentConcurrency)
		require.Zero(t, *rows[3].CurrentConcurrency)
		if admin {
			require.Equal(t, 5, *rows[0].CurrentConcurrency)
			require.Equal(t, 3, *rows[2].CurrentConcurrency)
			require.Equal(t, []int64{11, 12, 13, 14}, cache.ids)
			require.Zero(t, cache.viewer)
		} else {
			require.Equal(t, 2, *rows[0].CurrentConcurrency)
			require.Equal(t, 2, *rows[2].CurrentConcurrency)
			require.Equal(t, int64(42), cache.viewer)
			require.Equal(t, []int64{47, 48, 49}, cache.groups)
			require.Nil(t, cache.ids)
		}
		cache.err = context.DeadlineExceeded
		s.PopulatePoolConcurrency(ctx, rows)
		require.Nil(t, rows[0].CurrentConcurrency)
		if !admin {
			require.Nil(t, cache.ids)
		}
	}
}
