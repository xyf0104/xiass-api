package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayGrokSearchPreservesXIASSProxySelectionAndHeaders(t *testing.T) {
	legacy := &Proxy{ID: 1, Protocol: "http", Host: "legacy.test", Port: 8080}
	selected := &Proxy{ID: 2, Protocol: "socks5", Host: "selected.test", Port: 1080}
	for _, tc := range []struct {
		name     string
		selected *Proxy
		want     *Proxy
	}{
		{name: "selected egress", selected: selected, want: selected},
		{name: "legacy egress", want: legacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"output":[]}`)),
			}}
			account := &Account{
				ID: 7, Platform: PlatformGrok, Type: AccountTypeAPIKey,
				ProxyID: &legacy.ID, Proxy: legacy, RequestProxy: tc.selected,
				Credentials: map[string]any{
					"api_key": "test-token", "base_url": "https://grok.example.test/v1",
					"header_override_enabled": true,
					"header_overrides":        map[string]any{"X-Custom-Relay": "xiass"},
				},
			}
			svc := &GatewayService{httpUpstream: upstream, cfg: &config.Config{}}
			body, err := svc.DoGrokNativeResponsesJSON(context.Background(), account, []byte(`{"input":"search","stream":false}`))
			require.NoError(t, err)
			require.JSONEq(t, `{"output":[]}`, string(body))
			require.Equal(t, tc.want.URL(), upstream.lastProxyURL)
			require.Equal(t, "https://grok.example.test/v1/responses", upstream.lastReq.URL.String())
			require.Equal(t, "Bearer test-token", upstream.lastReq.Header.Get("Authorization"))
			relayHeader := strings.ToLower("X-Custom-Relay")
			require.Equal(t, []string{"xiass"}, upstream.lastReq.Header[relayHeader])
			require.Equal(t, xai.CLIUserAgent(xai.ResolveCLIVersion()), upstream.lastReq.UserAgent())
			require.Equal(t, xai.DefaultTextModel, gjson.GetBytes(upstream.lastBody, "model").String())
		})
	}
}

func TestGatewayGrokSearchPreservesFailoverStatuses(t *testing.T) {
	for _, status := range []int{401, 402, 403, 429, 500, 503} {
		upstream := &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(`{"error":"retry"}`)),
		}}
		svc := &GatewayService{httpUpstream: upstream, cfg: &config.Config{}}
		account := &Account{Platform: PlatformGrok, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-token"}}
		_, err := svc.DoGrokNativeResponsesJSON(context.Background(), account, []byte(`{"model":"grok-test"}`))
		var failover *UpstreamFailoverError
		require.ErrorAs(t, err, &failover)
		require.Equal(t, status, failover.StatusCode)
		require.JSONEq(t, `{"error":"retry"}`, string(failover.ResponseBody))
	}
}

func TestGroupGetSearchPricePer1kPreservesExplicitZero(t *testing.T) {
	var group *Group
	require.Nil(t, group.GetSearchPricePer1k())
	require.Nil(t, (&Group{}).GetSearchPricePer1k())
	price := 0.0
	require.Same(t, &price, (&Group{SearchPricePer1k: &price}).GetSearchPricePer1k())
}
