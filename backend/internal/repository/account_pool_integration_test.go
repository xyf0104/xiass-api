//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func accountPoolPGService() service.AccountPoolService {
	r := &accountRepository{client: integrationEntClient, sql: integrationDB}
	return service.NewAdminService(nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		integrationEntClient, nil, nil, nil, nil, nil, nil, nil, nil)
}

func cleanupWorkbenchPoolAccount(t *testing.T, email string) {
	t.Helper()
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`WITH removed AS (DELETE FROM accounts WHERE name=$1 RETURNING id)
 DELETE FROM scheduler_outbox o USING removed r
 WHERE o.account_id = r.id OR o.payload->'account_ids' @> jsonb_build_array(r.id)`, email)
		require.NoError(t, err)
	})
}

func TestAccountPoolPGAdminWorkbenchGroupReadback(t *testing.T) {
	ctx := context.Background()
	pools := accountPoolPGService()
	admin := pools.(service.AdminService)
	owner := mustCreateUser(t, integrationEntClient, &service.User{Role: service.RoleAdmin})
	proxy := accountPoolPGProxy(t)
	pool, err := pools.CreateAccountPool(ctx, fmt.Sprintf("admin-%d", owner.ID), &proxy)
	require.NoError(t, err)
	first := mustCreateGroup(t, integrationEntClient, &service.Group{Name: pool.Name + "-first", Platform: service.PlatformOpenAI})
	second := mustCreateGroup(t, integrationEntClient, &service.Group{Name: pool.Name + "-second", Platform: service.PlatformOpenAI})
	email := fmt.Sprintf("admin-pool-%d@fixture.invalid", owner.ID)
	input := &service.CreateAccountInput{
		Name: email, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Credentials: map[string]any{"email": email}, ProxyID: &proxy, Concurrency: 1, Priority: 2,
		SkipDefaultGroupBind: true, SkipMixedChannelCheck: true, PreserveOAuthWorkflowProxy: true,
		AllowOpenAIReauthorizationCredentials: true, OAuthPool: &service.OAuthPoolTarget{OwnerID: owner.ID, PoolID: pool.ID},
		GroupIDs: []int64{second.ID, first.ID, second.ID},
	}
	cleanupWorkbenchPoolAccount(t, email)
	a, err := admin.CreateAccount(ctx, input)
	require.NoError(t, err)
	want := []int64{second.ID, first.ID}
	require.Equal(t, want, a.GroupIDs)
	read, err := admin.GetAccount(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, want, read.GroupIDs)
	require.Len(t, read.Groups, 2)
	require.Equal(t, second.Name, read.Groups[0].Name)
	require.Equal(t, first.Name, read.Groups[1].Name)
	require.Equal(t, strconv.FormatInt(pool.ID, 10), read.GetExtraString(service.AccountPoolExtraKey))
	require.Equal(t, &proxy, read.ProxyID)
	input.GroupIDs = []int64{first.ID}
	_, err = admin.CreateAccount(ctx, input)
	require.ErrorIs(t, err, service.ErrOpenAIOAuthEmailExists)
	read, err = admin.GetAccount(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, want, read.GroupIDs)
}

