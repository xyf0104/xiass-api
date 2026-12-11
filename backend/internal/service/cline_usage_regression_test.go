//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type clineFailingReader struct {
	err error
}

func (r clineFailingReader) Read(p []byte) (int, error) {
	return copy(p, `{"limits":[]}`), r.err
}

func TestClineAccountClientRejectsIncompleteResponse(t *testing.T) {
	readErr := errors.New("connection interrupted")
	upstream := &httpUpstreamStub{resp: &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(clineFailingReader{err: readErr}),
	}}
	client := newClineAccountClient(nil, upstream, clineTestAccount(1), "", "CN_QUOTA")
	_, err := client.get(context.Background(), "/api/v1/users/me/plan/usage-limits")
	require.ErrorIs(t, err, readErr)
}

func TestClineAccountClientRejectsInvalidBalance(t *testing.T) {
	for _, value := range []string{`"invalid"`, `"NaN"`, `"+Inf"`} {
		t.Run(value, func(t *testing.T) {
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
				{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"user"}`))},
				{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"balance":` + value + `}`))},
			}}
			client := newClineAccountClient(nil, upstream, clineTestAccount(1), "", "CN_BALANCE")
			_, err := client.balance(context.Background())
			require.ErrorIs(t, err, errClineInvalidResponse)
		})
	}
}

type clineUsageProbeRepo struct {
	commandCodeRateLimitRepo
	extraWrites []map[string]any
}

func (r *clineUsageProbeRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	r.extraWrites = append(r.extraWrites, updates)
	return nil
}

