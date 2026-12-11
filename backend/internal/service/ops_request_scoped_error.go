package service

import (
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	OpsLocalErrorTypeKey     = "ops_local_error_type"
	OpsLocalErrorCodeKey     = "ops_local_error_code"
	OpsRequestScopedErrorKey = "ops_request_scoped_error"
)

func SetOpsLocalErrorType(c *gin.Context, errType, code string) {
	if c == nil {
		return
	}
	c.Set(OpsLocalErrorTypeKey, strings.TrimSpace(errType))
	c.Set(OpsLocalErrorCodeKey, strings.TrimSpace(code))
	c.Set(OpsRequestScopedErrorKey, false)
}

func OpsLocalErrorType(c *gin.Context) (errType, code string) {
	if c == nil {
		return "", ""
	}
	errType = c.GetString(OpsLocalErrorTypeKey)
	if errType == "" {
		return "", ""
	}
	return errType, c.GetString(OpsLocalErrorCodeKey)
}

// MarkOpsRequestScopedError excludes request-content failures from upstream attribution.
func MarkOpsRequestScopedError(c *gin.Context, errType string) {
	if c == nil {
		return
	}
	SetOpsLocalErrorType(c, errType, "")
	c.Set(OpsRequestScopedErrorKey, true)
}

func IsOpsRequestScopedError(c *gin.Context) bool {
	return c != nil && c.GetBool(OpsRequestScopedErrorKey)
}