func TestAccountPoolPGOAuthAtomicAdmission(t *testing.T) {
	ctx := context.Background()
	pools := accountPoolPGService()
	creator := pools.(service.AdminService)
	viewers := pools.(service.AccountPoolViewerService)
	user := mustCreateUser(t, integrationEntClient, &service.User{Role: service.RoleUser})
	g := mustCreateGroup(t, integrationEntClient, &service.Group{Name: fmt.Sprintf("oauth-%d", user.ID), Platform: service.PlatformOpenAI})
	proxy := accountPoolPGProxy(t)
	pool, err := pools.CreateAccountPool(ctx, fmt.Sprintf("oauth-%d", user.ID), &proxy)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`UPDATE account_pools SET openai_auto_pause_percent=95 WHERE id=$1`, pool.ID)
	require.NoError(t, err)
	email := fmt.Sprintf("pool-%d@fixture.invalid", user.ID)
	input := &service.CreateAccountInput{Name: email, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Credentials: map[string]any{"email": email}, ProxyID: &proxy, Concurrency: 1, Priority: 2, SkipDefaultGroupBind: true, SkipMixedChannelCheck: true, PreserveOAuthWorkflowProxy: true, AllowOpenAIReauthorizationCredentials: true, OAuthPool: &service.OAuthPoolTarget{OwnerID: user.ID, PoolID: pool.ID}}
	cleanupWorkbenchPoolAccount(t, email)
	noAccount := func() {
		t.Helper()
		a, err := creator.CreateAccount(ctx, input)
		require.Error(t, err)
		require.Nil(t, a)
		var n int
		require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM accounts WHERE name=$1`, email).Scan(&n))
		require.Zero(t, n)
	}
	input.GroupIDs = []int64{9223372036854775807}
	noAccount()
	input.GroupIDs = []int64{g.ID}
	input.ProxyID = nil
	noAccount()
	input.ProxyID = &proxy
	grant := func() int64 {
		require.NoError(t, viewers.GrantPoolView(ctx, pool.ID, user.ID, &g.ID))
		rows, err := viewers.ListPoolViewers(ctx, pool.ID)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, service.RoleUser, rows[0].Role)
		return rows[0].ID
	}
	input.OAuthPool.GrantID = grant()
	input.GroupIDs = nil
	noAccount()
	input.GroupIDs = []int64{g.ID}
	require.NoError(t, viewers.RevokePoolView(ctx, pool.ID, input.OAuthPool.GrantID))
	noAccount()
	input.OAuthPool.GrantID = grant()
	a, err := creator.CreateAccount(ctx, input)
	require.NoError(t, err)
	persisted, err := creator.GetAccount(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{g.ID}, persisted.GroupIDs)
	require.Equal(t, &proxy, persisted.ProxyID)
	require.Equal(t, strconv.FormatInt(pool.ID, 10), persisted.GetExtraString(service.AccountPoolExtraKey))
	require.Equal(t, strconv.FormatInt(pool.ID, 10), persisted.GetExtraString(service.AccountQuotaPoolExtraKey))
	require.Equal(t, 0.95, persisted.Extra["auto_pause_5h_threshold"])
	require.Equal(t, 0.95, persisted.Extra["auto_pause_7d_threshold"])
	require.True(t, persisted.Schedulable)
	pool, err = pools.GetAccountPool(ctx, pool.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{a.ID}, pool.AccountIDs)
}

func TestAccountPoolPGQuotaDefaultsOnAdmissionOnly(t *testing.T) {
	ctx := context.Background()
	pools := accountPoolPGService()
	proxy := accountPoolPGProxy(t)
	p, err := pools.CreateAccountPool(ctx, fmt.Sprintf("quota-%d", proxy), &proxy)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`UPDATE account_pools SET openai_auto_pause_percent=95 WHERE id=$1`, p.ID)
	require.NoError(t, err)
	a, b := accountPoolPGAccount(t, "plus"), accountPoolPGAccount(t, "plus")
	_, err = integrationDB.Exec(`UPDATE accounts SET schedulable=false WHERE id=$1`, a)
	require.NoError(t, err)
	_, err = pools.AssignAccountPool(ctx, p.ID, []int64{a}, false)
	require.NoError(t, err)
	row := accountPoolPGRead(t, a)
	require.Equal(t, false, row["schedulable"])
	extra := row["extra"].(map[string]any)
	require.Equal(t, 0.95, extra["auto_pause_5h_threshold"])
	require.Equal(t, 0.95, extra["auto_pause_7d_threshold"])
	require.Equal(t, float64(37), extra["codex_7d_used_percent"])
	_, err = integrationDB.Exec(`UPDATE accounts SET extra=extra||'{"auto_pause_5h_threshold":0.8}'::jsonb WHERE id=$1`, a)
	require.NoError(t, err)
	_, err = pools.AssignAccountPool(ctx, p.ID, []int64{a, b}, false)
	require.NoError(t, err)
	require.Equal(t, 0.8, accountPoolPGRead(t, a)["extra"].(map[string]any)["auto_pause_5h_threshold"])
	require.Equal(t, 0.95, accountPoolPGRead(t, b)["extra"].(map[string]any)["auto_pause_5h_threshold"])
}

func accountPoolPGProxy(t *testing.T) int64 {
	t.Helper()
	var id int64
	require.NoError(t, integrationDB.QueryRow(`INSERT INTO proxies (name, protocol, host, port)
        VALUES ('pool-test', 'socks5', '127.0.0.1', 1080) RETURNING id`).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM account_pools WHERE proxy_id=$1`, id)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM proxies WHERE id=$1`, id)
		require.NoError(t, err)
	})
	return id
}

func accountPoolPGAccount(t *testing.T, plan string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, integrationDB.QueryRow(`INSERT INTO accounts
        (name, platform, type, credentials, extra, concurrency, priority)
        VALUES ($1::text, 'openai', 'oauth', jsonb_build_object('plan_type', $1::text),
        '{"unrelated":{"keep":true},"codex_fingerprint_mode":"off","codex_7d_used_percent":37}', 7, 23) RETURNING id`, plan).Scan(&id))
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM accounts WHERE id=$1`, id)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM scheduler_outbox WHERE account_id=$1::bigint OR payload->'account_ids' @> jsonb_build_array($1::bigint)`, id)
		require.NoError(t, err)
	})
	return id
}

func accountPoolPGRead(t *testing.T, id int64) map[string]any {
	t.Helper()
	var raw []byte
	require.NoError(t, integrationDB.QueryRow(`SELECT to_jsonb(a) FROM accounts a WHERE id=$1`, id).Scan(&raw))
	var result map[string]any
	require.NoError(t, json.Unmarshal(raw, &result))
	delete(result, "updated_at")
	return result
}

func TestAccountPoolPGMixedPlansLifecyclePreservesAccountConfiguration(t *testing.T) {
	ctx := context.Background()
	s := accountPoolPGService()
	p1, p2 := accountPoolPGProxy(t), accountPoolPGProxy(t)
	pool, err := s.CreateAccountPool(ctx, fmt.Sprintf("mixed-%d", time.Now().UnixNano()), &p1)
	require.NoError(t, err)
	require.Empty(t, pool.AccountIDs)
	_, err = s.CreateAccountPool(ctx, pool.Name, &p1)
	require.ErrorIs(t, err, service.ErrAccountPoolNameTaken)
	ids := []int64{accountPoolPGAccount(t, "pro"), accountPoolPGAccount(t, "plus"), accountPoolPGAccount(t, "team")}
	before := accountPoolPGRead(t, ids[0])
	pool, err = s.AssignAccountPool(ctx, pool.ID, ids, false)
	require.NoError(t, err)
	require.Equal(t, ids, pool.AccountIDs)
	require.Equal(t, 3, pool.AccountCount)
	actual := accountPoolPGRead(t, ids[0])
	before["proxy_id"] = float64(p1)
	extra := before["extra"].(map[string]any)
	extra[service.AccountPoolExtraKey] = strconv.FormatInt(pool.ID, 10)
	require.Equal(t, before, actual)
	pool, err = s.RenameAccountPool(ctx, pool.ID, pool.Name+"-renamed")
	require.NoError(t, err)
	pool, err = s.SetAccountPoolMemberProxy(ctx, pool.ID, ids[1:2], nil)
	require.NoError(t, err)
	require.Equal(t, &p1, pool.ProxyID)
	require.Equal(t, ids, pool.AccountIDs)
	require.Nil(t, accountPoolPGRead(t, ids[1])["proxy_id"])
	require.Equal(t, float64(p1), accountPoolPGRead(t, ids[0])["proxy_id"])
	require.Equal(t, float64(p1), accountPoolPGRead(t, ids[2])["proxy_id"])
	pool, err = s.SetAccountPoolProxy(ctx, pool.ID, &p2)
	require.NoError(t, err)
	for _, id := range ids {
		require.Equal(t, float64(p2), accountPoolPGRead(t, id)["proxy_id"])
	}
	_, err = s.AssignAccountPool(ctx, pool.ID, ids[:1], true)
	require.NoError(t, err)
	require.Equal(t, float64(p2), accountPoolPGRead(t, ids[0])["proxy_id"])
	require.Nil(t, accountPoolPGRead(t, ids[0])["extra"].(map[string]any)[service.AccountPoolExtraKey])
	require.NoError(t, s.DeleteAccountPool(ctx, pool.ID))
	_, err = s.GetAccountPool(ctx, pool.ID)
	require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
	for _, id := range ids {
		a := accountPoolPGRead(t, id)
		require.Equal(t, float64(p2), a["proxy_id"])
		require.Nil(t, a["extra"].(map[string]any)[service.AccountPoolExtraKey])
	}
}

func TestAccountPoolPGTransactionRollbackIncludesOutbox(t *testing.T) {
	ctx := context.Background()
	r := &accountRepository{client: integrationEntClient, sql: integrationDB}
	id := accountPoolPGAccount(t, "rollback")
	before := accountPoolPGRead(t, id)
	var outboxBefore int
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM scheduler_outbox`).Scan(&outboxBefore))
	failure := errors.New("fail after account write")
	err := r.WithAccountPoolTransaction(ctx, func(ctx context.Context, tx service.AccountPoolRepository) error {
		pool, err := tx.CreateAccountPool(ctx, fmt.Sprintf("rollback-%d", id), nil)
		if err != nil {
			return err
		}
		_, err = tx.BulkUpdate(ctx, []int64{id}, service.AccountBulkUpdate{Extra: map[string]any{service.AccountPoolExtraKey: strconv.FormatInt(pool.ID, 10)}})
		if err != nil {
			return err
		}
		return failure
	})
	require.ErrorIs(t, err, failure)
	require.Equal(t, before, accountPoolPGRead(t, id))
	var outboxAfter, poolCount int
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM scheduler_outbox`).Scan(&outboxAfter))
	require.Equal(t, outboxBefore, outboxAfter)
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM account_pools WHERE name=$1`, fmt.Sprintf("rollback-%d", id)).Scan(&poolCount))
	require.Zero(t, poolCount)
}

