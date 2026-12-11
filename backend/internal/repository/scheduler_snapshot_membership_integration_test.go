//go:build integration

package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerSnapshotConfiguredMembership(t *testing.T) {
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformAnthropic, service.PlatformGemini} {
		t.Run(platform, func(t *testing.T) {
			ctx := context.Background()
			tx := testEntTx(t)
			client := tx.Client()
			// Shared pools include committed fixtures from earlier tests. Isolate
			// this pool within the transaction, which rolls back after the test.
			_, err := client.Account.Update().SetStatus(service.StatusDisabled).Save(ctx)
			require.NoError(t, err)
			repo := newAccountRepositoryWithSQL(client, tx, nil)
			group := mustCreateGroup(t, client, &service.Group{Name: "snapshot-pool", Platform: platform})
			other := mustCreateGroup(t, client, &service.Group{Name: "snapshot-other", Platform: platform})
			future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
			ids := make(map[int64]map[string]int64)
			for _, gid := range []int64{0, group.ID, other.ID} {
				ids[gid] = make(map[string]int64)
				for _, kind := range []string{"ready", "cooling", "rate_limited", "overloaded", "temporary", "expired", "manual", "disabled", "deleted", "other_platform", "mixed_on", "mixed_off"} {
					accountPlatform := platform
					if kind == "mixed_on" || kind == "mixed_off" {
						accountPlatform = service.PlatformAntigravity
					}
					if kind == "other_platform" {
						accountPlatform = service.PlatformGrok
						if platform == accountPlatform {
							accountPlatform = service.PlatformOpenAI
						}
					}
					create := client.Account.Create().SetName(fmt.Sprintf("%s-%d", kind, gid)).
						SetPlatform(accountPlatform).SetType(service.AccountTypeAPIKey).
						SetCredentials(map[string]any{}).SetExtra(map[string]any{"mixed_scheduling": kind == "mixed_on"}).
						SetStatus(service.StatusActive).SetSchedulable(kind != "manual")
					switch kind {
					case "cooling":
						create.SetRateLimitResetAt(future).SetOverloadUntil(future).SetTempUnschedulableUntil(future)
					case "rate_limited":
						create.SetRateLimitResetAt(future)
					case "overloaded":
						create.SetOverloadUntil(future)
					case "temporary":
						create.SetTempUnschedulableUntil(future)
					case "expired":
						create.SetExpiresAt(past).SetAutoPauseOnExpired(true)
					case "disabled":
						create.SetStatus(service.StatusDisabled)
					case "deleted":
						create.SetDeletedAt(past)
					}
					account, err := create.Save(ctx)
					require.NoError(t, err)
					ids[gid][kind] = account.ID
					if gid > 0 {
						_, err = client.AccountGroup.Create().SetAccountID(account.ID).SetGroupID(gid).Save(ctx)
						require.NoError(t, err)
					}
				}
			}

			for _, scope := range []struct {
				name, mode string
				isolate    bool
				keyGroup   *int64
				bucket     int64
				members    []int64
			}{
				{"simple", config.RunModeSimple, false, &group.ID, 0, []int64{0, group.ID, other.ID}},
				{"group", config.RunModeStandard, false, &group.ID, group.ID, []int64{group.ID}},
				{"ungrouped", config.RunModeStandard, false, nil, 0, []int64{0}},
				{"isolated_group", config.RunModeSimple, true, &group.ID, group.ID, []int64{group.ID}},
				{"isolated_ungrouped", config.RunModeSimple, true, nil, 0, []int64{0}},
			} {
				for _, forced := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/forced=%t", scope.name, forced), func(t *testing.T) {
						cfg := &config.Config{RunMode: scope.mode, SimpleMode: config.SimpleModeConfig{GroupIsolation: scope.isolate}}
						cfg.Gateway.Scheduling.DbFallbackEnabled = true
						mixed := platform != service.PlatformOpenAI && !forced
						var wantReady, wantMembers []int64
						for _, gid := range scope.members {
							wantReady = append(wantReady, ids[gid]["ready"])
							wantMembers = append(wantMembers, ids[gid]["ready"], ids[gid]["cooling"], ids[gid]["rate_limited"], ids[gid]["overloaded"], ids[gid]["temporary"], ids[gid]["expired"])
							if mixed {
								wantReady = append(wantReady, ids[gid]["mixed_on"])
								wantMembers = append(wantMembers, ids[gid]["mixed_on"])
							}
						}
						cache := NewSchedulerCache(testRedis(t))
						svc := service.NewSchedulerSnapshotService(cache, nil, repo, nil, cfg)
						accountIDs := func(accounts []service.Account) []int64 {
							out := make([]int64, len(accounts))
							for i := range accounts {
								out[i] = accounts[i].ID
							}
							return out
						}
						for range 2 {
							accounts, useMixed, err := svc.ListSchedulableAccounts(ctx, scope.keyGroup, platform, forced)
							require.NoError(t, err)
							require.Equal(t, mixed, useMixed)
							require.ElementsMatch(t, wantReady, accountIDs(accounts), "both DB fallback and cache hit enforce current eligibility")
						}
						bucket := service.SchedulerBucket{GroupID: scope.bucket, Platform: platform, Mode: service.SchedulerModeSingle}
						if forced {
							bucket.Mode = service.SchedulerModeForced
						} else if mixed {
							bucket.Mode = service.SchedulerModeMixed
						}
						members, hit, err := cache.GetSnapshot(ctx, bucket)
						require.NoError(t, err)
						require.True(t, hit)
						memberIDs := make([]int64, len(members))
						for i := range members {
							memberIDs[i] = members[i].ID
						}
						require.ElementsMatch(t, wantMembers, memberIDs, "the stored pool retains timed blocks without widening platform/group or manual eligibility")
					})
				}
			}
		})
	}
}

func TestSchedulerSnapshotTimedMemberBecomesEligibleWithoutRebuild(t *testing.T) {
	ctx := context.Background()
	cache := NewSchedulerCache(testRedis(t))
	bucket := service.SchedulerBucket{Platform: service.PlatformOpenAI, Mode: service.SchedulerModeSingle}
	token, err := cache.CaptureBucketWriteToken(ctx, bucket)
	require.NoError(t, err)
	until := time.Now().Add(2 * time.Second)
	account := service.Account{
		ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		RateLimitResetAt: &until, OverloadUntil: &until, TempUnschedulableUntil: &until,
	}
	require.NoError(t, cache.SetSnapshot(ctx, bucket, token, []service.Account{account}))
	// With no repository or fallback, recovery must use the published member.
	svc := service.NewSchedulerSnapshotService(cache, nil, nil, nil, &config.Config{RunMode: config.RunModeStandard})
	require.Eventually(t, func() bool {
		accounts, _, err := svc.ListSchedulableAccounts(ctx, nil, service.PlatformOpenAI, false)
		return err == nil && len(accounts) == 1 && accounts[0].ID == account.ID
	}, 10*time.Second, 50*time.Millisecond)
}