func TestClineUsageRefreshesCachedQuotaFields(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		subscribed bool
		want       map[string]any
	}{
		{
			name:       "missing_windows_and_reset",
			status:     http.StatusOK,
			body:       `{"limits":[{"type":"five_hour","percentUsed":25}]}`,
			subscribed: true,
			want:       map[string]any{cnExtraSuffix5hUsed: float64(25)},
		},
		{
			name:       "all_windows_with_resets",
			status:     http.StatusOK,
			body:       `{"success":true,"data":{"limits":[{"type":"five_hour","percentUsed":25,"resetsAt":"2099-01-01T08:00:00+08:00"},{"type":"weekly","percentUsed":50,"resetsAt":"2099-01-08T00:00:00Z"},{"type":"monthly","percentUsed":75,"resetsAt":"2099-02-01T00:00:00Z"}]}}`,
			subscribed: true,
			want: map[string]any{
				cnExtraSuffix5hUsed:       float64(25),
				cnExtraSuffix5hReset:      "2099-01-01T00:00:00Z",
				cnExtraSuffixWeeklyUsed:   float64(50),
				cnExtraSuffixWeeklyReset:  "2099-01-08T00:00:00Z",
				cnExtraSuffixMonthlyUsed:  float64(75),
				cnExtraSuffixMonthlyReset: "2099-02-01T00:00:00Z",
			},
		},
		{name: "empty_subscription", status: http.StatusOK, body: `{"limits":[]}`},
		{name: "subscription_not_found", status: http.StatusNotFound, body: `{"error":"no plan history found for user"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := clineTestAccount(1)
			account.Extra = map[string]any{"custom_setting": "preserved"}
			for _, suffix := range []string{
				cnExtraSuffix5hUsed, cnExtraSuffix5hReset,
				cnExtraSuffixWeeklyUsed, cnExtraSuffixWeeklyReset,
				cnExtraSuffixMonthlyUsed, cnExtraSuffixMonthlyReset,
			} {
				account.Extra[cnExtraKey(PlatformCline, suffix)] = "stale"
			}
			repo := &clineUsageProbeRepo{}
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
				{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))},
				{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"user"}`))},
				{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"balance":"1234567"}`))},
			}}
			svc := NewCNProviderQuotaService(repo, nil, upstream, nil)

			result, err := svc.QueryUsageForAccount(context.Background(), account)

			require.NoError(t, err)
			require.True(t, result.Success)
			require.True(t, result.Persisted)
			require.Equal(t, tc.subscribed, result.PlanLevel == "ClinePass")
			require.Equal(t, 3, upstream.callCount)
			require.Len(t, repo.extraWrites, 1)
			updates := repo.extraWrites[0]
			for _, suffix := range []string{
				cnExtraSuffix5hUsed, cnExtraSuffix5hReset,
				cnExtraSuffixWeeklyUsed, cnExtraSuffixWeeklyReset,
				cnExtraSuffixMonthlyUsed, cnExtraSuffixMonthlyReset,
			} {
				key := cnExtraKey(PlatformCline, suffix)
				require.Contains(t, updates, key)
				require.Equal(t, tc.want[suffix], updates[key], key)
			}
			_, err = time.Parse(time.RFC3339, updates[cnExtraKey(PlatformCline, cnExtraSuffixUsageUpdated)].(string))
			require.NoError(t, err)
			require.NotNil(t, result.Balance)
			require.True(t, result.Balance.Persisted)
			require.Equal(t, 1.2346, result.Balance.Balance)
			require.Equal(t, 1.2346, updates[cnExtraKey(PlatformCline, cnBalanceExtraSuffixBalance)])
			require.NotContains(t, updates, "custom_setting")
			if !tc.subscribed {
				require.Equal(t, clinePassNoSubscriptionReason, repo.reasons[clinePassRateLimitKey])
				require.True(t, repo.modelLimits[clinePassRateLimitKey].After(time.Now()))
			}
		})
	}
}

func TestClineUsagePreservesCachedBalanceWhenBalanceProbeFails(t *testing.T) {
	account := clineTestAccount(1)
	account.Extra = map[string]any{
		cnExtraKey(PlatformCline, cnBalanceExtraSuffixBalance): 4.5,
		cnExtraKey(PlatformCline, cnBalanceExtraSuffixLow):     true,
	}
	repo := &clineUsageProbeRepo{}
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
		{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"limits":[{"type":"five_hour","percentUsed":25}]}`))},
		{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(`{"error":"unavailable"}`))},
	}}
	svc := NewCNProviderQuotaService(repo, nil, upstream, nil)

	result, err := svc.QueryUsageForAccount(context.Background(), account)

	require.NoError(t, err)
	require.True(t, result.Success)
	require.True(t, result.Persisted)
	require.Nil(t, result.Balance)
	require.Len(t, repo.extraWrites, 1)
	for _, suffix := range []string{
		cnBalanceExtraSuffixBalance, cnBalanceExtraSuffixCurrency, cnBalanceExtraSuffixAvailable,
		cnBalanceExtraSuffixUpdated, cnBalanceExtraSuffixBalances, cnBalanceExtraSuffixLow,
	} {
		require.NotContains(t, repo.extraWrites[0], cnExtraKey(PlatformCline, suffix))
	}
	require.Empty(t, repo.modelLimits)
	require.Equal(t, 4.5, account.Extra[cnExtraKey(PlatformCline, cnBalanceExtraSuffixBalance)])
	require.Equal(t, true, account.Extra[cnExtraKey(PlatformCline, cnBalanceExtraSuffixLow)])
}

func TestClineUsagePreservesCachedQuotaWhenQuotaProbeFails(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   io.Reader
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, body: strings.NewReader(`{"error":"unauthorized"}`)},
		{name: "missing_limits", status: http.StatusOK, body: strings.NewReader(`{}`)},
		{name: "incomplete_response", status: http.StatusOK, body: clineFailingReader{err: io.ErrUnexpectedEOF}},
		{name: "oversized_response", status: http.StatusOK, body: strings.NewReader(`{"limits":[]}` + strings.Repeat(" ", cnQuotaMaxBodyBytes))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &clineUsageProbeRepo{}
			upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{
				{StatusCode: tc.status, Body: io.NopCloser(tc.body)},
			}}
			svc := NewCNProviderQuotaService(repo, nil, upstream, nil)

			result, err := svc.QueryUsageForAccount(context.Background(), clineTestAccount(1))

			if err == nil {
				require.NotNil(t, result)
				require.False(t, result.Success)
				require.False(t, result.Persisted)
				require.NotEmpty(t, result.Error)
			}
			require.Equal(t, 1, upstream.callCount)
			require.Empty(t, repo.extraWrites)
			require.Empty(t, repo.modelLimits)
		})
	}
}
