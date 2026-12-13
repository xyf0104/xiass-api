package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestGroupCallOrderAcrossSchedulers(t *testing.T) {
	cheap := openAIModelRoutingTestAccount(621, 33, 3, "")
	other := openAIModelRoutingTestAccount(622, 33, 3, "")
	cheap.GroupIDs, other.GroupIDs = []int64{33, 47}, []int64{33, 47}
	for _, mode := range []string{"advanced", "legacy_batch", "legacy_no_batch"} {
		for _, tc := range []struct {
			name  string
			group int64
			order []int64
			busy  bool
			want  int64
		}{
			{"cheap_first", 33, []int64{621, 622}, false, 621},
			{"reverse_other_group", 47, []int64{622, 621}, false, 622},
			{"first_full", 33, []int64{621, 622}, true, 622},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{ID: tc.group, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true, AccountCallOrder: tc.order})
				got := selectOpenAIModelRoutingTestAccount(t, mode, ctx, tc.group, []Account{other, cheap}, schedulerTestConcurrencyCache{acquireResults: map[int64]bool{621: !tc.busy, 622: true}}, "")
				require.Equal(t, tc.want, got.Account.ID)
				require.True(t, got.Acquired)
				got.ReleaseFunc()
			})
		}
	}
}

func TestGroupCallOrderPoolExhaustionAcrossSchedulers(t *testing.T) {
	const groupID int64 = 33
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		AccountCallOrder: []int64{-7, 622, 621},
	})
	accounts := []Account{
		openAIModelRoutingTestAccount(621, groupID, 0, ""),
		openAIModelRoutingTestAccount(622, groupID, 5, ""),
	}
	for i := 1; i <= 15; i++ {
		accounts = append(accounts, openAIModelRoutingTestAccount(700+int64(i), groupID, 10+i, "7"))
	}
	for _, mode := range []string{"advanced", "legacy_batch", "legacy_no_batch"} {
		for _, tc := range []struct {
			name                                  string
			lastFree, firstFallbackBusy, explicit bool
			want                                  int64
		}{
			{"last_pool_member", true, false, false, 715},
			{"pool_exhausted", false, false, false, 622},
			{"first_fallback_busy", false, true, false, 621},
			{"explicit_model_priority", true, false, true, 621},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				var attempts []int64
				cache := schedulerTestConcurrencyCache{acquiredIDs: &attempts, acquireResults: map[int64]bool{621: true, 622: !tc.firstFallbackBusy}}
				for id := int64(701); id <= 715; id++ {
					cache.acquireResults[id] = id == 715 && tc.lastFree
				}
				var settings *SettingService
				if tc.explicit {
					settings = openAIModelPriorityTestService(t, 621)
				}
				got := selectOpenAIModelRoutingTestAccount(t, mode, ctx, groupID, accounts, cache, "", settings)
				require.True(t, got.Acquired)
				defer got.ReleaseFunc()
				require.Equal(t, tc.want, got.Account.ID, "attempts=%v", attempts)
				if !tc.explicit && !tc.lastFree {
					// The advanced scheduler can refresh load and probe a busy slot again.
					firstFallback := slices.IndexFunc(attempts, func(id int64) bool { return id == 621 || id == 622 })
					require.GreaterOrEqual(t, firstFallback, 15)
					require.Equal(t, int64(622), attempts[firstFallback])
					for _, a := range accounts[2:] {
						require.Contains(t, attempts[:firstFallback], a.ID)
					}
				}
			})
		}
	}
}

func TestGroupCallOrderSkipsUnavailablePoolMembers(t *testing.T) {
	const groupID int64 = 33
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID: groupID, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
		AccountCallOrder: []int64{-7, 622, 621},
	})
	for _, mode := range []string{"advanced", "legacy_batch", "legacy_no_batch"} {
		t.Run(mode, func(t *testing.T) {
			reset := time.Now().Add(time.Hour)
			accounts := []Account{
				openAIModelRoutingTestAccount(621, groupID, 0, ""),
				openAIModelRoutingTestAccount(622, groupID, 5, ""),
				openAIModelRoutingTestAccount(701, groupID, 8, "7"),
				openAIModelRoutingTestAccount(702, groupID, 8, "7"),
			}
			accounts[2].Schedulable = false
			accounts[3].RateLimitResetAt = &reset
			for _, want := range []int64{622, 702} {
				var attempts []int64
				got := selectOpenAIModelRoutingTestAccount(t, mode, ctx, groupID, accounts, schedulerTestConcurrencyCache{acquiredIDs: &attempts}, "")
				require.True(t, got.Acquired)
				got.ReleaseFunc()
				require.Equal(t, want, got.Account.ID)
				require.Equal(t, []int64{want}, attempts)
				accounts[3].RateLimitResetAt = nil
			}
		})
	}
}

func TestGroupCallOrderPoolMembershipAndIsolation(t *testing.T) {
	g := &Group{ID: 33, AccountCallOrder: []int64{-7, 7, -9}}
	ctx := context.WithValue(context.Background(), ctxkey.Group, g)
	accounts := []Account{
		openAIModelRoutingTestAccount(7, 33, 1, ""),
		openAIModelRoutingTestAccount(8, 33, 10, "7"),
		openAIModelRoutingTestAccount(9, 33, 3, "9"),
		openAIModelRoutingTestAccount(10, 33, 4, "7"),
	}
	ordered := groupOrderedCandidates(ctx, &g.ID, accounts, nil)
	require.Equal(t, ordered[1].Priority, ordered[3].Priority)
	require.Less(t, ordered[1].Priority, ordered[0].Priority)
	require.Less(t, ordered[0].Priority, ordered[2].Priority)
	require.Equal(t, 10, accounts[1].Priority)
	other := int64(34)
	require.Equal(t, accounts, groupOrderedCandidates(ctx, &other, accounts, nil))
	ranks := groupCallRanks(g.AccountCallOrder)
	accounts[0].Extra[AccountPoolExtraKey] = "7"
	delete(accounts[1].Extra, AccountPoolExtraKey)
	require.Zero(t, ranks.rank(&accounts[0]))
	require.Equal(t, ranks.size(), ranks.rank(&accounts[1]))
}

func TestGroupCallOrderGenericFallbackAndIsolation(t *testing.T) {
	g := &Group{ID: 33, AccountCallOrder: []int64{621, 622}}
	ctx := context.WithValue(context.Background(), ctxkey.Group, g)
	accounts := []Account{{ID: 9, Priority: 0}, {ID: 622, Priority: 3}, {ID: 621, Priority: 8}, {ID: 10, Priority: -1}}
	for _, filter := range []func(context.Context, *int64, []Account) ([]Account, error){(&GatewayService{}).filterAccountCandidates, (&GeminiMessagesCompatService{}).filterAccountCandidates} {
		ordered, err := filter(ctx, &g.ID, accounts)
		require.NoError(t, err)
		require.Less(t, ordered[2].Priority, ordered[1].Priority)
		require.Less(t, ordered[1].Priority, ordered[3].Priority)
		require.Less(t, ordered[3].Priority, ordered[0].Priority)
		other := int64(44)
		original, err := filter(ctx, &other, accounts)
		require.NoError(t, err)
		require.Equal(t, accounts, original)
		require.Equal(t, 8, accounts[2].Priority)
	}
}
