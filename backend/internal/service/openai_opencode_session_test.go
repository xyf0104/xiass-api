package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newOpenCodeSessionTestContext(t *testing.T, value string) *gin.Context {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	if value != "" {
		c.Request.Header.Set(openCodeSessionHeader, value)
	}
	return c
}

func openCodeSessionTestService() *OpenAIGatewayService {
	return &OpenAIGatewayService{cfg: &config.Config{
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false},
		},
	}}
}

func openCodeSessionTestAccount(baseURL string) *Account {
	return &Account{
		ID:       1,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url":                   baseURL,
			credKeyHeaderOverrideEnabled: true,
			credKeyHeaderOverrides:       map[string]any{"x-opencode-session": "fixed-account-value"},
		},
	}
}

func requireSingleOpenCodeSessionHeader(t *testing.T, headers http.Header, want string) {
	t.Helper()
	count := 0
	for key, values := range headers {
		if strings.EqualFold(key, openCodeSessionHeader) {
			count += len(values)
			require.Equal(t, []string{want}, values)
		}
	}
	require.Equal(t, 1, count)
}

func TestApplyOpenCodeSessionHeaderTrustBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name      string
		account   *Account
		targetURL string
		incoming  string
		want      string
	}{
		{
			name:      "official origin",
			account:   openCodeSessionTestAccount("https://opencode.ai/zen/v1"),
			targetURL: "https://opencode.ai/zen/v1/chat/completions",
			incoming:  " conversation-123 ",
			want:      "conversation-123",
		},
		{
			name:      "official origin with explicit TLS port",
			account:   openCodeSessionTestAccount("https://opencode.ai:443/zen/v1"),
			targetURL: "https://opencode.ai:443/zen/v1/responses",
			incoming:  "conversation-123",
			want:      "conversation-123",
		},
		{
			name:      "lookalike origin",
			account:   openCodeSessionTestAccount("https://opencode.ai.evil.example/v1"),
			targetURL: "https://opencode.ai.evil.example/v1/responses",
			incoming:  "conversation-123",
		},
		{
			name:      "suffix lookalike origin",
			account:   openCodeSessionTestAccount("https://notopencode.ai/v1"),
			targetURL: "https://notopencode.ai/v1/responses",
			incoming:  "conversation-123",
		},
		{
			name:      "subdomain is not implicitly trusted",
			account:   openCodeSessionTestAccount("https://api.opencode.ai/v1"),
			targetURL: "https://api.opencode.ai/v1/responses",
			incoming:  "conversation-123",
		},
		{
			name:      "insecure official origin",
			account:   openCodeSessionTestAccount("http://opencode.ai/zen/v1"),
			targetURL: "http://opencode.ai/zen/v1/responses",
			incoming:  "conversation-123",
		},
		{
			name:      "missing caller value",
			account:   openCodeSessionTestAccount("https://opencode.ai/zen/v1"),
			targetURL: "https://opencode.ai/zen/v1/responses",
		},
		{
			name:      "oauth account",
			account:   &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth},
			targetURL: "https://opencode.ai/zen/v1/responses",
			incoming:  "conversation-123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := make(http.Header)
			applyOpenCodeSessionHeader(newOpenCodeSessionTestContext(t, tt.incoming), tt.account, tt.targetURL, headers)
			require.Equal(t, tt.want, headers.Get(openCodeSessionHeader))
		})
	}
}

func TestApplyOpenCodeSessionHeaderReplacesEveryOverrideCasing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	headers := http.Header{
		"x-opencode-session": {"fixed-lower"},
		"X-Opencode-Session": {"fixed-canonical"},
		"X-OpenCode-Session": {"fixed-wire"},
	}
	applyOpenCodeSessionHeader(
		newOpenCodeSessionTestContext(t, "conversation-override"),
		openCodeSessionTestAccount("https://opencode.ai/zen/v1"),
		"https://opencode.ai/zen/v1/responses",
		headers,
	)
	requireSingleOpenCodeSessionHeader(t, headers, "conversation-override")
}

func TestOpenCodeSessionForwardedByResponsesBuildersAfterAccountOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := openCodeSessionTestService()
	account := openCodeSessionTestAccount("https://opencode.ai/zen/v1")
	body := []byte(`{"model":"gpt-5","input":"hello"}`)

	tests := []struct {
		name  string
		build func(*gin.Context) (*http.Request, error)
	}{
		{
			name: "normal responses",
			build: func(c *gin.Context) (*http.Request, error) {
				return svc.buildUpstreamRequest(context.Background(), c, account, body, "token", false, "", false)
			},
		},
		{
			name: "passthrough responses",
			build: func(c *gin.Context) (*http.Request, error) {
				return svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "token")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newOpenCodeSessionTestContext(t, "conversation-456")
			req, err := tt.build(c)
			require.NoError(t, err)
			requireSingleOpenCodeSessionHeader(t, req.Header, "conversation-456")
		})
	}
}

func TestOpenCodeSessionMissingCallerValueKeepsExistingOverrideBehavior(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := openCodeSessionTestService()
	account := openCodeSessionTestAccount("https://opencode.ai/zen/v1")
	c := newOpenCodeSessionTestContext(t, "")

	req, err := svc.buildUpstreamRequest(
		context.Background(), c, account,
		[]byte(`{"model":"gpt-5","input":"hello"}`), "token", false, "", false,
	)
	require.NoError(t, err)
	require.Equal(t, "fixed-account-value", getHeaderRaw(req.Header, "x-opencode-session"))
}

