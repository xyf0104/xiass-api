//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestSimpleModeGroupIsolationOpenAISelection(t *testing.T) {
	groupA, groupB, emptyGroup := int64(10), int64(20), int64(30)
	accounts := []Account{
		{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, GroupIDs: []int64{groupA}},
		{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2, GroupIDs: []int64{groupB}},
		{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 3},
	}
	repo := schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}
	for _, tt := range []struct {
		name    string
		isolate bool
		group   *int64
		wantID  int64
	}{
		{"default shared pool", false, &groupB, 1},
		{"bound key", true, &groupB, 2},
		{"unbound key", true, nil, 3},
		{"empty group", true, &emptyGroup, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := &OpenAIGatewayService{accountRepo: repo, cfg: &config.Config{
				RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: tt.isolate},
			}}
			account, err := svc.SelectAccountForModel(context.Background(), tt.group, "", "gpt-5.1")
			if tt.wantID == 0 {
				require.Error(t, err)
				require.Nil(t, account)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantID, account.ID)
		})
	}
}

func TestSimpleModeGroupIsolationSnapshot(t *testing.T) {
	cfg := &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}}
	cfg.Gateway.Scheduling.DbFallbackEnabled = true
	groupA, groupB := int64(10), int64(20)
	repo := newBatchAccountQueryRepo()
	svc := NewSchedulerSnapshotService(nil, nil, repo, nil, cfg)
	bucket := svc.bucketFor(&groupB, PlatformOpenAI, SchedulerModeSingle)
	require.Equal(t, groupB, bucket.GroupID)
	require.ElementsMatch(t, []int64{groupA, groupB}, svc.normalizeGroupIDs([]int64{groupA, groupB}))
	_, _, err := svc.ListSchedulableAccounts(context.Background(), &groupB, PlatformOpenAI, false)
	require.NoError(t, err)
	require.Equal(t, 1, repo.callCount(batchAccountQueryKey{groupID: groupB, platform: PlatformOpenAI}))

	// A previous shared-mode process may have published the full platform pool.
	svc.cache = &openAISnapshotCacheStub{snapshotAccounts: []*Account{
		{ID: 1, Status: StatusActive, Schedulable: true, GroupIDs: []int64{groupA}},
		{ID: 2, Status: StatusActive, Schedulable: true, AccountGroups: []AccountGroup{{GroupID: groupB}}},
		{ID: 3, Status: StatusActive, Schedulable: true},
	}}
	for _, tt := range []struct {
		group *int64
		id    int64
	}{{&groupB, 2}, {nil, 3}} {
		got, _, err := svc.ListSchedulableAccounts(context.Background(), tt.group, PlatformOpenAI, false)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, tt.id, got[0].ID)
	}
}

type simpleModeSnapshotQueryRepo struct {
	*batchAccountQueryRepo
	sharedPoolCalls int
}

func (r *simpleModeSnapshotQueryRepo) ListSchedulableByPlatform(ctx context.Context, platform string) ([]Account, error) {
	r.sharedPoolCalls++
	return r.batchAccountQueryRepo.ListSchedulableByPlatform(ctx, platform)
}

func (r *simpleModeSnapshotQueryRepo) ListSchedulableByPlatforms(ctx context.Context, platforms []string) ([]Account, error) {
	r.sharedPoolCalls++
	return r.batchAccountQueryRepo.ListSchedulableByPlatforms(ctx, platforms)
}

func TestSimpleModeGroupIsolationSnapshotDatabaseQueries(t *testing.T) {
	group := int64(20)
	for _, mode := range []struct {
		name     string
		platform string
		forced   bool
		mixed    bool
	}{
		{name: "single", platform: PlatformOpenAI},
		{name: "mixed", platform: PlatformGemini, mixed: true},
		{name: "forced", platform: PlatformGemini, forced: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tt := range []struct {
				name       string
				group      *int64
				isolate    bool
				queryGroup int64
				shared     int
			}{
				{name: "shared bound", group: &group, shared: 1},
				{name: "shared unbound", shared: 1},
				{name: "isolated bound", group: &group, isolate: true, queryGroup: group},
				{name: "isolated unbound", isolate: true},
			} {
				t.Run(tt.name, func(t *testing.T) {
					repo := &simpleModeSnapshotQueryRepo{batchAccountQueryRepo: newBatchAccountQueryRepo()}
					cfg := &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: tt.isolate}}
					cfg.Gateway.Scheduling.DbFallbackEnabled = true
					svc := NewSchedulerSnapshotService(nil, nil, repo, nil, cfg)
					_, mixed, err := svc.ListSchedulableAccountsFromDatabase(context.Background(), tt.group, mode.platform, mode.forced)
					require.NoError(t, err)
					require.Equal(t, mode.mixed, mixed)
					require.Equal(t, 1, repo.callCount(batchAccountQueryKey{groupID: tt.queryGroup, platform: mode.platform, mixed: mode.mixed}))
					require.Equal(t, tt.shared, repo.sharedPoolCalls)
				})
			}
		})
	}
}

