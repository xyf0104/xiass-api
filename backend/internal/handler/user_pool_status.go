package handler

import (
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
		items, err := h.userService.PoolViewMembers(ctx, userID, grantID, settings.GetOpenAIQuotaAutoPauseSettings(ctx))
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{"items": items})
	}
}
