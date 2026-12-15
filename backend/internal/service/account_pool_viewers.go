package service

import (
	"context"
	"math"
	"net/mail"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Admin-only records. The user API has its own types and never serializes a
// viewer, an Account, or an AccountPool.
type AccountPoolViewer struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	GroupID   *int64 `json:"group_id"`
	GroupName string `json:"group_name"`
}

type AccountPoolViewerService interface {
	ListPoolViewers(context.Context, int64) ([]AccountPoolViewer, error)
	GrantPoolView(context.Context, int64, int64, *int64) error
	RevokePoolView(context.Context, int64, int64) error
}

func (s *adminServiceImpl) ListPoolViewers(ctx context.Context, poolID int64) ([]AccountPoolViewer, error) {
	r, ok := s.accountRepo.(AccountPoolViewerService)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	return r.ListPoolViewers(ctx, poolID)
}

func (s *adminServiceImpl) GrantPoolView(ctx context.Context, poolID, userID int64, groupID *int64) error {
	r, ok := s.accountRepo.(AccountPoolViewerService)
	if !ok {
		return ErrAccountPoolUnavailable
	}
	if poolID <= 0 || userID <= 0 || (groupID != nil && *groupID <= 0) {
		return infraerrors.BadRequest("INVALID_POOL_VIEWER", "Invalid pool, user or group")
	}
	return r.GrantPoolView(ctx, poolID, userID, groupID)
}

func (s *adminServiceImpl) RevokePoolView(ctx context.Context, poolID, grantID int64) error {
	r, ok := s.accountRepo.(AccountPoolViewerService)
	if !ok {
		return ErrAccountPoolUnavailable
	}
	return r.RevokePoolView(ctx, poolID, grantID)
}

type PoolViewScope struct {
	ID        int64  `json:"id"` // Viewer-specific scope: pool ID for admins, grant ID for users.
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
}

// WorkbenchScope is server-only. A role alone never grants access to a pool.
type WorkbenchScope struct {
	GrantID    int64
	PoolID     int64
	Name       string
	ProxyID    *int64
	GroupID    *int64
	AccountIDs []int64
	GroupIDs   []int64
}

func (s *WorkbenchScope) AllowsGroups(ids []int64) bool {
	if s.GroupID != nil && (len(ids) != 1 || ids[0] != *s.GroupID) {
		return false
	}
	for _, id := range ids {
		if !slices.Contains(s.GroupIDs, id) {
			return false
		}
	}
	return true
}

type WorkbenchScopeService interface {
	ResolveWorkbenchScope(context.Context, int64, int64) (*WorkbenchScope, error)
}

func (s *adminServiceImpl) ResolveWorkbenchScope(ctx context.Context, userID, grantID int64) (*WorkbenchScope, error) {
	r, ok := s.accountRepo.(WorkbenchScopeService)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	return r.ResolveWorkbenchScope(ctx, userID, grantID)
}

type PoolViewWindow struct {
	Remaining   *float64   `json:"remaining"`
	ResetAt     *time.Time `json:"reset_at"`
	ResetPassed bool       `json:"reset_passed,omitempty"`
}

// PoolViewAccount is a scoped read model, never serialized to viewers.
type PoolViewAccount struct {
	Account
	ViewerIsAdmin   bool
	SlowFirstTokens bool
}

type PoolViewMember struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name,omitempty"`
	Email              string `json:"email,omitempty"`
	Status             string `json:"status"`
	QuotaPauseWindow   string `json:"quota_pause_window,omitempty"`
	Schedulable        bool   `json:"schedulable"`
	Concurrency        int    `json:"concurrency"`
	CurrentConcurrency *int   `json:"current_concurrency,omitempty"`
	SuspectedRateLimit bool   `json:"suspected_rate_limit,omitempty"`
	viewerID           int64
	viewerIsAdmin      bool
	concurrencyGroups  []int64
	Refreshable        bool           `json:"refreshable"`
	RefreshResult      string         `json:"refresh_result,omitempty"`
	FiveHour           PoolViewWindow `json:"five_hour"`
	SevenDay           PoolViewWindow `json:"seven_day"`
	WeeklyOnly         bool           `json:"weekly_only,omitempty"`
	UpdatedAt          *time.Time     `json:"updated_at"`
}