func TestSimpleModeGroupIsolationGeminiForcedAndSticky(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxkey.ForcePlatform, PlatformGemini)
	group := int64(20)
	foreign := Account{ID: 1, Platform: PlatformGemini, Status: StatusActive, Schedulable: true, GroupIDs: []int64{10}}
	for _, session := range []string{"", "old-session"} {
		cache := &mockGatewayCacheForGemini{sessionBindings: map[string]int64{"gemini:old-session": foreign.ID}}
		svc := &GeminiMessagesCompatService{
			cfg:   &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}},
			cache: cache,
			accountRepo: &mockAccountRepoForGemini{
				accountsByID: map[int64]*Account{foreign.ID: &foreign},
				listByGroupFunc: func(context.Context, int64, []string) ([]Account, error) {
					return nil, nil
				},
				listByPlatformFunc: func(context.Context, []string) ([]Account, error) {
					t.Fatal("an empty group must not fall back to the platform pool")
					return nil, nil
				},
			},
		}
		account, err := svc.SelectAccountForModel(ctx, &group, session, "gemini-2.5-flash")
		require.Error(t, err)
		require.Nil(t, account)
	}
}

func TestSimpleModeGroupIsolationGeminiDatabaseQueries(t *testing.T) {
	group := int64(20)
	for _, mode := range []struct {
		name   string
		forced bool
	}{
		{name: "mixed"},
		{name: "forced", forced: true},
	} {
		for _, tt := range []struct {
			name       string
			group      *int64
			isolate    bool
			queryGroup int64
			shared     int
		}{
			{name: "shared unbound", shared: 1},
			{name: "isolated bound", group: &group, isolate: true, queryGroup: group},
			{name: "isolated unbound", isolate: true},
		} {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				repo := &simpleModeSnapshotQueryRepo{batchAccountQueryRepo: newBatchAccountQueryRepo()}
				svc := &GeminiMessagesCompatService{
					accountRepo: repo,
					cfg:         &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: tt.isolate}},
				}
				_, err := svc.listSchedulableAccountsOnce(context.Background(), tt.group, PlatformGemini, mode.forced)
				require.NoError(t, err)
				require.Equal(t, 1, repo.callCount(batchAccountQueryKey{groupID: tt.queryGroup, platform: PlatformGemini, mixed: true}))
				require.Equal(t, tt.shared, repo.sharedPoolCalls)
			})
		}
	}
}

func TestSimpleModeGroupIsolationPreviousResponse(t *testing.T) {
	ctx := context.Background()
	group := int64(20)
	foreign := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}
	store := NewOpenAIWSStateStore(&schedulerTestGatewayCache{})
	svc := &OpenAIGatewayService{
		cfg:                &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}},
		accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{foreign}},
		openaiWSStateStore: store,
	}
	const responseID = "resp_pre_isolation"
	require.NoError(t, store.BindResponseAccount(ctx, group, responseID, foreign.ID, time.Hour))
	selection, err := svc.SelectAccountByPreviousResponseID(ctx, &group, responseID, "gpt-5.1", nil, false)
	require.NoError(t, err)
	require.Nil(t, selection)
}

func TestSimpleModeGroupIsolationRechecksHydratedAccount(t *testing.T) {
	group := int64(20)
	candidate := &Account{ID: 1, GroupIDs: []int64{group}}
	cache := &snapshotHydrationCache{accounts: map[int64]*Account{1: {ID: 1, GroupIDs: []int64{10}}}}
	cfg := &config.Config{RunMode: config.RunModeSimple, SimpleMode: config.SimpleModeConfig{GroupIsolation: true}}
	svc := &GatewayService{cfg: cfg, schedulerSnapshot: NewSchedulerSnapshotService(cache, nil, nil, nil, cfg)}
	released := 0
	selection, err := svc.newSelectionResult(context.Background(), &group, candidate, true, func() { released++ }, nil)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)
	require.Nil(t, selection)
	require.Equal(t, 1, released)
}
