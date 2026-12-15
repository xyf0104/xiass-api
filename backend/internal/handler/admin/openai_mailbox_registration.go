package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// The registration runner never accepts a caller-provided address, owner, Team
// seat, OAuth URL or verification code. Only the admin's mailbox session is used.
func (h *OpenAIOAuthHandler) MailboxRegistration(c *gin.Context) {
	if !requireTeamChildAdminSession(c) {
		return
	}
	c.Header("Cache-Control", "no-store")
	owner := teamChildRequestOwnerID(c)
	path := "/registrations/" + strconv.FormatInt(owner, 10)
	if c.Request.Method == http.MethodGet {
		h.teamChildMemberAutomationRequest(c, http.MethodGet, path, nil)
		return
	}
	id := c.Param("workflow_id")
	if id != "" {
		if !validTeamChildWorkflowID(id) {
			response.BadRequest(c, "注册任务 ID 无效")
			return
		}
		path += "/" + id
		if c.Request.Method == http.MethodDelete {
			h.teamChildMemberAutomationRequest(c, http.MethodDelete, path, nil)
			return
		}
	}
	var req struct {
		SessionID string `json:"session_id" binding:"required"`
		Confirmed bool   `json:"confirmed"`
	}
	if c.ShouldBindJSON(&req) != nil || (id == "" && !req.Confirmed) {
		response.BadRequest(c, "请确认当前邮箱后再注册")
		return
	}
	ctx := c.Request.Context()
	session, ok, err := h.lookupTeamMailboxSessionContext(ctx, req.SessionID, owner)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "邮箱服务暂不可用")
		return
	}
	if !ok || session.adminUserID != owner {
		response.BadRequest(c, "邮箱会话已失效，请重新打开邮箱")
		return
	}
	provider, err := h.loadTeamMailboxProviderConfig(c)
	if err != nil || session.config.baseURL == nil || session.config.baseURL.String() != provider.baseURL.String() {
		response.BadRequest(c, "邮箱配置已变更，请重新打开邮箱")
		return
	}
	email, err := validateSelectableTeamMailbox(session.email, provider)
	if err != nil || isTeamChildProtectedMemberEmail(email) {
		response.Forbidden(c, "该邮箱不可用于注册")
		return
	}
	code, err := h.findTeamChildVerificationCode(ctx, session)
	if err != nil {
		response.Error(c, http.StatusBadGateway, "暂时无法检查邮箱，请重试")
		return
	}
	if id == "" {
		// Historical mailboxes can still contain the previous login code. Only
		// keep a keyed fingerprint of it in the runner's transient job.
		payload := gin.H{"email": email, "confirmed": true}
		if code != "" {
			mac := hmac.New(sha256.New, []byte(strings.TrimSpace(os.Getenv("TEAM_CHILD_AUTOMATION_TOKEN"))))
			_, _ = mac.Write([]byte(email + ":" + code))
			payload["previous_digest"] = hex.EncodeToString(mac.Sum(nil))
		}
		h.teamChildMemberAutomationRequest(c, http.MethodPost, path, payload)
		return
	}
	if code == "" {
		response.Success(c, gin.H{"waiting": true})
		return
	}
	if !teamChildWorkflowCodePattern.MatchString(code) {
		response.BadRequest(c, "邮箱验证码格式无效")
		return
	}
	h.teamChildMemberAutomationRequest(c, http.MethodPost, path+"/email-code", gin.H{"email": email, "code": code})
}
