//go:build unit

package handler

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiEntrypointsClassifyBodyReadErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	timeout := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	for _, entry := range []struct {
		name   string
		handle func(*gin.Context)
	}{
		{"generate", (&GatewayHandler{}).GeminiV1BetaModels},
		{"cached content", func(c *gin.Context) { readGeminiCachedContentBody(c) }},
	} {
		for _, tc := range []struct {
			name    string
			err     error
			cancel  bool
			status  int
			message string
		}{
			{"timeout", timeout, true, http.StatusRequestTimeout, "Timed out reading request body"},
			{"too large", &http.MaxBytesError{Limit: 2 << 20}, false, http.StatusRequestEntityTooLarge, "Request body too large, limit is 2MB"},
			{"client gone", io.ErrUnexpectedEOF, true, 499, ""},
			{"truncated", io.ErrUnexpectedEOF, false, http.StatusBadRequest, "Failed to read request body"},
		} {
			t.Run(entry.name+"/"+tc.name, func(t *testing.T) {
				c, rec := newGeminiCachedContentTestContext(http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", geminiCachedContentTestAPIKey(service.PlatformGemini))
				ctx, cancel := context.WithCancel(c.Request.Context())
				defer cancel()
				var reader io.Reader = iotest.ErrReader(tc.err)
				if tc.cancel {
					reader = cancelOnReadErr{err: tc.err, cancel: cancel}
				}
				c.Request = c.Request.WithContext(ctx)
				c.Request.Body = io.NopCloser(reader)
				c.Params = gin.Params{{Key: "modelAction", Value: "/gemini-2.5-pro:generateContent"}}
				entry.handle(c)
				require.Equal(t, tc.status, c.Writer.Status())
				if tc.message == "" {
					require.Empty(t, rec.Body.String())
				} else {
					require.Contains(t, rec.Body.String(), tc.message)
				}
			})
		}
	}
}

func TestGeminiV1BetaListModelsForwardsPagination(t *testing.T) {
	groupID := int64(46)
	repo := &geminiAllowlistAccountRepoStub{gatewayModelsAccountRepoStub: gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{
		groupID: {{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test"}}},
	}}}
	upstream := &geminiMixedModelsUpstream{status: http.StatusOK, body: `{"models":[]}`}
	h := &GatewayHandler{geminiCompatService: service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, nil, upstream, nil, &config.Config{}, nil)}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1beta/models?pageSize=5&pageToken=next&key=secret", strings.NewReader(""))
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformGemini}})
	h.GeminiV1BetaListModels(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotNil(t, upstream.lastReq)
	require.Equal(t, "5", upstream.lastReq.URL.Query().Get("pageSize"))
	require.Equal(t, "next", upstream.lastReq.URL.Query().Get("pageToken"))
	require.Empty(t, upstream.lastReq.URL.Query().Get("key"))
}

func TestGeminiModelEntrypointsVertexAPIKey(t *testing.T) {
	groupID := int64(47)
	repo := &geminiAllowlistAccountRepoStub{gatewayModelsAccountRepoStub: gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{
		groupID: {{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeServiceAccount, Credentials: map[string]any{"auth_mode": "apikey", "api_key": "AQ.test"}}},
	}}}
	h := &GatewayHandler{geminiCompatService: service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, nil, nil, nil, &config.Config{}, nil)}
	for _, tc := range []struct {
		name   string
		handle func(*gin.Context)
	}{
		{"list", h.GeminiV1BetaListModels},
		{"detail", h.GeminiV1BetaGetModel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1beta/models/gemini-2.5-pro", nil)
			c.Params = gin.Params{{Key: "model", Value: "gemini-2.5-pro"}}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformGemini}})
			tc.handle(c)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "models/gemini-2.5-pro")
		})
	}
}

func TestGeminiModelEntrypointsDeclaredMappings(t *testing.T) {
	groupID := int64(48)
	repo := &geminiAllowlistAccountRepoStub{gatewayModelsAccountRepoStub: gatewayModelsAccountRepoStub{byGroup: map[int64][]service.Account{
		groupID: {{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Credentials: map[string]any{
			"api_key": "test", "model_mapping": map[string]any{"gemini-custom": "gemini-2.5-pro"},
		}}},
	}}}
	h := &GatewayHandler{geminiCompatService: service.NewGeminiMessagesCompatService(repo, nil, nil, nil, nil, nil, nil, nil, &config.Config{}, nil)}
	for _, tc := range []struct {
		name, model string
		status      int
	}{
		{"list", "", http.StatusOK},
		{"mapped detail", "gemini-custom", http.StatusOK},
		{"unknown detail", "gemini-unknown", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1beta/models", nil)
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformGemini}})
			if tc.model == "" {
				h.GeminiV1BetaListModels(c)
			} else {
				c.Params = gin.Params{{Key: "model", Value: tc.model}}
				h.GeminiV1BetaGetModel(c)
			}
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			if tc.status == http.StatusOK {
				require.Contains(t, rec.Body.String(), "models/gemini-custom")
			}
		})
	}
}