type PoolViewRepository interface {
	ListPoolViewScopes(context.Context, int64) ([]PoolViewScope, error)
	PoolViewAccounts(context.Context, int64, int64) ([]PoolViewAccount, error)
}

func (s *UserService) ListPoolViewScopes(ctx context.Context, userID int64) ([]PoolViewScope, error) {
	r, ok := s.userRepo.(PoolViewRepository)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	return r.ListPoolViewScopes(ctx, userID)
}

func (s *UserService) PoolViewMembers(ctx context.Context, userID, scopeID int64, settings OpsOpenAIAccountQuotaAutoPauseSettings) ([]PoolViewMember, error) {
	r, ok := s.userRepo.(PoolViewRepository)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	accounts, err := r.PoolViewAccounts(ctx, userID, scopeID)
	if err != nil {
		return nil, err
	}
	ctx = withOpenAIQuotaAutoPauseSettings(ctx, settings)
	now := time.Now()
	items := make([]PoolViewMember, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i].Account
		item := PoolViewMember{
			ID: a.ID, Name: a.Name, Status: poolViewStatus(ctx, a), Refreshable: a.IsOpenAIOAuth(),
			Schedulable: a.Schedulable, Concurrency: a.Concurrency,
			viewerID: userID, viewerIsAdmin: accounts[i].ViewerIsAdmin, concurrencyGroups: a.GroupIDs,
		}
		// Slow responses are a hint, not a reason to stop scheduling.
		item.SuspectedRateLimit = item.Status == "active" && accounts[i].SlowFirstTokens
		if email := a.GetExtraString("email"); email != "" {
			if addr, err := mail.ParseAddress(email); err == nil {
				item.Email = addr.Address
			}
		}
		if a.IsOpenAI() {
			if item.Status != "active" {
				item.QuotaPauseWindow = poolQuotaPauseWindow(ctx, a, now)
			}
			if t := parseExtraTime(a.Extra["codex_usage_updated_at"]); !t.IsZero() {
				item.UpdatedAt = &t
			}
			item.SevenDay = poolViewWindow(a.Extra, "7d", now)
			item.WeeklyOnly = item.UpdatedAt != nil && (item.SevenDay.Remaining != nil || item.SevenDay.ResetPassed) && poolSnapshotWeeklyOnly(a.Extra)
			if !item.WeeklyOnly {
				item.FiveHour = poolViewWindow(a.Extra, "5h", now)
			}
		}
		items = append(items, item)
	}
	return items, nil
}

type poolViewerConcurrencyCache interface {
	GetPoolViewerConcurrency(ctx context.Context, userID int64, groupIDs []int64) (map[int64]int, error)
}

// A whole-pool grant is not an admin role. Only the database-authorized admin
// may read global slots, including after a quota refresh rechecks permissions.
func (s *ConcurrencyService) PopulatePoolConcurrency(ctx context.Context, rows []PoolViewMember) {
	if len(rows) == 0 {
		return
	}
	viewerID, admin := rows[0].viewerID, rows[0].viewerIsAdmin
	ids := make([]int64, 0, len(rows))
	var groups []int64
	for i := range rows {
		rows[i].CurrentConcurrency = nil
		if rows[i].viewerID != viewerID || rows[i].viewerIsAdmin != admin {
			return
		}
		// Pausing new requests does not end requests already in flight.
		if admin {
			ids = append(ids, rows[i].ID)
		} else {
			groups = append(groups, rows[i].concurrencyGroups...)
		}
	}
	if s == nil || s.cache == nil || viewerID <= 0 {
		return
	}
	var counts map[int64]int
	var err error
	if admin {
		counts, err = s.GetAccountConcurrencyBatch(ctx, ids)
	} else {
		cache, ok := s.cache.(poolViewerConcurrencyCache)
		if !ok {
			return
		}
		readCtx, cancel := context.WithTimeout(ctx, accountLoadBatchFetchTimeout)
		defer cancel()
		counts, err = cache.GetPoolViewerConcurrency(readCtx, viewerID, groups)
	}
	if err != nil || counts == nil {
		return
	}
	for i := range rows {
		// Personal snapshots are sparse: a missing account means no own requests.
		count, found := counts[rows[i].ID]
		if found || !admin {
			rows[i].CurrentConcurrency = &count
		}
	}
}

type PoolSchedulingService interface {
	SetPoolMemberSchedulable(ctx context.Context, userID int64, role string, scopeID, accountID int64, enabled bool) error
}

