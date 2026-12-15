package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type workbenchAdminStub struct {
	*stubAdminService
	service.AccountPoolService
	revoked bool
}

func (s *workbenchAdminStub) ResolveWorkbenchScope(_ context.Context, userID, grantID int64) (*service.WorkbenchScope, error) {
	if userID != 7 || grantID != 8 || s.revoked {
		return nil, service.ErrAccountPoolNotFound
	}
	proxy := int64(3)
	return &service.WorkbenchScope{GrantID: 8, PoolID: 3, Name: "sample-pool", ProxyID: &proxy, AccountIDs: []int64{1}, GroupIDs: []int64{1}}, nil
}

func TestWorkbenchAdminProjections(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &workbenchAdminStub{stubAdminService: newStubAdminService()}
	svc.groups = []service.Group{
		{ID: 1, Name: "available-group", Platform: service.PlatformOpenAI, Status: service.StatusActive},
		{ID: 2, Name: "excluded-group", Platform: service.PlatformAnthropic, Status: service.StatusActive},
	}
	svc.proxies = []service.Proxy{
		{ID: 3, Name: "available-proxy", Status: service.StatusActive, Host: "internal.invalid", Username: "private-name", Password: "private-password"},
		{ID: 4, Name: "excluded-proxy", Status: "disabled"},
	}
	svc.accounts = []service.Account{
		{ID: 1, Name: "available-account", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusError, ErrorMessage: "401 private-error",
			Credentials: map[string]any{"email": "sample@example.org", "access_token": "private-token", "unrelated": "private-value"},
			Extra:       map[string]any{service.AccountPoolExtraKey: "3", "unrelated": "private-extra"}, Proxy: &svc.proxies[0]},
		{ID: 2, Name: "excluded-key", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey},
		{ID: 3, Name: "excluded-other", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth},
		{ID: 4, Name: "excluded-pool", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Extra: map[string]any{service.AccountPoolExtraKey: "4"}},
	}
	h := NewOpenAIOAuthHandler(nil, svc, nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleUser)
	})
	r.Use(h.RequireWorkbenchScope)
	r.GET("/options", h.WorkbenchOptions)
	r.GET("/library", h.WorkbenchAccounts)
	r.GET("/history", h.ListOpenAIReauthorizationAccounts)
	for _, path := range []string{"/options", "/library", "/history"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?pool_grant_id=8", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		body := w.Body.String()
		for _, excluded := range []string{"private-", "excluded-", "internal.invalid", "12345678"} {
			require.NotContains(t, body, excluded)
		}
		if path == "/options" {
			require.Contains(t, body, "available-group")
			require.Contains(t, body, "available-proxy")
			require.Contains(t, body, "sample-pool")
		} else {
			require.Contains(t, body, "sample@example.org")
			require.Contains(t, body, `"xiass_account_pool":"3"`)
		}
	}
	for _, query := range []string{"", "?pool_grant_id=3", "?pool_grant_id=8"} {
		svc.revoked = query == "?pool_grant_id=8"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/library"+query, nil))
		require.Equal(t, 403, w.Code)
	}
}

func TestWorkbenchBoundConfiguration(t *testing.T) {
	pool, group, proxy, other := int64(1), int64(2), int64(3), int64(4)
	s := &service.WorkbenchScope{GrantID: 5, PoolID: pool, GroupID: &group, GroupIDs: []int64{group}, ProxyID: &proxy}
	s.AccountIDs = []int64{9}
	ctx := context.WithValue(context.Background(), workbenchScopeKey{}, s)
	shared := &service.Account{ID: 9, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Extra: map[string]any{service.AccountPoolExtraKey: "1"}, GroupIDs: []int64{other, group}}
	require.True(t, workbenchAllowsAccount(ctx, shared))
	shared.GroupIDs = []int64{other}
	require.False(t, workbenchAllowsAccount(ctx, shared))
	cfg := batchOAuthConfig{PoolID: &pool, GroupIDs: []int64{group}, ProxyID: &proxy, BrowserMode: "server", Concurrency: 2, Priority: 1, FingerprintMode: "off"}
	require.NoError(t, validateWorkbenchBatch(s, &cfg))
	for _, change := range []func(*batchOAuthConfig){
		func(c *batchOAuthConfig) { c.ProxyID = nil }, func(c *batchOAuthConfig) { c.PoolID = &other },
		func(c *batchOAuthConfig) { c.ProxyID = &other }, func(c *batchOAuthConfig) { c.GroupIDs = nil },
		func(c *batchOAuthConfig) { c.GroupIDs = []int64{group, other} }, func(c *batchOAuthConfig) { c.BrowserMode = "adspower" },
		func(c *batchOAuthConfig) { c.Concurrency = 3 }, func(c *batchOAuthConfig) { c.Priority = 0 },
		func(c *batchOAuthConfig) { c.FingerprintMode = "full" },
	} {
		bad := cfg
		change(&bad)
		require.Error(t, validateWorkbenchBatch(s, &bad))
		require.NoError(t, validateWorkbenchBatch(nil, &bad))
	}
	s.ProxyID = nil
	cfg.ProxyID = nil
	require.Error(t, validateWorkbenchBatch(s, &cfg))
}

func TestWorkbenchAdminRecoveryScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newStubAdminService()
	h := NewOpenAIOAuthHandler(nil, svc, nil, nil)
	r := gin.New()
	allowed := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	r.DELETE("/:id", h.RequireWorkbenchRecoveryAccount, allowed)
	r.POST("/:id", h.RequireWorkbenchRecoveryAccount, allowed)
	for _, tc := range []struct {
		platform, kind, reason string
		remove, clear          int
	}{
		{service.PlatformOpenAI, service.AccountTypeOAuth, "401 unauthorized", 204, 204},
		{service.PlatformOpenAI, service.AccountTypeOAuth, "401 account disabled", 204, 404},
		{service.PlatformOpenAI, service.AccountTypeOAuth, "other error", 404, 404},
		{service.PlatformOpenAI, service.AccountTypeAPIKey, "401 unauthorized", 404, 404},
		{service.PlatformAnthropic, service.AccountTypeOAuth, "401 unauthorized", 404, 404},
	} {
		svc.getAccountResult = &service.Account{ID: 1, Type: tc.kind, Platform: tc.platform, Status: service.StatusError, ErrorMessage: tc.reason}
		for method, expected := range map[string]int{"POST": tc.clear, "DELETE": tc.remove} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(method, "/1?account_ids=1", nil))
			require.Equal(t, expected, w.Code, "%s %+v", method, tc)
		}
	}
}
