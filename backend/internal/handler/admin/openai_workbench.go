package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func isWorkbenchAdmin(c *gin.Context) bool {
	return workbenchScope(c.Request.Context()) != nil
}

type workbenchScopeKey struct{}

func workbenchScope(ctx context.Context) *service.WorkbenchScope {
	s, _ := ctx.Value(workbenchScopeKey{}).(*service.WorkbenchScope)
	return s
}

func workbenchGrantID(c *gin.Context) int64 {
	if s := workbenchScope(c.Request.Context()); s != nil {
		return s.GrantID
	}
	return 0
}

func (h *OpenAIOAuthHandler) RequireWorkbenchScope(c *gin.Context) {
	deny := func() {
		middleware.AbortWithError(c, http.StatusForbidden, "WORKBENCH_SCOPE_CHANGED", "Reopen the authorized pool")
	}
	role, ok := middleware.GetUserRoleFromContext(c)
	if !ok || (role != service.RoleUser && role != service.RoleWorkbenchAdmin && role != service.RoleAdmin) {
		deny()
		return
	}
	if role == service.RoleAdmin {
		if c.Request.URL.Query().Has("pool_grant_id") {
			deny()
			return
		}
		c.Next()
		return
	}
	user, ok := middleware.GetAuthSubjectFromContext(c)
	ids := c.QueryArray("pool_grant_id")
	if !ok || user.UserID <= 0 || len(ids) != 1 || h == nil {
		deny()
		return
	}
	id, err := strconv.ParseInt(ids[0], 10, 64)
	resolver, supported := h.adminService.(service.WorkbenchScopeService)
	if err != nil || id <= 0 || !supported {
		deny()
		return
	}
	ctx := c.Request.Context()
	s, err := resolver.ResolveWorkbenchScope(ctx, user.UserID, id)
	if err != nil || s == nil || s.GrantID != id || s.PoolID <= 0 {
		deny()
		return
	}
	c.Request = c.Request.WithContext(context.WithValue(ctx, workbenchScopeKey{}, s))
	c.Next()
}

func workbenchAllowsAccount(ctx context.Context, a *service.Account) bool {
	s := workbenchScope(ctx)
	if s == nil {
		return true
	}
	if a == nil || !slices.Contains(s.AccountIDs, a.ID) || a.GetExtraString(service.AccountPoolExtraKey) != strconv.FormatInt(s.PoolID, 10) || !a.IsOpenAIOAuth() || a.IsCredentialShadow() || a.IsOpenAIOAuthCredentialCopy() {
		return false
	}
	_, team := teamChildAccountWorkflowEmail(a)
	return !team && a.Extra["xiass_team_child"] != true && (s.GroupID == nil || slices.Contains(a.GroupIDs, *s.GroupID))
}

func workbenchAllowsTask(c *gin.Context, t *batchOAuthTask, owner int64) bool {
	s := workbenchScope(c.Request.Context())
	return t != nil && t.ownerID == owner && t.grantID == workbenchGrantID(c) && (s == nil || t.TargetAccountID == 0 || slices.Contains(s.AccountIDs, t.TargetAccountID))
}

func validateWorkbenchBatch(s *service.WorkbenchScope, cfg *batchOAuthConfig) error {
	if s == nil {
		return nil
	}
	if cfg.Concurrency != 2 || cfg.Priority != 1 || (cfg.FingerprintMode != "" && cfg.FingerprintMode != "off") {
		return errors.New("use the fixed pool account settings")
	}
	if normalizeBatchOAuthBrowserMode(cfg.BrowserMode) != batchOAuthBrowserServer || cfg.PoolID == nil || *cfg.PoolID != s.PoolID || s.ProxyID == nil || *s.ProxyID <= 0 || !batchProxyEqual(s.ProxyID, cfg.ProxyID) || !s.AllowsGroups(cfg.GroupIDs) {
		return errors.New("use the authorized pool, group and bound browser proxy")
	}
	return nil
}

func requireWorkbenchSession(c *gin.Context) bool {
	if !isWorkbenchAdmin(c) {
		return requireTeamChildAdminSession(c)
	}
	if subject, ok := middleware.GetAuthSubjectFromContext(c); !ok || subject.UserID <= 0 || workbenchGrantID(c) == 0 {
		response.Unauthorized(c, "Workbench session required")
		return false
	}
	return true
}

