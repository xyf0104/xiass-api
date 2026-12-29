//go:build unit

package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	preContentHandlerCreated = `data: {"type":"response.created","response":{"id":"resp_pc","object":"response","model":"gpt-5.4","status":"in_progress","output":[]}}` + "\n\n"
	preContentHandlerSuccess = preContentHandlerCreated +
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}` + "\n\n" +
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"answer from second account"}` + "\n\n" +
		`data: {"type":"response.completed","response":{"id":"resp_pc","object":"response","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":4,"total_tokens":7}}}` + "\n\n"
)

// preContentFailoverUpstream hands each upstream request to respond, which
// gets the 1-based call number.
type preContentFailoverUpstream struct {
	service.HTTPUpstream
	mu      sync.Mutex
	hits    []int64
	respond func(call int) (*http.Response, error)
	usage   chan *service.UsageLog
}

func (u *preContentFailoverUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
	}
	u.mu.Lock()
	u.hits = append(u.hits, accountID)
	call := len(u.hits)
	u.mu.Unlock()
	return u.respond(call)
}

func (u *preContentFailoverUpstream) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.hits)
}

func preContentSSEResponse(body io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: body}
}

type preContentFailoverScenario struct {
	accounts    []service.Account
	respond     func(call int) (*http.Response, error)
	requestBody string
	path        string
}

type preContentFailoverAccountRepo struct {
	*grokCredentialHandlerRepo
}

func (r *preContentFailoverAccountRepo) ListModelAvailabilityCandidates(context.Context, *int64, []string, bool) ([]service.Account, error) {
	return r.accounts, nil
}

func preContentAccounts(count int) []service.Account {
	accounts := make([]service.Account, 0, count)
	for i := 0; i < count; i++ {
		accounts = append(accounts, service.Account{
			ID: int64(9201 + i), Name: "openai-apikey", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: i + 1,
			Credentials: map[string]any{"api_key": "sk-test", "base_url": "http://upstream.example"},
		})
	}
	return accounts
}

func serveMessagesScenario(t *testing.T, sc preContentFailoverScenario) (*httptest.ResponseRecorder, *preContentFailoverUpstream) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	groupID := int64(9101)
	repo := &preContentFailoverAccountRepo{&grokCredentialHandlerRepo{accounts: sc.accounts, missingOnGet: map[int64]bool{}}}
	upstream := &preContentFailoverUpstream{respond: sc.respond, usage: make(chan *service.UsageLog, 4)}
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: upstream.usage}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.MaxAccountSwitches = 3
	cfg.Gateway.StreamKeepaliveInterval = 1
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	gateway := service.NewOpenAIGatewayService(
		repo, usageRepo, nil, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), nil, billingCache, upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)
	cache := &concurrencyCacheMock{
		acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
		acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
	}
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(cache), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	apiKey := &service.APIKey{
		ID: 9102, GroupID: &groupID,
		User:  &service.User{ID: 9103, Status: service.StatusActive},
		Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, AllowMessagesDispatch: true},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	router.POST("/v1/messages", h.Messages)
	router.POST("/v1/chat/completions", h.ChatCompletions)

	rec := httptest.NewRecorder()
	requestBody := sc.requestBody
	if requestBody == "" {
		requestBody = `{"model":"gpt-5.4","max_tokens":32,"messages":[{"role":"user","content":"hello"}],"stream":true}`
	}
	path := sc.path
	if path == "" {
		path = "/v1/messages"
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(requestBody))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	return rec, upstream
}

func requireSingleFailoverUsage(t *testing.T, upstream *preContentFailoverUpstream) {
	t.Helper()
	require.Len(t, upstream.usage, 1)
	usage := <-upstream.usage
	require.NotEqual(t, upstream.hits[0], upstream.hits[1])
	require.Equal(t, upstream.hits[1], usage.AccountID)
	require.Equal(t, 3, usage.InputTokens)
	require.Equal(t, 4, usage.OutputTokens)
}

