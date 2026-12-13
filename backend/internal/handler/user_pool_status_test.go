//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func (s *poolViewRepoStub) PoolViewAccounts(_ context.Context, id, grant int64) ([]service.Account, error) {
	s.userID = id
	if grant != 4 {
		return nil, service.ErrAccountPoolNotFound
	}
	return []service.Account{{ID: 22, Name: "hidden@example.org", Status: service.StatusActive, Schedulable: true,
		Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, ErrorMessage: "private details",
		Credentials: map[string]any{"token": "secret"},
		Extra:       map[string]any{"codex_5h_used_percent": 95.0, "codex_7d_used_percent": 0, "auto_pause_5h_threshold": 0.95}}}, nil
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
			for _, key := range []string{"hidden", "private", "credentials", "secret", "proxy", "extra", "threshold", "email"} {
				require.NotContains(t, w.Body.String(), key)
			}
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
	require.Nil(t, items[0].SevenDay.Remaining)
	require.Equal(t, "active", items[0].Status)
}

type windowPoolViewStub struct {
	service.UserRepository
	service.PoolViewRepository
	account *service.Account
}

func (s *windowPoolViewStub) PoolViewAccounts(context.Context, int64, int64) ([]service.Account, error) {
	return []service.Account{*s.account}, nil
}
