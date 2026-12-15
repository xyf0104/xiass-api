package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIOAuthHandler) StartWorkbenchOAuth(c *gin.Context) {
	owner, ok := batchOAuthAuth(c)
	if !ok {
		return
	}
	store := h.batchOAuthStore
	if store == nil || h.openaiOAuthService == nil {
		response.Error(c, 503, "OAuth unavailable")
		return
	}
	var cfg batchOAuthConfig
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF || cfg.BrowserMode != "" {
		response.BadRequest(c, "Invalid browser configuration")
		return
	}
	ctx := c.Request.Context()
	if _, err := h.validateBatchConfig(ctx, &cfg); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	id, err := newTeamChildBrowserToken()
	if err != nil {
		response.InternalError(c, "OAuth unavailable")
		return
	}
	t := &batchOAuthTask{ID: id, Mode: batchOAuthModeManual, ownerID: owner, grantID: workbenchGrantID(c), config: cfg, CreatedAt: time.Now().UTC()}
	store.mu.Lock()
	// A link waiting for its owner uses no automation slot.
	pending := 0
	for _, other := range store.tasks {
		if other.Mode != batchOAuthModeManual || other.ownerID != owner {
			continue
		}
		if !other.mu.TryLock() {
			pending++
			continue
		}
		if !other.terminal() {
			pending++
		}
		other.mu.Unlock()
	}
	if pending >= 3 || len(store.tasks) >= 1000 {
		store.mu.Unlock()
		response.Error(c, 429, "授权任务已满，请稍后重试")
		return
	}
	t.mu.Lock()
	store.tasks[id] = t
	store.mu.Unlock()
	defer t.mu.Unlock()
	if err := h.prepareOAuthSession(ctx, t); err != nil {
		h.removeWorkbenchOAuth(t)
		response.Error(c, 503, "授权会话创建失败")
		return
	}
	authURL := t.authURL
	t.authURL, t.BrowserMode = "", ""
	t.Status, t.Stage, t.Reason = "running", "callback_waiting", ""
	time.AfterFunc(time.Until(t.ExpiresAt), func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if !t.terminal() {
			t.Status = "canceled"
			h.closeWorkbenchOAuth(t)
		}
		h.removeWorkbenchOAuth(t)
	})
	response.Success(c, gin.H{"task_id": id, "expires_at": t.ExpiresAt, "auth_url": authURL})
}

func (h *OpenAIOAuthHandler) removeWorkbenchOAuth(t *batchOAuthTask) {
	s := h.batchOAuthStore
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tasks, t.ID)
}

func (h *OpenAIOAuthHandler) closeWorkbenchOAuth(t *batchOAuthTask) {
	h.openaiOAuthService.RevokeWorkflowSession(t.sessionID)
	t.sessionID, t.state = "", ""
}

func (h *OpenAIOAuthHandler) CancelWorkbenchOAuth(c *gin.Context) {
	t, ok := h.ownedBatchTask(c, batchOAuthModeManual)
	if !ok {
		return
	}
	defer t.mu.Unlock()
	if !t.terminal() {
		t.Status = "canceled"
		h.closeWorkbenchOAuth(t)
	}
	response.Success(c, gin.H{"ended": true})
}

func (h *OpenAIOAuthHandler) CompleteWorkbenchOAuth(c *gin.Context) {
	t, ok := h.ownedBatchTask(c, batchOAuthModeManual)
	if !ok {
		return
	}
	defer t.mu.Unlock()
	if t.Status == "completed" {
		response.Success(c, t)
		return
	}
	if t.terminal() || !time.Now().Before(t.ExpiresAt) {
		response.Error(c, 409, "请重新授权")
		return
	}
	var input struct {
		CallbackURL string `json:"callback_url"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "请粘贴完整的 OAuth 回调链接")
		return
	}
	code, err := validateBatchCallback(strings.TrimSpace(input.CallbackURL), t.state)
	if err != nil {
		response.BadRequest(c, "回调链接无效或与本次授权不匹配")
		return
	}
	ctx := c.Request.Context()
	cfg := t.config
	if _, err := h.validateBatchConfig(ctx, &cfg); err != nil || !batchProxyEqual(cfg.ProxyID, t.config.ProxyID) {
		response.Error(c, 409, "号池配置已变更，请重新授权")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	defer h.closeWorkbenchOAuth(t)
	defer t.markFinishedIfTerminal()
	t.Status, t.Stage, t.Reason = "failed", "failed", "oauth_exchange_failed"
	token, err := h.openaiOAuthService.ExchangeWorkflowCode(ctx, &service.OpenAIExchangeCodeInput{SessionID: t.sessionID, State: t.state, Code: code})
	if err != nil || token == nil || token.AccessToken == "" || strings.TrimSpace(token.Email) == "" {
		response.Success(c, t)
		return
	}
	t.Email = strings.ToLower(strings.TrimSpace(token.Email))
	t.Reason = "account_creation_requires_review"
	unlock, err := h.acquireBatchOAuthLock(ctx, batchOAuthLockKey("email", t.Email), 15*time.Second)
	if err != nil {
		response.Success(c, t)
		return
	}
	defer unlock()
	if cfg.PoolID != nil {
		release, err := h.acquireBatchOAuthLock(ctx, batchOAuthLockKey("pool", strconv.FormatInt(*cfg.PoolID, 10)), 15*time.Second)
		if err != nil {
			response.Success(c, t)
			return
		}
		defer release()
	}
	h.saveAuthorizedAccount(c, ctx, t, token, nil)
}
