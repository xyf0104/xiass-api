package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpsErrorLoggerMiddleware_RequestScopedGoogleErrorPreservesDiagnostics(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 1)
	gin.SetMode(gin.TestMode)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	router.POST("/v1beta/cachedContents", func(c *gin.Context) {
		service.SetOpsUpstreamError(c, http.StatusBadRequest, "Invalid cache resource state", "upstream detail")
		c.Set(service.OpsUpstreamErrorsKey, []*service.OpsUpstreamErrorEvent{{
			Platform: service.PlatformGemini, AccountID: 173, UpstreamStatusCode: http.StatusBadRequest,
			Kind: "http_error", Message: "Invalid cache resource state",
		}})
		service.MarkOpsRequestScopedError(c, "permission_error")
		c.Data(http.StatusForbidden, "application/json", []byte(service.GeminiCachedContentNotFoundResponse))
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1beta/cachedContents", nil))

	require.Equal(t, int64(1), OpsErrorLogQueueLength())
	entry := (<-opsErrorLogQueue).entry
	require.Equal(t, http.StatusForbidden, entry.StatusCode)
	require.Equal(t, "permission_error", entry.ErrorType)
	require.Equal(t, "request", entry.ErrorPhase)
	require.Equal(t, "client", entry.ErrorOwner)
	require.Equal(t, "client_request", entry.ErrorSource)
	require.False(t, entry.IsBusinessLimited)
	require.NotNil(t, entry.UpstreamStatusCode)
	require.Equal(t, http.StatusBadRequest, *entry.UpstreamStatusCode)
	require.NotNil(t, entry.UpstreamErrorDetail)
	require.Equal(t, "upstream detail", *entry.UpstreamErrorDetail)
	require.NotNil(t, entry.UpstreamErrorsJSON)
	events, err := service.ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, int64(173), events[0].AccountID)
	require.Equal(t, http.StatusBadRequest, events[0].UpstreamStatusCode)
}

func TestOpsErrorLoggerMiddleware_LocalGoogleErrorMetadata(t *testing.T) {
	setupOpsErrorLogTestQueue(t, 1)
	gin.SetMode(gin.TestMode)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(OpsErrorLoggerMiddleware(ops))
	router.POST("/v1beta/cachedContents", func(c *gin.Context) {
		service.SetOpsLocalErrorType(c, "billing_error", "INSUFFICIENT_BALANCE")
		c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
			"code": http.StatusForbidden, "message": "Insufficient balance", "status": "PERMISSION_DENIED",
		}})
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/v1beta/cachedContents", nil))

	require.Equal(t, int64(1), OpsErrorLogQueueLength())
	entry := (<-opsErrorLogQueue).entry
	require.Equal(t, "billing_error", entry.ErrorType)
	require.Equal(t, "request", entry.ErrorPhase)
	require.Equal(t, "client", entry.ErrorOwner)
	require.True(t, entry.IsBusinessLimited)
}

func TestOpsLocalErrorMetadataClearsRequestScopedAttribution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	service.SetOpsUpstreamError(c, http.StatusBadRequest, "upstream rejected", "")
	service.MarkOpsRequestScopedError(c, "permission_error")
	require.True(t, service.IsOpsRequestScopedError(c))
	phase, _, owner, source := classifyOpsErrorLog(c, "permission_error", "cache missing", "", http.StatusForbidden)
	require.Equal(t, "request", phase)
	require.Equal(t, "client", owner)
	require.Equal(t, "client_request", source)

	service.SetOpsLocalErrorType(c, "", "")
	require.False(t, service.IsOpsRequestScopedError(c))
	errType, code := service.OpsLocalErrorType(c)
	require.Empty(t, errType)
	require.Empty(t, code)
	phase, _, owner, source = classifyOpsErrorLog(c, "permission_error", "cache missing", "", http.StatusForbidden)
	require.Equal(t, "upstream", phase)
	require.Equal(t, "provider", owner)
	require.Equal(t, "upstream_http", source)

	service.SetOpsLocalErrorType(nil, "api_error", "")
	service.MarkOpsRequestScopedError(nil, "permission_error")
	require.False(t, service.IsOpsRequestScopedError(nil))
	errType, code = service.OpsLocalErrorType(nil)
	require.Empty(t, errType)
	require.Empty(t, code)
}
