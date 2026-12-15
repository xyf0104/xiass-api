package repository

import (
	"context"
	"encoding/json"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbproxy "github.com/Wei-Shaw/sub2api/ent/proxy"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.AccountPoolViewerService = (*accountRepository)(nil)
var _ service.PoolViewRepository = (*userRepository)(nil)

// Resolve the grant, current proxy and visible members together. A group grant
// may add to that group even when empty; a whole-pool grant cannot introduce
// unrelated groups. No credential or proxy configuration is fetched here.
func (r *accountRepository) ResolveWorkbenchScope(ctx context.Context, userID, grantID int64) (*service.WorkbenchScope, error) {
	// Recheck after locking: revocation and role changes must serialize with admission.
	if tx := dbent.TxFromContext(ctx); tx != nil {
		if _, err := tx.Client().ExecContext(ctx, `SELECT v.id FROM account_pool_viewers v JOIN users u ON u.id=v.user_id
			WHERE v.user_id=$1 AND v.id=$2 FOR SHARE OF v,u`, userID, grantID); err != nil {
			return nil, err
		}
	}
	rows, err := r.sql.QueryContext(ctx, poolViewScopes+`, target AS (
        SELECT s.*, p.proxy_id FROM scopes s JOIN account_pools p ON p.id=s.pool_id
        WHERE s.id=$2 AND (SELECT role FROM viewer) IN ('user','workbench_admin')
    ), members AS (
        SELECT a.id FROM target t JOIN accounts a ON a.extra->>'xiass_account_pool'=t.pool_id::text
        WHERE a.deleted_at IS NULL AND a.parent_account_id IS NULL AND a.platform='openai' AND a.type='oauth'
          AND (t.group_id IS NULL OR EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id AND ag.group_id=t.group_id))
    ) SELECT id, pool_id, name, proxy_id, group_id, ARRAY(SELECT id FROM members ORDER BY id),
        CASE WHEN group_id IS NOT NULL THEN ARRAY[group_id] ELSE ARRAY(
            SELECT DISTINCT ag.group_id FROM members m JOIN account_groups ag ON ag.account_id=m.id ORDER BY ag.group_id
        ) END FROM target`, userID, grantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrAccountPoolNotFound
	}
	var scope service.WorkbenchScope
	if err := rows.Scan(&scope.GrantID, &scope.PoolID, &scope.Name, &scope.ProxyID, &scope.GroupID, pq.Array(&scope.AccountIDs), pq.Array(&scope.GroupIDs)); err != nil {
		return nil, err
	}
	return &scope, rows.Close()
}

func (r *accountRepository) ListPoolViewers(ctx context.Context, poolID int64) ([]service.AccountPoolViewer, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT v.id, u.id, u.email, u.role, v.group_id, COALESCE(g.name, '')
        FROM account_pool_viewers v JOIN users u ON u.id=v.user_id AND u.deleted_at IS NULL
        LEFT JOIN groups g ON g.id=v.group_id AND g.deleted_at IS NULL
        WHERE v.pool_id=$1 ORDER BY v.id`, poolID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.AccountPoolViewer, 0)
	for rows.Next() {
		var v service.AccountPoolViewer
		if err := rows.Scan(&v.ID, &v.UserID, &v.Email, &v.Role, &v.GroupID, &v.GroupName); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (r *accountRepository) GrantPoolView(ctx context.Context, poolID, userID int64, groupID *int64) error {
	result, err := r.sql.ExecContext(ctx, `INSERT INTO account_pool_viewers (pool_id, user_id, group_id)
        SELECT p.id, u.id, $3::bigint FROM account_pools p JOIN users u ON u.id=$2
        WHERE p.id=$1 AND u.deleted_at IS NULL AND u.status='active' AND u.role IN ('user','workbench_admin')
          AND ($3::bigint IS NULL OR EXISTS (SELECT 1 FROM groups g WHERE g.id=$3 AND g.deleted_at IS NULL))
        ON CONFLICT DO NOTHING`, poolID, userID, groupID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return infraerrors.BadRequest("INVALID_POOL_VIEWER", "Invalid pool, inactive user, missing group or duplicate grant")
	}
	return err
}

func (r *accountRepository) RevokePoolView(ctx context.Context, poolID, grantID int64) error {
	_, err := r.sql.ExecContext(ctx, `DELETE FROM account_pool_viewers WHERE pool_id=$1 AND id=$2`, poolID, grantID)
	return err
}

// Resolve scopes and membership against the current role in the same snapshot.
// Only admins use pool IDs. Users always need a grant, even if its ID matches a pool ID.
const poolViewScopes = `WITH viewer AS (
    SELECT id, role FROM users WHERE id=$1 AND deleted_at IS NULL AND status='active'
), scopes AS (
    SELECT p.id, p.id AS pool_id, p.name, NULL::bigint AS group_id, NULL::text AS group_name
    FROM viewer u CROSS JOIN account_pools p WHERE u.role='admin'
    UNION ALL
    SELECT v.id, p.id, p.name, v.group_id, g.name
    FROM viewer u JOIN account_pool_viewers v ON v.user_id=u.id
    JOIN account_pools p ON p.id=v.pool_id
    LEFT JOIN groups g ON g.id=v.group_id AND g.deleted_at IS NULL
    WHERE u.role IN ('user','workbench_admin') AND (v.group_id IS NULL OR g.id IS NOT NULL)
) `

func (r *userRepository) ListPoolViewScopes(ctx context.Context, userID int64) ([]service.PoolViewScope, error) {
	rows, err := r.sql.QueryContext(ctx, poolViewScopes+`SELECT id, name, COALESCE(group_name, '')
        FROM scopes ORDER BY name, group_name, id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.PoolViewScope, 0)
	for rows.Next() {
		var v service.PoolViewScope
		if err := rows.Scan(&v.ID, &v.Name, &v.GroupName); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (r *userRepository) PoolViewAccounts(ctx context.Context, userID, scopeID int64) ([]service.PoolViewAccount, error) {
	// One snapshot checks the scope and membership. A NULL account means the
	// scope exists but is empty. Both roles see the same fields within their scope.
	// Limit before counting: a missing TTFT or one fast request breaks the streak.
	// Only the per-account flag leaves the database, never individual requests.
	rows, err := r.sql.QueryContext(ctx, poolViewScopes+`SELECT COALESCE(a.id,0),
        COALESCE(a.name,''), COALESCE(NULLIF(BTRIM(a.credentials->>'email'),''),
            NULLIF(BTRIM(a.credentials->>'xiass_openai_oauth_reauth_email'),''), BTRIM(a.extra->>'email'), ''),
        COALESCE(a.platform,''), COALESCE(a.type,''), COALESCE(a.concurrency,0),
        (SELECT role='admin' FROM viewer),
        CASE WHEN (SELECT role='admin' FROM viewer) THEN '{}'::bigint[]
             WHEN v.group_id IS NOT NULL THEN ARRAY[v.group_id]
             ELSE ARRAY(SELECT ag.group_id FROM account_groups ag WHERE ag.account_id=a.id) END,
        (SELECT COUNT(*) FILTER (WHERE latest.first_token_ms >= 10000) = 10 FROM (
            SELECT l.first_token_ms FROM usage_logs l WHERE l.account_id=a.id
            ORDER BY l.created_at DESC, l.id DESC LIMIT 10
        ) latest),
        COALESCE(a.status,''), COALESCE(a.schedulable,false), COALESCE(a.auto_pause_on_expired,false),
        a.expires_at, a.rate_limit_reset_at, a.overload_until, a.temp_unschedulable_until,
        (SELECT jsonb_object_agg(k, a.extra->k) FROM unnest(ARRAY[
          'codex_usage_updated_at','codex_5h_used_percent','codex_7d_used_percent',
          'codex_5h_window_minutes','codex_7d_window_minutes',
          'codex_5h_reset_at','codex_7d_reset_at','codex_5h_reset_after_seconds','codex_7d_reset_after_seconds',
          'auto_pause_5h_threshold','auto_pause_7d_threshold','auto_pause_5h_disabled','auto_pause_7d_disabled',
          'xiass_account_pool','xiass_quota_pool_id','xiass_multi_proxy',
          'codex_credits_enabled','codex_credits_snapshot','quota_limit','quota_used',
          'quota_daily_limit','quota_daily_used','quota_daily_start','quota_daily_reset_mode','quota_daily_reset_hour',
          'quota_weekly_limit','quota_weekly_used','quota_weekly_start','quota_weekly_reset_mode','quota_weekly_reset_day',
          'quota_weekly_reset_hour','quota_reset_timezone']) AS k WHERE a.extra ? k)
        FROM scopes v
        LEFT JOIN accounts a ON a.extra->>'xiass_account_pool'=v.pool_id::text AND a.deleted_at IS NULL
            AND a.parent_account_id IS NULL AND (v.group_id IS NULL OR EXISTS (
                SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id AND ag.group_id=v.group_id
            )) WHERE v.id=$2 ORDER BY a.id`, userID, scopeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var accounts []service.PoolViewAccount
	var proxyIDs []int64
	for rows.Next() {
		var a service.PoolViewAccount
		var email string
		var raw []byte
		if err := rows.Scan(&a.ID, &a.Name, &email, &a.Platform, &a.Type, &a.Concurrency,
			&a.ViewerIsAdmin, pq.Array(&a.GroupIDs), &a.SlowFirstTokens,
			&a.Status, &a.Schedulable, &a.AutoPauseOnExpired,
			&a.ExpiresAt, &a.RateLimitResetAt, &a.OverloadUntil, &a.TempUnschedulableUntil, &raw); err != nil {
			return nil, err
		}
		if a.ID == 0 {
			return []service.PoolViewAccount{}, rows.Close()
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a.Extra); err != nil {
				return nil, err
			}
			proxyIDs = append(proxyIDs, service.AccountProxyBindingIDsFromExtra(a.Extra)...)
		}
		if email != "" {
			if a.Extra == nil {
				a.Extra = make(map[string]any)
			}
			a.Extra["email"] = email
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if accounts == nil {
		return nil, service.ErrAccountPoolNotFound
	}
	// Use the same effective limit as account management, without fetching
	// proxy credentials or destinations for a pool viewer.
	proxies := make(map[int64]*service.Proxy)
	if len(proxyIDs) > 0 {
		states, err := r.client.Proxy.Query().Where(dbproxy.IDIn(uniquePositiveInt64s(proxyIDs)...)).
			Select(dbproxy.FieldID, dbproxy.FieldStatus, dbproxy.FieldExpiresAt).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range states {
			proxies[p.ID] = &service.Proxy{ID: p.ID, Status: p.Status, ExpiresAt: p.ExpiresAt}
		}
	}
	for i := range accounts {
		service.HydrateAccountProxyBindings(&accounts[i].Account, proxies)
	}
	return accounts, nil
}

// Lock the current role, grant and membership through the scheduling write.
// An admin's scope is a pool ID; a delegated admin's scope is only a grant ID.
func (r *accountRepository) LockPoolSchedulingTarget(ctx context.Context, userID int64, role string, scopeID, accountID int64) (bool, error) {
	if dbent.TxFromContext(ctx) == nil {
		return false, service.ErrAccountPoolUnavailable
	}
	const target = `SELECT a.schedulable FROM users u
        JOIN accounts a ON a.id=$3 AND a.deleted_at IS NULL AND a.parent_account_id IS NULL
        JOIN account_pools p ON a.extra->>'xiass_account_pool'=p.id::text `
	const viewer = `u.id=$1 AND u.deleted_at IS NULL AND u.status='active' AND u.role=$4 `
	var query string
	switch role {
	case service.RoleAdmin:
		query = target + `WHERE ` + viewer + `AND p.id=$2 FOR SHARE OF u,p FOR UPDATE OF a`
	case service.RoleWorkbenchAdmin:
		query = target + `JOIN account_pool_viewers v ON v.pool_id=p.id AND v.user_id=u.id AND v.id=$2
            WHERE ` + viewer + `AND (v.group_id IS NULL OR EXISTS (
                SELECT 1 FROM account_groups ag JOIN groups g ON g.id=ag.group_id AND g.deleted_at IS NULL
                WHERE ag.account_id=a.id AND ag.group_id=v.group_id FOR SHARE OF ag,g
            )) FOR SHARE OF u,p,v FOR UPDATE OF a`
	default:
		return false, service.ErrAccountPoolNotFound
	}
	rows, err := r.sql.QueryContext(ctx, query, userID, scopeID, accountID, role)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, service.ErrAccountPoolNotFound
	}
	var current bool
	if err := rows.Scan(&current); err != nil {
		return false, err
	}
	return current, rows.Close()
}
