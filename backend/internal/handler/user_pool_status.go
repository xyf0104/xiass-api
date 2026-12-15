package handler

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func poolViewerID(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return 0
	}
	return subject.UserID
}

func (h *UserHandler) ListPoolViewScopes(c *gin.Context) {
	userID := poolViewerID(c)
	if userID == 0 {
		return
	}
	items, err := h.userService.ListPoolViewScopes(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *UserHandler) PoolViewMembers(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := poolViewerID(c)
		if userID == 0 {
			return
		}
		grantID, err := strconv.ParseInt(c.Param("grantID"), 10, 64)
		if err != nil || grantID <= 0 {
			response.BadRequest(c, "Invalid grant ID")
			return
		}
		ctx := c.Request.Context()
		limits := settings.GetOpenAIQuotaAutoPauseSettings(ctx)
		var items []service.PoolViewMember
		if c.Request.Method == http.MethodPost {
			items, err = h.userService.RefreshPoolViewMembers(ctx, userID, grantID, limits, h.poolQuota)
		} else {
			items, err = h.userService.PoolViewMembers(ctx, userID, grantID, limits)
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		h.poolConcurrency.PopulatePoolConcurrency(ctx, items)
		response.Success(c, gin.H{"items": items})
	}
}

func (h *UserHandler) SetPoolMemberSchedulable(c *gin.Context) {
	userID := poolViewerID(c)
	if userID == 0 {
		return
	}
	role, ok := middleware.GetUserRoleFromContext(c)
	if !ok || (role != service.RoleAdmin && role != service.RoleWorkbenchAdmin) {
		response.Forbidden(c, "Pool administrator required")
		return
	}
	scopeID, scopeErr := strconv.ParseInt(c.Param("grantID"), 10, 64)
	accountID, accountErr := strconv.ParseInt(c.Param("id"), 10, 64)
	var input struct {
		Schedulable *bool `json:"schedulable" binding:"required"`
	}
	if scopeErr != nil || scopeID <= 0 || accountErr != nil || accountID <= 0 || c.ShouldBindJSON(&input) != nil || input.Schedulable == nil {
		response.BadRequest(c, "Invalid pool, account or scheduling state")
		return
	}
	if h.poolScheduling == nil {
		response.ErrorFrom(c, service.ErrAccountPoolUnavailable)
		return
	}
	if err := h.poolScheduling.SetPoolMemberSchedulable(c.Request.Context(), userID, role, scopeID, accountID, *input.Schedulable); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"id": accountID, "schedulable": *input.Schedulable})
}