// Do not pass the account manager's nested groups, proxy or arbitrary metadata
// through the workbench. Existing login data is represented by presence flags.
func workbenchAccount(a *dto.Account) *dto.Account {
	if a == nil {
		return nil
	}
	out := &dto.Account{ID: a.ID, Name: a.Name, Platform: a.Platform, Type: a.Type, Status: a.Status,
		Credentials: gin.H{}, CredentialsStatus: map[string]bool{}, Extra: gin.H{}}
	if email, ok := a.Credentials["email"].(string); ok {
		out.Credentials["email"] = email
	}
	for _, key := range []string{"has_xiass_openai_oauth_reauth_email", "has_xiass_openai_oauth_reauth_password_encrypted", "has_xiass_openai_oauth_reauth_totp_secret_encrypted", "has_xiass_openai_oauth_reauth_email_code_token_encrypted"} {
		out.CredentialsStatus[key] = a.CredentialsStatus[key]
	}
	if pool, ok := a.Extra[service.AccountPoolExtraKey].(string); ok {
		out.Extra[service.AccountPoolExtraKey] = pool
	}
	return out
}

func (h *OpenAIOAuthHandler) WorkbenchAccounts(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	accounts, err := h.listPrimaryOpenAIOAuthAccounts(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	items := make([]*dto.Account, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		if _, team := teamChildAccountWorkflowEmail(a); team || a.Extra["xiass_team_child"] == true {
			continue
		}
		items = append(items, workbenchAccount(dto.AccountFromServiceShallow(a)))
	}
	response.Success(c, gin.H{"items": items})
}

func (h *OpenAIOAuthHandler) WorkbenchOptions(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	s := workbenchScope(ctx)
	if s == nil {
		response.Error(c, 403, "Pool grant required")
		return
	}
	groups, err := h.adminService.GetAllGroupsByPlatform(ctx, service.PlatformOpenAI)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	groupOptions := make([]gin.H, 0, len(groups))
	for _, g := range groups {
		if g.Platform == service.PlatformOpenAI && g.IsActive() && slices.Contains(s.GroupIDs, g.ID) {
			groupOptions = append(groupOptions, gin.H{"id": g.ID, "name": g.Name, "platform": g.Platform})
		}
	}
	proxyOptions := make([]gin.H, 0, 1)
	if s.ProxyID != nil && *s.ProxyID > 0 {
		if p, e := h.adminService.GetProxy(ctx, *s.ProxyID); e == nil && p != nil && p.ID == *s.ProxyID && p.IsActive() && !p.IsExpired(time.Now()) {
			proxyOptions = append(proxyOptions, gin.H{"id": p.ID, "name": p.Name})
		}
	}
	poolOptions := []gin.H{{"id": s.PoolID, "name": s.Name, "proxy_id": s.ProxyID, "account_count": len(s.AccountIDs)}}
	response.Success(c, gin.H{"groups": groupOptions, "proxies": proxyOptions, "pools": poolOptions, "group_id": s.GroupID})
}

// Restrict destructive actions to the two lists that actually offer them.
// An account ID passed to the history query does not confer membership.
func (h *OpenAIOAuthHandler) RequireWorkbenchRecoveryAccount(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		middleware.AbortWithError(c, http.StatusBadRequest, "INVALID_ID", "Invalid account ID")
		return
	}
	ctx := c.Request.Context()
	a, err := h.adminService.GetAccount(ctx, id)
	if err == nil && a != nil && workbenchAllowsAccount(ctx, a) && a.IsOpenAIOAuth() && !a.IsCredentialShadow() && !a.IsOpenAIOAuthCredentialCopy() {
		state := h.openAIReauthorizationState(ctx, a)
		needs := openAIAccountNeedsReauthorization(a)
		if (c.Request.Method == http.MethodDelete && (needs || state.HasHistory())) ||
			(c.Request.Method == http.MethodPost && needs && !openAIReauthorizationBlocked(a, state)) {
			c.Next()
			return
		}
	}
	middleware.AbortWithError(c, http.StatusNotFound, "NOT_FOUND", "Account not available in workbench")
}
