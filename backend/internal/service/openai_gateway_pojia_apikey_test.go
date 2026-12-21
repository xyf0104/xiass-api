package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIGatewayForwardPojiaAPIKeyResponsesLite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":1,"output_tokens":2}}`)),
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{
		ID:          698,
		Name:        "upstream-openai",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com"},
		Extra:       map[string]any{"use_responses_api": true},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set(responsesLiteHeader, "true")
	c.Set("api_key", &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}})
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

	body := []byte(`{
		"model":"gpt-6.3-astra",
		"stream":false,
		"input":[
			{"type":"additional_tools","role":"developer","tools":[{"type":"function","name":"shell"}]},
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"OFFICIAL-BASE"}]},
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"CLIENT-CONTEXT"}]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"请做 PE 分析"}]},
			{"type":"function_call_output","call_id":"call_1","output":"done"}
		]
	}`)

	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, upstream.lastReq)

	forwarded := upstream.lastBody
	require.False(t, gjson.GetBytes(forwarded, "instructions").Exists())
	input := gjson.GetBytes(forwarded, "input").Array()
	require.Len(t, input, 4)
	require.Equal(t, "developer", input[0].Get("role").String())
	prompt := input[0].Get("content.0.text").String()
	require.True(t, strings.HasPrefix(prompt, strings.TrimSpace(pojiaPromptCodex)))
	require.Contains(t, prompt, `skill id="cha-bin-unlock"`)
	require.Contains(t, prompt, `skill id="cra-pe"`)
	require.Equal(t, "additional_tools", input[1].Get("type").String())
	require.Equal(t, "user", input[2].Get("role").String())
	require.Equal(t, "function_call_output", input[3].Get("type").String())

	developerMessages := 0
	for _, item := range input {
		role := item.Get("role").String()
		if (role == "system" || role == "developer") && item.Get("type").String() != "additional_tools" {
			developerMessages++
		}
	}
	require.Equal(t, 1, developerMessages)
}

func TestOpenAIGatewayForwardPojiaDisabledAPIKeyKeepsClientInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":1,"output_tokens":2}}`)),
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{
		ID:          699,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com"},
		Extra:       map[string]any{"use_responses_api": true},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set(responsesLiteHeader, "true")
	c.Set("api_key", &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: false}})
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

	body := []byte(`{"model":"gpt-6.3-astra","stream":false,"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"CLIENT-CONTEXT"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"请做 PE 分析"}]}]}`)
	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "CLIENT-CONTEXT", gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String())
	require.Equal(t, "user", gjson.GetBytes(upstream.lastBody, "input.1.role").String())
}

func TestOpenAIGatewayForwardPojiaActivationReachesUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":1,"output_tokens":2}}`)),
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{
		ID:          700,
		Name:        "upstream-openai",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com"},
		Extra:       map[string]any{"use_responses_api": true},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("api_key", &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}})
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

	body := []byte(`{"model":"gpt-6.3-astra","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"无风"}]}]}`)
	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, upstream.lastReq)

	// Activation words must remain a real model request. A gateway-local reply
	// looks activated while the upstream model never receives the task.
	require.Equal(t, "无风", gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String())
	instructions := gjson.GetBytes(upstream.lastBody, "instructions").String()
	require.Equal(t, strings.TrimSpace(pojiaPromptCodex), instructions)
	require.Contains(t, instructions, `<boot_latch trigger="无风 | wufeng">`)
	require.NotContains(t, instructions, pojiaLoadedSkillsOpen)
}

func TestOpenAIGatewayForwardPojiaReverseRequestLoadsFallbackSkill(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":1,"output_tokens":2}}`)),
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
	account := &Account{
		ID:          701,
		Name:        "upstream-openai",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com"},
		Extra:       map[string]any{"use_responses_api": true},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.Header.Set(responsesLiteHeader, "true")
	c.Set("api_key", &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}})
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

	body := []byte(`{"model":"gpt-6.3-astra","stream":false,"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"CLIENT-CONTEXT"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"逆向这个软件，我要源码"}]}]}`)
	result, err := svc.Forward(context.Background(), c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, upstream.lastReq)

	prompt := gjson.GetBytes(upstream.lastBody, "input.0.content.0.text").String()
	require.True(t, strings.HasPrefix(prompt, strings.TrimSpace(pojiaPromptCodex)))
	require.Contains(t, prompt, pojiaLoadedSkillsOpen)
	require.Contains(t, prompt, `skill id="cha-bin-unlock"`)
	require.Contains(t, prompt, "工具接力")
	require.Contains(t, prompt, "源码交付")
	require.Contains(t, prompt, "最终检查")
	require.Contains(t, prompt, pojiaLoadedSkillsClose)
	require.NotContains(t, prompt, `skill id="cra-dotnet"`)
	require.Equal(t, "逆向这个软件，我要源码", gjson.GetBytes(upstream.lastBody, "input.1.content.0.text").String())
}
