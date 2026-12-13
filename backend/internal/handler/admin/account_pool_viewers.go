package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) poolViewers(c *gin.Context) (service.AccountPoolViewerService, int64) {
	c.Header("Cache-Control", "private, no-store")
	id, ok := accountPoolID(c)
	if !ok {
		return nil, 0
	}
	s, ok := h.adminService.(service.AccountPoolViewerService)
	if !ok {
		response.ErrorFrom(c, service.ErrAccountPoolUnavailable)
		return nil, 0
	}
	return s, id
}

func (h *AccountHandler) ListPoolViewers(c *gin.Context) {
	s, id := h.poolViewers(c)
	if s == nil {
		return
	}
	items, err := s.ListPoolViewers(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *AccountHandler) GrantPoolView(c *gin.Context) {
	s, id := h.poolViewers(c)
	if s == nil {
		return
	}
	var req struct {
		UserID  int64  `json:"user_id" binding:"required,gt=0"`
		Scope   string `json:"scope" binding:"required,oneof=pool group"`
		GroupID *int64 `json:"group_id" binding:"omitempty,gt=0"`
	}
	// Omitting a group must never silently turn a restricted grant into a pool grant.
	if err := c.ShouldBindJSON(&req); err != nil || (req.Scope == "group") != (req.GroupID != nil) {
		response.BadRequest(c, "Specify a user and an explicit pool or group scope")
		return
	}
	if err := s.GrantPoolView(c.Request.Context(), id, req.UserID, req.GroupID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"granted": true})
}

func (h *AccountHandler) RevokePoolView(c *gin.Context) {
	s, id := h.poolViewers(c)
	if s == nil {
		return
	}
	grantID, err := strconv.ParseInt(c.Param("grantID"), 10, 64)
	if err != nil || grantID <= 0 {
		response.BadRequest(c, "Invalid grant ID")
		return
	}
	if err := s.RevokePoolView(c.Request.Context(), id, grantID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"revoked": true})
}
