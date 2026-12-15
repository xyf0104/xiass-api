//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type poolViewRepoStub struct {
	service.UserRepository
	service.PoolViewRepository
	userID int64
}

type poolSchedulingStub struct {
	role                 string
	user, scope, account int64
	enabled              bool
}

func (s *poolSchedulingStub) SetPoolMemberSchedulable(_ context.Context, user int64, role string, scope, account int64, enabled bool) error {
	*s = poolSchedulingStub{role: role, user: user, scope: scope, account: account, enabled: enabled}
	if scope != 7 {
		return service.ErrAccountPoolNotFound
	}
	return nil
}

func TestUserPoolSchedulingRequiresAuthorizedRoleAndExplicitState(t *testing.T) {
	for _, tc := range []struct {
		role, path, body string
		code             int
	}{
		{"", "/7/101", `{"schedulable":false}`, 401},
		{"user", "/7/101", `{"schedulable":false,"role":"admin"}`, 403},
		{"admin", "/0/101", `{"schedulable":true}`, 400},
		{"admin", "/7/-1", `{"schedulable":false}`, 400},
		{"workbench_admin", "/7/101", `{}`, 400},
		{"workbench_admin", "/7/101", `{"schedulable":null}`, 400},
		{"workbench_admin", "/7/101", `{"schedulable":"false"}`, 400},
		{"workbench_admin", "/8/101", `{"schedulable":false}`, 404},
		{"workbench_admin", "/7/101?user_id=123", `{"schedulable":false,"role":"admin","account_id":102}`, 200},
		{"admin", "/7/101", `{"schedulable":true}`, 200},
	} {
		s := &poolSchedulingStub{}
		h := &UserHandler{poolScheduling: s}
		r := gin.New()
		r.PUT("/:grantID/:id", func(c *gin.Context) {
			if tc.role != "" {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
				c.Set(string(middleware.ContextKeyUserRole), tc.role)
			}
		}, h.SetPoolMemberSchedulable)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body)))
		require.Equal(t, tc.code, w.Code, tc.path+" "+w.Body.String())
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		switch tc.code {
		case 200:
			require.Equal(t, poolSchedulingStub{role: tc.role, user: 42, scope: 7, account: 101, enabled: tc.role == "admin"}, *s)
		case 404:
			require.Equal(t, int64(8), s.scope)
		default:
			require.Zero(t, *s)
		}
	}
}

func (s *poolViewRepoStub) PoolViewAccounts(_ context.Context, id, grant int64) ([]service.PoolViewAccount, error) {
	s.userID = id
	if grant != 4 {
		return nil, service.ErrAccountPoolNotFound
	}
	return []service.PoolViewAccount{{Account: service.Account{ID: 22, Name: "Plus 01", Status: service.StatusActive, Schedulable: true,
		Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, ErrorMessage: "private details",
		Credentials: map[string]any{"token": "secret"},
		Extra:       map[string]any{"email": "plus01@example.org", "codex_5h_used_percent": 95.0, "codex_7d_used_percent": 0, "auto_pause_5h_threshold": 0.95}}}}, nil
}

func TestUserPoolViewOnlyUsesSignedInIdentityAndPublicFields(t *testing.T) {
	repo := &poolViewRepoStub{}
	h := &UserHandler{userService: service.NewUserService(repo, nil, nil, nil)}
	r := gin.New()
	r.GET("/public/:grantID", h.PoolViewMembers(nil))
	r.GET("/mine/:grantID", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 8}) }, h.PoolViewMembers(nil))
	for path, code := range map[string]int{"/public/4": 401, "/mine/1": 404, "/mine/0": 400, "/mine/4?user_id=1&pool_id=1": 200} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, code, w.Code, w.Body.String())
		if code == 200 {
			require.Equal(t, int64(8), repo.userID)
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			require.Contains(t, w.Body.String(), `"status":"quota"`)
			require.Contains(t, w.Body.String(), `"five_hour":{"remaining":5,`)
			require.Contains(t, w.Body.String(), `"seven_day":{"remaining":100,`)
			require.Contains(t, w.Body.String(), `"name":"Plus 01"`)
			require.Contains(t, w.Body.String(), `"email":"plus01@example.org"`)
			for _, key := range []string{"private", "credentials", "secret", "proxy", "extra", "threshold"} {
				require.NotContains(t, w.Body.String(), key)
			}
		} else {
			require.NotContains(t, w.Body.String(), "plus01@example.org")
		}
	}
}