func (s *adminServiceImpl) SetPoolMemberSchedulable(ctx context.Context, userID int64, role string, scopeID, accountID int64, enabled bool) error {
	if userID <= 0 || (role != RoleAdmin && role != RoleWorkbenchAdmin) {
		return infraerrors.Forbidden("POOL_SCHEDULING_FORBIDDEN", "Pool administrator required")
	}
	if scopeID <= 0 || accountID <= 0 {
		return ErrAccountPoolNotFound
	}
	return s.withAccountPoolTransaction(ctx, func(ctx context.Context, _ *adminServiceImpl, r AccountPoolRepository) error {
		current, err := r.LockPoolSchedulingTarget(ctx, userID, role, scopeID, accountID)
		if err != nil || current == enabled {
			return err
		}
		_, err = r.BulkUpdate(ctx, []int64{accountID}, AccountBulkUpdate{Schedulable: &enabled})
		return err
	})
}

func poolSnapshotWeeklyOnly(extra map[string]any) bool {
	// A missing window can be null or a zero-length placeholder whose reset
	// timestamp is the observation itself. A real 300-minute window can be idle.
	weekMinutes, _ := resolveAccountExtraNumber(extra, "codex_7d_window_minutes")
	if minutes, ok := resolveAccountExtraNumber(extra, "codex_5h_window_minutes"); ok && minutes == 0 && weekMinutes == 7*24*60 {
		for _, key := range []string{"codex_5h_used_percent", "codex_5h_reset_after_seconds"} {
			if n, valid := resolveAccountExtraNumber(extra, key); extra[key] != nil && (!valid || n != 0) {
				return false
			}
		}
		reset := parseExtraTime(extra["codex_5h_reset_at"])
		return extra["codex_5h_reset_at"] == nil || (!reset.IsZero() && !reset.After(parseExtraTime(extra["codex_usage_updated_at"])))
	}
	used, reported := extra["codex_5h_used_percent"]
	if used != nil || extra["codex_5h_window_minutes"] != nil || extra["codex_5h_reset_at"] != nil || extra["codex_5h_reset_after_seconds"] != nil {
		return false
	}
	return reported || weekMinutes == 7*24*60
}

func poolViewWindow(extra map[string]any, key string, now time.Time) PoolViewWindow {
	var window PoolViewWindow
	if reset, ok := openAICodexWindowResetAt(extra, key); ok {
		if !reset.After(now) {
			window.ResetPassed = true
			return window
		}
		window.ResetAt = &reset
	} else if openAICodexSnapshotStaleForPause(extra, now) {
		return window
	}
	// A measured zero is a full window. A missing measurement is unknown.
	if used, ok := resolveAccountExtraNumber(extra, "codex_"+key+"_used_percent"); ok && used >= 0 && !math.IsInf(used, 0) {
		remaining := math.Max(0, 100-used)
		window.Remaining = &remaining
	}
	return window
}

// Classify only unavailable accounts. An upstream limit can mask a quota
// pause, and both windows may be blocked. Weekly pauses sort last.
func poolQuotaPauseWindow(ctx context.Context, a *Account, now time.Time) string {
	short, week := resolveOpenAIQuotaAutoPauseThresholds(ctx, a)
	auto := hasPoolQuotaPolicy(a.Extra) || !accountHasUsableOpenAICredits(a)
	reached := func(window string, threshold float64) bool {
		used, ok := resolveOpenAIQuotaUtilization(a.Extra, window, now)
		return ok && (used >= 1 || (auto && threshold > 0 && used >= threshold &&
			!resolveAccountExtraBool(a.Extra, "auto_pause_"+window+"_disabled")))
	}
	if reached("7d", week) {
		return "7d"
	}
	if reached("5h", short) {
		return "5h"
	}
	return ""
}

func poolViewStatus(ctx context.Context, a *Account) string {
	switch {
	case a.Status == StatusError:
		return "error"
	case !a.IsActive():
		return "disabled"
	case a.AutoPauseOnExpired && a.ExpiresAt != nil && !time.Now().Before(*a.ExpiresAt):
		return "expired"
	case a.IsRateLimited() || a.IsOverloaded():
		return "limited"
	case !a.IsSchedulable():
		return "paused"
	}
	if pause, _ := shouldAutoPauseOpenAIAccountByQuota(ctx, a); pause {
		return "quota"
	}
	return "active"
}
