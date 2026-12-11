//go:build unit

package service

import (
	"context"
	"time"
)

const (
	clineInferenceCapBody = `{"error":{"code":"INFERENCE_CAP_ERROR","message":"Inference cap reached"}}`
	clinePassMonthlyBody  = `{"error":{"code":429,"message":"You have reached your monthly ClinePass limit. Please try again later."}}`
)

func clineTestAccount(id int64) *Account {
	return &Account{
		ID: id, Name: "cline", Platform: PlatformCline, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "cline_test_key", "api_protocol": APIProtocolAdaptive},
	}
}

type commandCodeRateLimitRepo struct {
	rateLimitAccountRepoStub
	tempUntil   time.Time
	modelLimits map[string]time.Time
	reasons     map[string]string
}

func (r *commandCodeRateLimitRepo) SetTempUnschedulable(ctx context.Context, id int64, until time.Time, reason string) error {
	r.tempUntil = until
	return r.rateLimitAccountRepoStub.SetTempUnschedulable(ctx, id, until, reason)
}

func (r *commandCodeRateLimitRepo) SetModelRateLimit(_ context.Context, _ int64, scope string, resetAt time.Time, reason ...string) error {
	if r.modelLimits == nil {
		r.modelLimits = map[string]time.Time{}
		r.reasons = map[string]string{}
	}
	r.modelLimits[scope] = resetAt
	if len(reason) > 0 {
		r.reasons[scope] = reason[0]
	}
	return nil
}