func TestPoolViewExpiredOrMissingWindowNotFull(t *testing.T) {
	s := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true,
		Extra: map[string]any{"codex_usage_updated_at": time.Now().Add(-time.Minute).Format(time.RFC3339), "codex_5h_used_percent": 98, "codex_5h_reset_after_seconds": 30}}
	repo := &windowPoolViewStub{account: s}
	items, err := service.NewUserService(repo, nil, nil, nil).PoolViewMembers(context.Background(), 1, 1, service.OpsOpenAIAccountQuotaAutoPauseSettings{DefaultThreshold5h: 0.95})
	require.NoError(t, err)
	require.Nil(t, items[0].FiveHour.Remaining)
	require.True(t, items[0].FiveHour.ResetPassed)
	require.Nil(t, items[0].SevenDay.Remaining)
	require.False(t, items[0].SevenDay.ResetPassed)
	require.Equal(t, "active", items[0].Status)
}

func TestPoolViewWeeklyOnlyAndMixedQuotaWindows(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name       string
		extra      map[string]any
		weeklyOnly bool
		status     string
	}{
		{"explicitly absent", map[string]any{"codex_5h_used_percent": nil}, true, "active"},
		{"weekly window", map[string]any{"codex_7d_window_minutes": 10080}, true, "active"},
		{"weekly threshold", map[string]any{"codex_5h_used_percent": nil, "codex_7d_used_percent": 95}, true, "quota"},
		{"missing data", nil, false, "active"},
		{"no timestamp", map[string]any{"codex_5h_used_percent": nil, "codex_usage_updated_at": nil}, false, "active"},
		{"zero length placeholder", map[string]any{"codex_5h_used_percent": 0, "codex_5h_window_minutes": 0, "codex_5h_reset_after_seconds": 0, "codex_5h_reset_at": now.Format(time.RFC3339), "codex_7d_window_minutes": 10080}, true, "active"},
		{"conflicting short reset", map[string]any{"codex_5h_used_percent": 0, "codex_5h_window_minutes": 0, "codex_5h_reset_after_seconds": 1000, "codex_7d_window_minutes": 10080}, false, "active"},
		{"elapsed short window", map[string]any{"codex_5h_used_percent": 0, "codex_5h_window_minutes": 300, "codex_5h_reset_at": now.Add(-time.Minute).Format(time.RFC3339), "codex_7d_window_minutes": 10080}, false, "active"},
		{"partial five hour", map[string]any{"codex_5h_used_percent": nil, "codex_5h_window_minutes": 300}, false, "active"},
		{"five hour used zero", map[string]any{"codex_5h_used_percent": 0, "codex_7d_window_minutes": 10080}, false, "active"},
		{"five hour reset", map[string]any{"codex_5h_used_percent": 99, "codex_5h_reset_at": now.Add(-time.Second).Format(time.RFC3339)}, false, "active"},
		{"five hour threshold", map[string]any{"codex_5h_used_percent": 95}, false, "quota"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := map[string]any{"codex_usage_updated_at": now.Format(time.RFC3339), "codex_7d_used_percent": 25}
			for k, v := range tc.extra {
				extra[k] = v
			}
			repo := &windowPoolViewStub{account: &service.Account{ID: 1, Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true, Extra: extra}}
			items, err := service.NewUserService(repo, nil, nil, nil).PoolViewMembers(context.Background(), 1, 1, service.OpsOpenAIAccountQuotaAutoPauseSettings{DefaultThreshold5h: .95, DefaultThreshold7d: .95})
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Equal(t, tc.weeklyOnly, items[0].WeeklyOnly)
			require.Equal(t, tc.status, items[0].Status)
			if tc.weeklyOnly {
				require.Nil(t, items[0].FiveHour.Remaining)
				require.NotNil(t, items[0].SevenDay.Remaining)
			}
		})
	}
}