func TestAccountPoolPGMissingAccountDoesNotPartiallyAssign(t *testing.T) {
	ctx := context.Background()
	s := accountPoolPGService()
	pool, err := s.CreateAccountPool(ctx, fmt.Sprintf("missing-%d", time.Now().UnixNano()), nil)
	require.NoError(t, err)
	id := accountPoolPGAccount(t, "plus")
	before := accountPoolPGRead(t, id)
	_, err = s.AssignAccountPool(ctx, pool.ID, []int64{id, 9223372036854775807}, false)
	require.ErrorIs(t, err, service.ErrAccountNotFound)
	require.Equal(t, before, accountPoolPGRead(t, id))
}

func TestAccountPoolPGAdminSeesEveryPoolOnlyWhileActive(t *testing.T) {
	ctx := context.Background()
	admin := accountPoolPGService()
	reader := &userRepository{client: integrationEntClient, sql: integrationDB}
	viewer := mustCreateUser(t, integrationEntClient, &service.User{Role: service.RoleAdmin})
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM users WHERE id=$1`, viewer.ID)
		require.NoError(t, err)
	})
	create := func(kind string) *service.AccountPool {
		t.Helper()
		p, err := admin.CreateAccountPool(ctx, fmt.Sprintf("admin-%d-%s", viewer.ID, kind), nil)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, admin.DeleteAccountPool(ctx, p.ID)) })
		return p
	}
	first, empty := create("first"), create("empty")
	account := accountPoolPGAccount(t, "plus")
	_, err := integrationDB.Exec(`UPDATE accounts SET credentials=credentials || '{"email":"owner@example.org"}'::jsonb WHERE id=$1`, account)
	require.NoError(t, err)
	_, err = admin.AssignAccountPool(ctx, first.ID, []int64{account}, false)
	require.NoError(t, err)
	scopes, err := reader.ListPoolViewScopes(ctx, viewer.ID)
	require.NoError(t, err)
	for _, p := range []*service.AccountPool{first, empty} {
		require.Contains(t, scopes, service.PoolViewScope{ID: p.ID, Name: p.Name})
	}
	items, err := reader.PoolViewAccounts(ctx, viewer.ID, first.ID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, account, items[0].ID)
	require.Empty(t, items[0].Credentials)
	require.Equal(t, "plus", items[0].Name)
	require.Equal(t, "owner@example.org", items[0].GetExtraString("email"))
	require.Equal(t, 7, items[0].Concurrency)
	require.True(t, items[0].ViewerIsAdmin)
	scheduling := admin.(service.PoolSchedulingService)
	require.ErrorIs(t, scheduling.SetPoolMemberSchedulable(ctx, viewer.ID, service.RoleAdmin, empty.ID, account, false), service.ErrAccountPoolNotFound)
	require.NoError(t, scheduling.SetPoolMemberSchedulable(ctx, viewer.ID, service.RoleAdmin, first.ID, account, false))
	require.Equal(t, false, accountPoolPGRead(t, account)["schedulable"])
	items, err = reader.PoolViewAccounts(ctx, viewer.ID, empty.ID)
	require.NoError(t, err)
	require.Empty(t, items)
	for _, state := range [][2]string{{"admin", "disabled"}, {"user", "active"}} {
		_, err = integrationDB.Exec(`UPDATE users SET role=$2, status=$3 WHERE id=$1`, viewer.ID, state[0], state[1])
		require.NoError(t, err)
		scopes, err = reader.ListPoolViewScopes(ctx, viewer.ID)
		require.NoError(t, err)
		require.Empty(t, scopes)
		_, err = reader.PoolViewAccounts(ctx, viewer.ID, first.ID)
		require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
		require.ErrorIs(t, scheduling.SetPoolMemberSchedulable(ctx, viewer.ID, service.RoleAdmin, first.ID, account, true), service.ErrAccountPoolNotFound)
	}
}

func TestAccountPoolPGViewerIsolationAndRevocation(t *testing.T) {
	ctx := context.Background()
	admin := accountPoolPGService()
	grants := admin.(service.AccountPoolViewerService)
	reader := &userRepository{client: integrationEntClient, sql: integrationDB}
	user := mustCreateUser(t, integrationEntClient, &service.User{})
	other := mustCreateUser(t, integrationEntClient, &service.User{})
	g := mustCreateGroup(t, integrationEntClient, &service.Group{Name: fmt.Sprintf("viewer-%d", user.ID)})
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM users WHERE id IN ($1,$2)`, user.ID, other.ID)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, g.ID)
		require.NoError(t, err)
	})
	p, err := admin.CreateAccountPool(ctx, g.Name, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM account_pools WHERE id=$1`, p.ID)
		require.NoError(t, err)
	})
	a, b, c := accountPoolPGAccount(t, "a"), accountPoolPGAccount(t, "b"), accountPoolPGAccount(t, "c")
	_, err = integrationDB.Exec(`UPDATE accounts SET credentials=credentials || '{"email":"owner@example.org"}'::jsonb,
		extra=extra || '{"codex_5h_used_percent":null,"codex_7d_window_minutes":10080,"email":"hidden@example.org"}'::jsonb WHERE id=$1`, a)
	require.NoError(t, err)
	_, err = admin.AssignAccountPool(ctx, p.ID, []int64{a, b}, false)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`INSERT INTO account_groups (account_id,group_id) VALUES ($1,$3),($2,$3)`, a, c, g.ID)
	require.NoError(t, err)
	views, err := reader.ListPoolViewScopes(ctx, user.ID)
	require.NoError(t, err)
	require.Empty(t, views)
	require.NoError(t, grants.GrantPoolView(ctx, p.ID, user.ID, &g.ID))
	require.Error(t, grants.GrantPoolView(ctx, p.ID, user.ID, &g.ID))
	views, err = reader.ListPoolViewScopes(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, views, 1)
	grant := views[0].ID
	scheduling := admin.(service.PoolSchedulingService)
	change := func(id int64, enabled bool) error {
		return scheduling.SetPoolMemberSchedulable(ctx, user.ID, service.RoleWorkbenchAdmin, grant, id, enabled)
	}
	require.ErrorIs(t, change(a, false), service.ErrAccountPoolNotFound)
	resolver := admin.(service.WorkbenchScopeService)
	workbench, err := resolver.ResolveWorkbenchScope(ctx, user.ID, grant)
	require.NoError(t, err)
	require.Equal(t, p.ID, workbench.PoolID)
	require.Equal(t, &g.ID, workbench.GroupID)
	_, err = resolver.ResolveWorkbenchScope(ctx, other.ID, grant)
	require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
	_, err = integrationDB.Exec(`UPDATE users SET role=$1 WHERE id IN ($2,$3)`, service.RoleWorkbenchAdmin, user.ID, other.ID)
	require.NoError(t, err)
	views, err = reader.ListPoolViewScopes(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, views)
	views, err = reader.ListPoolViewScopes(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, grant, views[0].ID)
	_, err = reader.PoolViewAccounts(ctx, other.ID, grant)
	require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
	items, err := reader.PoolViewAccounts(ctx, user.ID, grant)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, a, items[0].ID)
	require.False(t, items[0].ViewerIsAdmin)
	require.Equal(t, []int64{g.ID}, items[0].GroupIDs)
	cache := NewConcurrencyCache(testRedis(t), testSlotTTLMinutes, int(testSlotTTL.Seconds()))
	concurrency := service.NewConcurrencyService(cache)
	groupCache := cache.(service.UserGroupAccountConcurrencyCache)
	require.NoError(t, groupCache.TrackUserGroupAccountSlot(ctx, user.ID, g.ID, a, "in-group"))
	require.NoError(t, groupCache.TrackUserGroupAccountSlot(ctx, other.ID, g.ID, a, "other-user"))
	require.NoError(t, groupCache.TrackUserGroupAccountSlot(ctx, user.ID, g.ID+1, a, "elsewhere"))
	viewService := service.NewUserService(reader, nil, nil, nil)
	visible, err := viewService.PoolViewMembers(ctx, user.ID, grant, service.OpsOpenAIAccountQuotaAutoPauseSettings{})
	require.NoError(t, err)
	concurrency.PopulatePoolConcurrency(ctx, visible)
	require.Len(t, visible, 1)
	require.NotNil(t, visible[0].CurrentConcurrency)
	require.Equal(t, 1, *visible[0].CurrentConcurrency)
	require.ErrorIs(t, change(b, false), service.ErrAccountPoolNotFound)
	require.ErrorIs(t, change(c, false), service.ErrAccountPoolNotFound)
	require.ErrorIs(t, scheduling.SetPoolMemberSchedulable(ctx, other.ID, service.RoleWorkbenchAdmin, grant, a, false), service.ErrAccountPoolNotFound)
	before := accountPoolPGRead(t, a)
	require.NoError(t, change(a, false))
	after := accountPoolPGRead(t, a)
	require.Equal(t, false, after["schedulable"])
	require.Equal(t, true, accountPoolPGRead(t, b)["schedulable"])
	require.Equal(t, true, accountPoolPGRead(t, c)["schedulable"])
	before["schedulable"] = false
	require.Equal(t, before, after)
	require.NoError(t, change(a, false))
	require.Equal(t, after, accountPoolPGRead(t, a))
	require.NoError(t, change(a, true))
	require.Equal(t, true, accountPoolPGRead(t, a)["schedulable"])
	require.Equal(t, "a", items[0].Name)
	require.Equal(t, "owner@example.org", items[0].GetExtraString("email"))
	require.Empty(t, items[0].Credentials)
	require.Equal(t, float64(37), items[0].Extra["codex_7d_used_percent"])
	require.Contains(t, items[0].Extra, "codex_5h_used_percent")
	require.Nil(t, items[0].Extra["codex_5h_used_percent"])
	require.Equal(t, float64(10080), items[0].Extra["codex_7d_window_minutes"])
	_, err = integrationDB.Exec(`DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2`, a, g.ID)
	require.NoError(t, err)
	require.ErrorIs(t, change(a, false), service.ErrAccountPoolNotFound)
	items, err = reader.PoolViewAccounts(ctx, user.ID, grant)
	require.NoError(t, err)
	require.Empty(t, items)
	_, err = integrationDB.Exec(`UPDATE groups SET deleted_at=NOW() WHERE id=$1`, g.ID)
	require.NoError(t, err)
	_, err = reader.PoolViewAccounts(ctx, user.ID, grant)
	require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
	require.NoError(t, grants.GrantPoolView(ctx, p.ID, other.ID, nil))
	viewers, err := grants.ListPoolViewers(ctx, p.ID)
	require.NoError(t, err)
	require.Len(t, viewers, 2)
	grant = viewers[1].ID
	wholePoolChange := func(id int64) error {
		return scheduling.SetPoolMemberSchedulable(ctx, other.ID, service.RoleWorkbenchAdmin, grant, id, false)
	}
	require.NoError(t, wholePoolChange(a))
	items, err = reader.PoolViewAccounts(ctx, other.ID, grant)
	require.NoError(t, err)
	require.Len(t, items, 2)
	_, err = admin.AssignAccountPool(ctx, p.ID, []int64{b}, true)
	require.NoError(t, err)
	require.ErrorIs(t, wholePoolChange(b), service.ErrAccountPoolNotFound)
	items, err = reader.PoolViewAccounts(ctx, other.ID, grant)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NoError(t, grants.RevokePoolView(ctx, p.ID, grant))
	require.ErrorIs(t, wholePoolChange(a), service.ErrAccountPoolNotFound)
	_, err = reader.PoolViewAccounts(ctx, other.ID, grant)
	require.ErrorIs(t, err, service.ErrAccountPoolNotFound)
	views, err = reader.ListPoolViewScopes(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, views)
}

func TestAccountPoolPGPersonalConcurrency(t *testing.T) {
	ctx := context.Background()
	pools := accountPoolPGService()
	grants := pools.(service.AccountPoolViewerService)
	reader := &userRepository{client: integrationEntClient, sql: integrationDB}
	views := service.NewUserService(reader, nil, nil, nil)
	cache := NewConcurrencyCache(testRedis(t), testSlotTTLMinutes, int(testSlotTTL.Seconds()))
	concurrency := service.NewConcurrencyService(cache)
	newViewer := func(role string) int64 {
		t.Helper()
		u := mustCreateUser(t, integrationEntClient, &service.User{Role: role})
		t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, u.ID) })
		return u.ID
	}
	admin, first, second, idle := newViewer(service.RoleAdmin), newViewer(service.RoleWorkbenchAdmin), newViewer(service.RoleWorkbenchAdmin), newViewer(service.RoleUser)
	pool, err := pools.CreateAccountPool(ctx, fmt.Sprintf("personal-%d", admin), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pools.DeleteAccountPool(ctx, pool.ID)) })
	for _, viewer := range []int64{first, second, idle} {
		require.NoError(t, grants.GrantPoolView(ctx, pool.ID, viewer, nil))
	}
	a, b := accountPoolPGAccount(t, "one"), accountPoolPGAccount(t, "two")
	_, err = pools.AssignAccountPool(ctx, pool.ID, []int64{a, b}, false)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`UPDATE accounts SET concurrency=5 WHERE id IN ($1,$2)`, a, b)
	require.NoError(t, err)
	group := func(name string) *service.Group {
		t.Helper()
		g := mustCreateGroup(t, integrationEntClient, &service.Group{Name: pool.Name + name, Platform: service.PlatformOpenAI})
		t.Cleanup(func() { _, _ = integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, g.ID) })
		_, err := integrationDB.Exec(`INSERT INTO account_groups (account_id,group_id) VALUES ($1,$3),($2,$3)`, a, b, g.ID)
		require.NoError(t, err)
		return g
	}
	g1, g2 := group("-one"), group("-two")
	acquire := func(user, account int64, g *service.Group) func() {
		t.Helper()
		req := context.WithValue(context.WithValue(ctx, ctxkey.UserID, user), ctxkey.Group, g)
		slot, err := concurrency.AcquireAccountSlot(req, account, 5)
		require.NoError(t, err)
		require.True(t, slot.Acquired)
		return slot.ReleaseFunc
	}
	release := acquire(first, a, g1)
	defer acquire(first, a, g2)()
	for range 3 {
		defer acquire(second, a, g1)()
	}
	defer acquire(second, b, g2)()
	check := func(user int64, wantA, wantB int) {
		t.Helper()
		scopes, err := reader.ListPoolViewScopes(ctx, user)
		require.NoError(t, err)
		var scopeID int64
		for _, scope := range scopes {
			if scope.Name == pool.Name {
				scopeID = scope.ID
			}
		}
		require.Positive(t, scopeID)
		rows, err := views.PoolViewMembers(ctx, user, scopeID, service.OpsOpenAIAccountQuotaAutoPauseSettings{})
		require.NoError(t, err)
		concurrency.PopulatePoolConcurrency(ctx, rows)
		require.Len(t, rows, 2)
		for i, want := range []int{wantA, wantB} {
			require.Equal(t, 5, rows[i].Concurrency)
			require.Equal(t, &want, rows[i].CurrentConcurrency)
		}
	}
	check(admin, 5, 1)
	check(first, 2, 0)
	check(second, 3, 1)
	check(idle, 0, 0)
	// A manual stop and a weekly pause must not drop or expose in-flight counts.
	require.NoError(t, pools.(service.PoolSchedulingService).SetPoolMemberSchedulable(ctx, admin, service.RoleAdmin, pool.ID, a, false))
	_, err = integrationDB.Exec(`UPDATE accounts SET extra=extra || '{"auto_pause_7d_threshold":0.95,"codex_7d_used_percent":95}'::jsonb WHERE id=$1`, b)
	require.NoError(t, err)
	rows, err := views.PoolViewMembers(ctx, admin, pool.ID, service.OpsOpenAIAccountQuotaAutoPauseSettings{})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "paused", rows[0].Status)
	require.Equal(t, "quota", rows[1].Status)
	require.Equal(t, "7d", rows[1].QuotaPauseWindow)
	check(admin, 5, 1)
	check(first, 2, 0)
	check(idle, 0, 0)
	release()
	check(first, 1, 0)
	check(second, 3, 1)
	check(admin, 4, 1)
}

func TestAccountPoolPGRecentFirstTokensAndCapacity(t *testing.T) {
	ctx := context.Background()
	pools := accountPoolPGService()
	reader := &userRepository{client: integrationEntClient, sql: integrationDB}
	viewer := mustCreateUser(t, integrationEntClient, &service.User{Role: service.RoleAdmin})
	key := mustCreateApiKey(t, integrationEntClient, &service.APIKey{UserID: viewer.ID})
	t.Cleanup(func() {
		_, _ = integrationDB.Exec(`DELETE FROM api_keys WHERE id=$1`, key.ID)
		_, _ = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, viewer.ID)
	})
	pool, err := pools.CreateAccountPool(ctx, fmt.Sprintf("capacity-%d", viewer.ID), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pools.DeleteAccountPool(ctx, pool.ID)) })
	proxy := accountPoolPGProxy(t)
	a, b := accountPoolPGAccount(t, "one"), accountPoolPGAccount(t, "two")
	_, err = pools.AssignAccountPool(ctx, pool.ID, []int64{a, b}, false)
	require.NoError(t, err)
	_, err = integrationDB.Exec(`UPDATE accounts SET extra=extra || jsonb_build_object('xiass_multi_proxy',
		jsonb_build_object('bindings',jsonb_build_array(jsonb_build_object('proxy_id',$2::bigint,'max_concurrency',5)))) WHERE id=$1`, a, proxy)
	require.NoError(t, err)
	insert := func(id int64, n int, ms any) {
		t.Helper()
		_, err := integrationDB.Exec(`INSERT INTO usage_logs (account_id,user_id,api_key_id,model,first_token_ms,created_at)
			SELECT $1,$2,$3,'fixture',$4,'2026-01-02T00:00:00Z' FROM generate_series(1,$5::int)`, id, viewer.ID, key.ID, ms, n)
		require.NoError(t, err)
	}
	check := func(want bool) service.PoolViewAccount {
		t.Helper()
		items, err := reader.PoolViewAccounts(ctx, viewer.ID, pool.ID)
		require.NoError(t, err)
		require.Len(t, items, 2)
		require.Equal(t, want, items[0].SlowFirstTokens)
		require.False(t, items[1].SlowFirstTokens)
		require.Equal(t, 7, items[1].Concurrency)
		return items[0]
	}
	insert(a, 9, 12000)
	insert(b, 1, 9999)
	require.Equal(t, 5, check(false).Concurrency)
	insert(a, 1, 10000)
	check(true)
	cache := NewConcurrencyCache(testRedis(t), testSlotTTLMinutes, int(testSlotTTL.Seconds()))
	for _, request := range []string{"request-1", "request-2"} {
		acquired, err := cache.AcquireAccountSlot(ctx, a, 5, request)
		require.NoError(t, err)
		require.True(t, acquired)
	}
	viewService := service.NewUserService(reader, nil, nil, nil)
	visible, err := viewService.PoolViewMembers(ctx, viewer.ID, pool.ID, service.OpsOpenAIAccountQuotaAutoPauseSettings{})
	require.NoError(t, err)
	service.NewConcurrencyService(cache).PopulatePoolConcurrency(ctx, visible)
	require.Len(t, visible, 2)
	require.True(t, visible[0].SuspectedRateLimit)
	require.Equal(t, 5, visible[0].Concurrency)
	require.NotNil(t, visible[0].CurrentConcurrency)
	require.Equal(t, 2, *visible[0].CurrentConcurrency)
	require.NotNil(t, visible[1].CurrentConcurrency)
	require.Zero(t, *visible[1].CurrentConcurrency)
	insert(a, 1, 9999)
	insert(a, 9, 11000)
	check(false)
	insert(a, 1, 11000)
	check(true)
	insert(a, 1, nil)
	check(false)
	_, err = integrationDB.Exec(`UPDATE proxies SET expires_at=NOW() - interval '1 hour' WHERE id=$1`, proxy)
	require.NoError(t, err)
	member := check(false)
	require.Zero(t, member.Concurrency)
	require.False(t, member.IsSchedulable())
}