// The first account sends payload and then loses its HTTP/2 stream after delay.
func serveStreamReadFailover(t *testing.T, path string, accountCount int, payload string, delay time.Duration) (*httptest.ResponseRecorder, *preContentFailoverUpstream) {
	t.Helper()
	return serveMessagesScenario(t, preContentFailoverScenario{
		path:     path,
		accounts: preContentAccounts(accountCount),
		requestBody: `{"model":"gpt-5.4","messages":[{"role":"user","content":"` +
			strings.Repeat("a", 70*1024) + `"}],"stream":true}`,
		respond: func(call int) (*http.Response, error) {
			if call > 1 {
				return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
			}
			pr, pw := io.Pipe()
			go func() {
				_, _ = io.WriteString(pw, payload)
				time.Sleep(delay)
				_ = pw.CloseWithError(errors.New("stream error: stream ID 5; INTERNAL_ERROR; received from peer"))
			}()
			return preContentSSEResponse(pr), nil
		},
	})
}

func TestOpenAIChatStreamReadErrorBeforeOutputSwitchesAccount(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "keepalive only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 2, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 2, upstream.calls(), "body: %q", body)
			requireSingleFailoverUsage(t, upstream)
			require.Equal(t, delay > 0, strings.HasPrefix(body, ":\n\n"), "body: %q", body)
			require.Contains(t, body, "answer from second account")
			require.NotContains(t, body, `"error"`)
			require.Equal(t, 1, strings.Count(body, "data: [DONE]"), "body: %q", body)
		})
	}
}

func TestOpenAIMessagesStreamReadErrorBeforeContentSwitchesAccount(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "ping only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			rec, upstream := serveStreamReadFailover(t, "/v1/messages", 2, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 2, upstream.calls(), "body: %q", body)
			requireSingleFailoverUsage(t, upstream)
			require.Equal(t, delay > 0, strings.HasPrefix(body, "event: ping\n"), "body: %q", body)
			require.Equal(t, 1, strings.Count(body, "event: message_start"), "body: %q", body)
			require.Contains(t, body, "answer from second account")
			require.Contains(t, body, "event: message_stop")
			require.NotContains(t, body, "event: error")
		})
	}
}

func TestOpenAIChatStreamReadErrorExhaustedKeepsStableCode(t *testing.T) {
	for name, delay := range map[string]time.Duration{"nothing written": 0, "keepalive only": 2300 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 1, preContentHandlerCreated, delay)

			body := rec.Body.String()
			require.Equal(t, 1, upstream.calls(), "body: %q", body)
			payload := body
			if delay > 0 {
				_, after, found := strings.Cut(body, "event: error\ndata: ")
				require.True(t, found, "body: %q", body)
				payload = after
			} else {
				require.Equal(t, http.StatusBadGateway, rec.Code)
			}
			require.Equal(t, service.OpenAIUpstreamHTTP2StreamErrorCode, gjson.Get(payload, "error.code").String(), "body: %q", body)
			require.Equal(t, "Upstream HTTP/2 stream failed", gjson.Get(payload, "error.message").String())
			require.Equal(t, "upstream_error", gjson.Get(payload, "error.type").String())
		})
	}
}

func TestOpenAIStreamReadErrorAfterToolCallDoesNotSwitchAccount(t *testing.T) {
	for _, path := range []string{"/v1/messages", "/v1/chat/completions"} {
		for _, kind := range []string{"function_call", "web_search_call"} {
			payload := preContentHandlerCreated + `data: {"type":"response.output_item.added","item":{"id":"tool_1","type":"` + kind + `","name":"lookup","call_id":"call_1"}}` + "\n\n"
			rec, upstream := serveStreamReadFailover(t, path, 2, payload, 0)
			require.Equal(t, 1, upstream.calls(), "%s %s", path, kind)
			require.NotContains(t, rec.Body.String(), "answer from second account")
		}
	}
}

func TestOpenAIChatStreamReadErrorAfterOutputDoesNotSwitchAccount(t *testing.T) {
	rec, upstream := serveStreamReadFailover(t, "/v1/chat/completions", 2,
		preContentHandlerCreated+`data: {"type":"response.output_text.delta","delta":"partial"}`+"\n\n", 0)

	body := rec.Body.String()
	require.Equal(t, 1, upstream.calls(), "body: %q", body)
	require.Contains(t, body, "partial")
	require.Contains(t, body, service.OpenAIUpstreamHTTP2StreamErrorCode)
	require.NotContains(t, body, "answer from second account")
}
