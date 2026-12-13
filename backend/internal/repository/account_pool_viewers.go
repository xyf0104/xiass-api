package repository

import (
	"context"
	"encoding/json"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.AccountPoolViewerService = (*accountRepository)(nil)
var _ service.PoolViewRepository = (*userRepository)(nil)

func (r *accountRepository) ListPoolViewers(ctx context.Context, poolID int64) ([]service.AccountPoolViewer, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT v.id, u.id, u.email, v.group_id, COALESCE(g.name, '')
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
		if err := rows.Scan(&v.ID, &v.UserID, &v.Email, &v.GroupID, &v.GroupName); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}

func (r *accountRepository) GrantPoolView(ctx context.Context, poolID, userID int64, groupID *int64) error {
	result, err := r.sql.ExecContext(ctx, `INSERT INTO account_pool_viewers (pool_id, user_id, group_id)
        SELECT p.id, u.id, $3::bigint FROM account_pools p JOIN users u ON u.id=$2
        WHERE p.id=$1 AND u.deleted_at IS NULL AND u.status='active' AND u.role='user'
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

// Both queries use the current signed-in user. Never trust client-provided
// account, group, or pool membership, or reuse a cached authorization decision.
const poolViewerScope = ` FROM account_pool_viewers v
    JOIN users u ON u.id=v.user_id AND u.deleted_at IS NULL AND u.status='active' AND u.role='user'
    JOIN account_pools p ON p.id=v.pool_id
    LEFT JOIN groups g ON g.id=v.group_id AND g.deleted_at IS NULL `
const poolViewerFilter = ` WHERE v.user_id=$1 AND (v.group_id IS NULL OR g.id IS NOT NULL) `

func (r *userRepository) ListPoolViewScopes(ctx context.Context, userID int64) ([]service.PoolViewScope, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT v.id, p.name, COALESCE(g.name, '')`+poolViewerScope+poolViewerFilter+`ORDER BY p.name, g.name, v.id`, userID)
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

func (r *userRepository) PoolViewAccounts(ctx context.Context, userID, grantID int64) ([]service.Account, error) {
	// One snapshot checks the grant and membership. A NULL account means the
	// scope exists but is empty. No credentials, account names or proxy fields.
	rows, err := r.sql.QueryContext(ctx, `SELECT COALESCE(a.id,0), COALESCE(a.platform,''), COALESCE(a.type,''),
        COALESCE(a.status,''), COALESCE(a.schedulable,false), COALESCE(a.auto_pause_on_expired,false),
        a.expires_at, a.rate_limit_reset_at, a.overload_until, a.temp_unschedulable_until,
        (SELECT jsonb_object_agg(k, a.extra->k) FROM unnest(ARRAY[
          'codex_usage_updated_at','codex_5h_used_percent','codex_7d_used_percent',
          'codex_5h_window_minutes','codex_7d_window_minutes',
          'codex_5h_reset_at','codex_7d_reset_at','codex_5h_reset_after_seconds','codex_7d_reset_after_seconds',
          'auto_pause_5h_threshold','auto_pause_7d_threshold','auto_pause_5h_disabled','auto_pause_7d_disabled',
          'codex_credits_enabled','codex_credits_snapshot','quota_limit','quota_used',
          'quota_daily_limit','quota_daily_used','quota_daily_start','quota_daily_reset_mode','quota_daily_reset_hour',
          'quota_weekly_limit','quota_weekly_used','quota_weekly_start','quota_weekly_reset_mode','quota_weekly_reset_day',
          'quota_weekly_reset_hour','quota_reset_timezone']) AS k WHERE a.extra ? k)`+poolViewerScope+`
        LEFT JOIN accounts a ON a.extra->>'xiass_account_pool'=p.id::text AND a.deleted_at IS NULL
            AND a.parent_account_id IS NULL AND (v.group_id IS NULL OR EXISTS (
                SELECT 1 FROM account_groups ag WHERE ag.account_id=a.id AND ag.group_id=v.group_id
            ))`+poolViewerFilter+`AND v.id=$2 ORDER BY a.id`, userID, grantID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var accounts []service.Account
	for rows.Next() {
		var a service.Account
		var raw []byte
		if err := rows.Scan(&a.ID, &a.Platform, &a.Type, &a.Status, &a.Schedulable, &a.AutoPauseOnExpired,
			&a.ExpiresAt, &a.RateLimitResetAt, &a.OverloadUntil, &a.TempUnschedulableUntil, &raw); err != nil {
			return nil, err
		}
		if a.ID == 0 {
			return []service.Account{}, rows.Close()
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &a.Extra); err != nil {
				return nil, err
			}
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if accounts == nil {
		return nil, service.ErrAccountPoolNotFound
	}
	return accounts, nil
}