func TestPoolViewWeeklyOnlyRemainsWeeklyAfterReset(t *testing.T) {
	now := time.Now()
	account := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Extra: map[string]any{
		"codex_usage_updated_at": now.Add(-time.Hour).Format(time.RFC3339), "codex_5h_used_percent": nil,
		"codex_7d_used_percent": 92, "codex_7d_window_minutes": 10080, "codex_7d_reset_at": now.Add(-time.Minute).Format(time.RFC3339),
	}}
	s := service.NewUserService(&windowPoolViewStub{account: account}, nil, nil, nil)
	items, err := s.PoolViewMembers(context.Background(), 1, 1, service.OpsOpenAIAccountQuotaAutoPauseSettings{})
	require.NoError(t, err)
	require.True(t, items[0].WeeklyOnly)
	require.True(t, items[0].SevenDay.ResetPassed)
	require.Nil(t, items[0].SevenDay.Remaining)
}

func TestPoolRefreshDisplaysSameIdentityForAuthorizedViewersOnly(t *testing.T) {
	repo := &poolViewRepoStub{}
	h := &UserHandler{userService: service.NewUserService(repo, nil, nil, nil), poolQuota: service.NewPoolQuotaRefresher(nil)}
	r := gin.New()
	for _, role := range []string{"", "user", "admin"} {
		r.POST("/"+role+"-refresh/:grantID", func(c *gin.Context) {
			if role != "" {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
				c.Set(string(middleware.ContextKeyUserRole), role)
			}
		}, h.PoolViewMembers(nil))
	}
	for path, want := range map[string]int{"/-refresh/4": 401, "/user-refresh/2": 404, "/user-refresh/4?user_id=1": 200, "/admin-refresh/4": 200} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		require.Equal(t, want, w.Code)
		if want == 200 {
			require.Equal(t, int64(9), repo.userID)
			require.Contains(t, w.Body.String(), `"refresh_result":"failed"`)
			require.NotContains(t, w.Body.String(), "secret")
			require.Contains(t, w.Body.String(), `"name":"Plus 01"`)
			require.Contains(t, w.Body.String(), `"email":"plus01@example.org"`)
		} else {
			require.NotContains(t, w.Body.String(), "plus01@example.org")
		}
	}
}

type personalPoolCacheStub struct {
	service.ConcurrencyCache
	viewer int64
	groups []int64
}

func (s *personalPoolCacheStub) GetPoolViewerConcurrency(_ context.Context, userID int64, groups []int64) (map[int64]int, error) {
	s.viewer, s.groups = userID, groups
	return map[int64]int{22: 2, 33: 3}, nil
}

func TestUserPoolPersonalConcurrencyOnReadAndRefresh(t *testing.T) {
	repo := &windowPoolViewStub{account: &service.Account{
		ID: 22, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive,
		Schedulable: true, Concurrency: 5, GroupIDs: []int64{17},
	}}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		cache := &personalPoolCacheStub{}
		h := &UserHandler{userService: service.NewUserService(repo, nil, nil, nil),
			poolQuota: service.NewPoolQuotaRefresher(nil), poolConcurrency: service.NewConcurrencyService(cache)}
		r := gin.New()
		r.Handle(method, "/:grantID", func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
			c.Set(string(middleware.ContextKeyUserRole), service.RoleWorkbenchAdmin)
		}, h.PoolViewMembers(nil))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/7?user_id=1&group_id=2&role=admin", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, int64(42), cache.viewer)
		require.Equal(t, []int64{17}, cache.groups)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		require.Contains(t, w.Body.String(), `"current_concurrency":2`)
		require.Contains(t, w.Body.String(), `"concurrency":5`)
		for _, hidden := range []string{`"id":33`, "viewer", "group_ids", "total_concurrency", "user_id"} {
			require.NotContains(t, w.Body.String(), hidden)
		}
	}
}

type windowPoolViewStub struct {
	service.UserRepository
	service.PoolViewRepository
	account *service.Account
}

func (s *windowPoolViewStub) PoolViewAccounts(context.Context, int64, int64) ([]service.PoolViewAccount, error) {
	return []service.PoolViewAccount{{Account: *s.account}}, nil
}