type openCodeSessionHTTPUpstream struct {
	request *http.Request
}

func (u *openCodeSessionHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.request = req
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{}`)),
	}, nil
}

func (u *openCodeSessionHTTPUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxyURL, accountID, concurrency)
}

func TestOpenCodeSessionForwardedByRawChatCompletionsAfterAccountOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &openCodeSessionHTTPUpstream{}
	svc := openCodeSessionTestService()
	svc.httpUpstream = upstream
	account := openCodeSessionTestAccount("https://opencode.ai/zen/v1")
	c := newOpenCodeSessionTestContext(t, "conversation-789")

	resp, err := svc.sendCCUpstreamRequest(
		context.Background(), c, account,
		"https://opencode.ai/zen/v1/chat/completions", []byte(`{"model":"gpt-5"}`),
		false, "token", "", "",
	)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.NotNil(t, upstream.request)
	requireSingleOpenCodeSessionHeader(t, upstream.request.Header, "conversation-789")
}

func TestOpenCodeSessionIsNotForwardedToOtherUpstreams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"model":"gpt-5","input":"hello"}`)

	for _, baseURL := range []string{
		"https://api.openai.com/v1",
		"https://opencode.ai.evil.example/v1",
		"https://api.opencode.ai/v1",
	} {
		t.Run(baseURL, func(t *testing.T) {
			svc := openCodeSessionTestService()
			account := &Account{
				ID:          1,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Credentials: map[string]any{"base_url": baseURL},
			}
			c := newOpenCodeSessionTestContext(t, "private-conversation")

			t.Run("normal responses", func(t *testing.T) {
				req, err := svc.buildUpstreamRequest(context.Background(), c, account, body, "token", false, "", false)
				require.NoError(t, err)
				require.Empty(t, req.Header.Get(openCodeSessionHeader))
			})
			t.Run("passthrough responses", func(t *testing.T) {
				req, err := svc.buildUpstreamRequestOpenAIPassthrough(context.Background(), c, account, body, "token")
				require.NoError(t, err)
				require.Empty(t, req.Header.Get(openCodeSessionHeader))
			})
			t.Run("raw chat completions", func(t *testing.T) {
				upstream := &openCodeSessionHTTPUpstream{}
				svc.httpUpstream = upstream
				targetURL, err := svc.openAIChatCompletionsTargetURL(account)
				require.NoError(t, err)
				resp, err := svc.sendCCUpstreamRequest(
					context.Background(), c, account, targetURL,
					[]byte(`{"model":"gpt-5"}`), false, "token", "", "",
				)
				require.NoError(t, err)
				require.NoError(t, resp.Body.Close())
				require.NotNil(t, upstream.request)
				require.Empty(t, upstream.request.Header.Get(openCodeSessionHeader))
			})
		})
	}
}

func TestNormalizeOpenCodeUserAgentVersion(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "valid semver", input: "1.19.6", want: "1.19.6"},
		{name: "trims surrounding spaces", input: "  1.19.6  ", want: "1.19.6"},
		{name: "rejects two segments", input: "1.19", want: ""},
		{name: "rejects four segments", input: "1.19.6.1", want: ""},
		{name: "rejects prefixed value", input: "opencode/1.19.6", want: ""},
		{name: "rejects non-numeric", input: "latest", want: ""},
		{name: "rejects empty", input: "   ", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, NormalizeOpenCodeUserAgentVersion(tt.input))
		})
	}
}

func TestResolveOpenCodeUserAgentVersion(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		want     string
	}{
		{name: "env override wins", envValue: "1.20.0", want: "1.20.0"},
		{name: "invalid env falls back to default", envValue: "not-a-version", want: defaultOpenCodeUserAgentVersion},
		{name: "empty env falls back to default", envValue: "", want: defaultOpenCodeUserAgentVersion},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, resolveOpenCodeUserAgentVersion(tt.envValue))
		})
	}
}

func TestDefaultOpenCodeUpstreamUserAgentMatchesClientFormat(t *testing.T) {
	// 上游按 opencode/<version> 识别客户端；无论默认值还是环境变量覆盖，
	// 出站 UA 都必须保持该格式。
	require.Regexp(t, `^opencode/\d+\.\d+\.\d+$`, openCodeUpstreamUserAgent)
	require.Regexp(t, `^\d+\.\d+\.\d+$`, defaultOpenCodeUserAgentVersion)
}

func TestOpenCodeSessionHintBodyKeepsSupplementaryPlaneRunes(t *testing.T) {
	for _, sessionID := range []string{
		"sess\U000f0001",
		"tag\U000e0041z",
		"flag-\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F",
		`quote"back\slash<&>`,
	} {
		t.Run(sessionID, func(t *testing.T) {
			hint := openCodeSessionHintBody(sessionID)
			require.True(t, json.Valid(hint), "hint must be valid JSON: %s", hint)
			require.Equal(t, sessionID, openCodeSessionIDFromPayload(hint))
		})
	}
	require.Nil(t, openCodeSessionHintBody("   "))
}
