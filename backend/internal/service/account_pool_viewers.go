package service

import (
	"context"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// Admin-only records. The user API has its own types and never serializes a
// viewer, an Account, or an AccountPool.
type AccountPoolViewer struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Email     string `json:"email"`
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
	ID        int64  `json:"id"` // Grant ID, not the underlying pool or group ID.
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
}

type PoolViewWindow struct {
	Remaining *float64   `json:"remaining"`
	ResetAt   *time.Time `json:"reset_at"`
}

type PoolViewMember struct {
	ID         int64          `json:"id"`
	Status     string         `json:"status"`
	FiveHour   PoolViewWindow `json:"five_hour"`
	SevenDay   PoolViewWindow `json:"seven_day"`
	WeeklyOnly bool           `json:"weekly_only,omitempty"`
	UpdatedAt  *time.Time     `json:"updated_at"`
}

type PoolViewRepository interface {
	ListPoolViewScopes(context.Context, int64) ([]PoolViewScope, error)
	PoolViewAccounts(context.Context, int64, int64) ([]Account, error)
}

func (s *UserService) ListPoolViewScopes(ctx context.Context, userID int64) ([]PoolViewScope, error) {
	r, ok := s.userRepo.(PoolViewRepository)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	return r.ListPoolViewScopes(ctx, userID)
}

func (s *UserService) PoolViewMembers(ctx context.Context, userID, grantID int64, settings OpsOpenAIAccountQuotaAutoPauseSettings) ([]PoolViewMember, error) {
	r, ok := s.userRepo.(PoolViewRepository)
	if !ok {
		return nil, ErrAccountPoolUnavailable
	}
	accounts, err := r.PoolViewAccounts(ctx, userID, grantID)
	if err != nil {
		return nil, err
	}
	ctx = withOpenAIQuotaAutoPauseSettings(ctx, settings)
	now := time.Now()
	items := make([]PoolViewMember, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		item := PoolViewMember{ID: a.ID, Status: poolViewStatus(ctx, a)}
		if a.IsOpenAI() {
			if t := parseExtraTime(a.Extra["codex_usage_updated_at"]); !t.IsZero() {
				item.UpdatedAt = &t
			}
			item.FiveHour = poolViewWindow(a.Extra, "5h", now)
			item.SevenDay = poolViewWindow(a.Extra, "7d", now)
			item.WeeklyOnly = item.UpdatedAt != nil && item.SevenDay.Remaining != nil && poolSnapshotWeeklyOnly(a.Extra)
		}
		items = append(items, item)
	}
	return items, nil
}

func poolSnapshotWeeklyOnly(extra map[string]any) bool {
	// Normalized snapshots explicitly clear absent windows. Do not infer absence
	// from an expired measurement, a zero percentage, or a pause setting.
	used, reported := extra["codex_5h_used_percent"]
	if used != nil || extra["codex_5h_window_minutes"] != nil || extra["codex_5h_reset_at"] != nil || extra["codex_5h_reset_after_seconds"] != nil {
		return false
	}
	weekMinutes, _ := resolveAccountExtraNumber(extra, "codex_7d_window_minutes")
	return reported || weekMinutes == 7*24*60
}

func poolViewWindow(extra map[string]any, key string, now time.Time) PoolViewWindow {
	var window PoolViewWindow
	if reset, ok := openAICodexWindowResetAt(extra, key); ok {
		if !reset.After(now) {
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
