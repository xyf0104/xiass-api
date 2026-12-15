//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type workbenchUsers struct {
	service.UserRepository
	user service.User
}

type workbenchGrants struct {
	service.AdminService
	granted bool
}

func (g *workbenchGrants) ResolveWorkbenchScope(_ context.Context, userID, id int64) (*service.WorkbenchScope, error) {
	if !g.granted || userID != 7 || id != 25 {
		return nil, service.ErrAccountPoolNotFound
	}
	return &service.WorkbenchScope{PoolID: 5, GrantID: id}, nil
}

func (r *workbenchUsers) GetByID(_ context.Context, _ int64) (*service.User, error) {
	u := r.user
	return &u, nil
}

func (*workbenchUsers) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

func TestWorkbenchAdminRouteIsolationAndRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	users := &workbenchUsers{user: service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive, Email: "operator@example.org"}}
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "test-only", ExpireHour: 1}}
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	guard := middleware.NewAdminAuthMiddleware(auth, service.NewUserService(users, nil, nil, nil), nil, nil)
	// Stop after authorization, before any handler can make a change.
	audit := middleware.AuditLogMiddleware(func(c *gin.Context) {
		role, ok := middleware.GetUserRoleFromContext(c)
		require.True(t, ok)
		require.Equal(t, users.user.Role, role)
		c.AbortWithStatus(http.StatusNoContent)
	})
	grants := &workbenchGrants{}
	handlers := &handler.AdminHandlers{OpenAIOAuth: admin.NewOpenAIOAuthHandler(nil, grants, nil, nil)}
	RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: handlers}, guard, audit, func(c *gin.Context) { c.Next() }, nil, nil)
	token, err := auth.GenerateToken(context.Background(), &users.user)
	require.NoError(t, err)
	check := func(method, path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/admin"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, "%s %s (%s)", method, path, users.user.Role)
	}
	const workbench = "/openai/workbench/options"
	const grant = "?pool_grant_id=25"
	const registrations = "/openai/team-child/registrations"
	checkRegistrations := func(suffix string, want int) {
		t.Helper()
		check("GET", registrations+suffix, want)
		check("POST", registrations+suffix, want)
		check("POST", registrations+"/workflow/email-code"+suffix, want)
		check("DELETE", registrations+"/workflow"+suffix, want)
	}
	check("GET", workbench, 403)
	check("GET", workbench+grant, 403)
	grants.granted = true // Same login before and after a grant or revocation.
	checkRegistrations(grant, 403)
	check("GET", workbench, 403)
	check("GET", workbench+"?pool_grant_id=5", 403)
	check("GET", workbench+grant+"&pool_grant_id=26", 403)
	check("GET", "/compliance", 403)
	check("PUT", "/account-pools/5/viewers/25/add", 404)
	for _, route := range [][2]string{
		{"GET", workbench}, {"GET", "/openai/workbench/accounts"}, {"GET", "/compliance"}, {"POST", "/compliance/accept"},
		{"GET", "/openai/reauthorization/accounts"}, {"GET", "/openai/reauthorization/tasks"}, {"POST", "/openai/reauthorization/tasks"},
		{"POST", "/openai/batch-oauth/tasks"}, {"GET", "/openai/batch-oauth/tasks/abc"}, {"POST", "/openai/batch-oauth/tasks/abc/cancel"},
		{"POST", "/openai/accounts/1/reauthorization-credentials"}, {"DELETE", "/openai/workbench/accounts/1"},
		{"POST", "/openai/workbench/accounts/1/clear-error"}, {"POST", "/openai/workbench/oauth"},
	} {
		check(route[0], route[1]+grant, 204)
	}
	check("POST", "/openai/workbench/proxies/2/test", 404)
	for _, route := range [][2]string{
		{"GET", "/users"}, {"PUT", "/users/7"}, {"GET", "/groups"}, {"GET", "/account-pools"}, {"GET", "/settings"},
		{"POST", "/openai/exchange-code"}, {"POST", "/openai/batch-oauth/tasks/abc/adspower-launch"},
		{"GET", "/accounts"}, {"DELETE", "/accounts/1"}, {"POST", "/accounts/1/clear-error"}, {"GET", "/proxies"},
		{"GET", "/openai/team-child/members"}, {"GET", "/openai/manual-browser/session"}, {"POST", "/openai/refresh-token"},
		{"POST", "/openai/reauthorization/tasks/abc/adspower-launch"}, {"GET", "/subscriptions"},
	} {
		check(route[0], route[1]+grant, 403)
	}
	grants.granted = false
	check("GET", workbench+grant, 403)
	check("GET", "/openai/reauthorization/tasks"+grant, 403)
	check("POST", "/compliance/accept"+grant, 403)
	users.user.Role = service.RoleWorkbenchAdmin
	check("GET", workbench+grant, 403)
	grants.granted = true
	check("GET", workbench+grant, 204)
	checkRegistrations("", 403)
	checkRegistrations(grant, 403)
	users.user.Role = service.RoleAdmin
	checkRegistrations("", 204)
	check("GET", workbench+grant, 403)
	check("GET", workbench, 204)
	check("GET", "/accounts", 204)
	users.user.Status = "disabled"
	check("GET", workbench, 401)
}
