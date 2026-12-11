//go:build unit

package service

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAntigravityRetryLoop_EndpointRetryAfter(t *testing.T) {
	prodURL, dailyURL := withAntigravityEndpointURLs(t)
	for _, endpoint := range []string{"prod", "cached daily", "fallback daily"} {
		for _, delay := range []time.Duration{3 * time.Second, 120 * time.Second} {
			t.Run(endpoint+"/"+delay.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					repo := &stubAntigravityAccountRepo{}
					svc := &AntigravityGatewayService{accountRepo: repo}
					upstream := &queuedHTTPUpstreamStub{}
					var calls []string
					var times []time.Time
					upstream.onCall = func(req *http.Request, _ *queuedHTTPUpstreamStub) {
						calls = append(calls, req.URL.String())
						times = append(times, time.Now())
					}
					p := antigravityEndpointTestParams(upstream)
					p.accountRepo = repo
					p.handleError = svc.handleUpstreamError
					p.requestedModel = "claude-sonnet-4-5"
					p.body = []byte(`{"model":"claude-sonnet-4-5"}`)
					p.c = newBare429TestContext()
					require.True(t, claimBare429Cooldown(p.c, 7))
					baseURL := prodURL
					if endpoint == "cached daily" {
						svc.rememberAntigravityForwardBaseURL(p, dailyURL)
						baseURL = dailyURL
					}
					var expectedCalls []string
					if endpoint == "fallback daily" {
						upstream.responses = append(upstream.responses, &http.Response{
							StatusCode: http.StatusTooManyRequests,
							Body:       io.NopCloser(strings.NewReader(bareAntigravityEndpoint429)),
						})
						expectedCalls = append(expectedCalls, prodURL+"/v1internal:generateContent")
						baseURL = dailyURL
					}
					upstream.responses = append(upstream.responses, &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Header:     http.Header{"Retry-After": []string{strconv.Itoa(int(delay / time.Second))}},
						Body:       io.NopCloser(strings.NewReader(bareAntigravityEndpoint429)),
					})
					if delay == 3*time.Second {
						upstream.responses = append(upstream.responses, &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader("ok")),
						})
					}
					expectedCalls = append(expectedCalls, baseURL+"/v1internal:generateContent")
					start := time.Now()
					result, err := svc.antigravityRetryLoop(p)
					if delay == 3*time.Second {
						require.NoError(t, err)
						require.NotNil(t, result)
						defer result.resp.Body.Close()
						require.Equal(t, http.StatusOK, result.resp.StatusCode)
						require.Empty(t, repo.modelRateLimitCalls)
						require.Equal(t, delay, times[len(times)-1].Sub(times[len(times)-2]))
						expectedCalls = append(expectedCalls, baseURL+"/v1internal:generateContent")
					} else {
						require.Nil(t, result)
						var switchErr *AntigravityAccountSwitchError
						require.ErrorAs(t, err, &switchErr)
						failover := switchErr.failoverError()
						require.Equal(t, http.StatusTooManyRequests, failover.StatusCode)
						require.Equal(t, "120", failover.ResponseHeaders.Get("Retry-After"))
						require.JSONEq(t, bareAntigravityEndpoint429, string(failover.ResponseBody))
						require.Len(t, repo.modelRateLimitCalls, 1)
						require.Equal(t, start.Add(delay), repo.modelRateLimitCalls[0].resetAt)
					}
					require.Equal(t, expectedCalls, calls)
				})
			})
		}
	}
}

func TestAntigravityEndpointExhaustionCooldownScope(t *testing.T) {
	repo := &stubAntigravityAccountRepo{}
	svc := &AntigravityGatewayService{accountRepo: repo}
	c := newBare429TestContext()
	c.Set(antigravityEndpointExhaustionAccountKey, int64(13))

	require.Error(t, compatBare429(t, svc, c, 13))
	require.Empty(t, cooledAccounts(repo))
	require.Error(t, compatBare429(t, svc, c, 6))
	require.Equal(t, map[int64]bool{6: true}, cooledAccounts(repo))

	fresh := newBare429TestContext()
	require.Error(t, compatBare429(t, svc, fresh, 13))
	require.Equal(t, map[int64]bool{6: true, 13: true}, cooledAccounts(repo))
}
