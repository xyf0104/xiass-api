package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAIGuardianAffinityNormalScheduling(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, excluded := range []bool{false, true} {
			t.Run("advanced_"+strconv.FormatBool(advanced)+"_excluded_"+strconv.FormatBool(excluded), func(t *testing.T) {
				resetOpenAIAdvancedSchedulerSettingCacheForTest()
				parentHash, _ := deriveOpenAISessionHashes("parent-thread")
				cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:" + parentHash: 41}}
				accounts := []Account{
					{ID: 41, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 10},
					{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: 0},
				}
				svc := &OpenAIGatewayService{
					accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cache: cache,
					cfg:                newSchedulerTestOpenAIWSV2Config(),
					rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService(strconv.FormatBool(advanced), "false"),
					concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{}),
				}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				c.Request.Header.Set("session_id", "child-thread")
				c.Request.Header.Set(openAISubagentHeader, "guardian")
				c.Request.Header.Set(codexParentThreadIDHeader, "parent-thread")
				childHash := svc.GenerateSessionHash(c, []byte(`{"model":"codex-auto-review"}`))
				wantChildHash, _ := deriveOpenAISessionHashes("child-thread")
				require.Equal(t, wantChildHash, childHash)
				exclusions := map[int64]struct{}{}
				wantAccount := int64(41)
				if excluded {
					exclusions[41] = struct{}{}
					wantAccount = 42
				}
				selection, _, err := svc.SelectAccountWithScheduler(c.Request.Context(), nil, "", childHash, codexAutoReviewModel, exclusions, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.Equal(t, wantAccount, selection.Account.ID)
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
				require.Equal(t, int64(41), cache.sessionBindings["openai:"+parentHash])
				require.NotContains(t, cache.deletedSessions, "openai:"+parentHash)
				require.NotContains(t, cache.refreshTTLs, "openai:"+parentHash)
				require.NotContains(t, cache.setTTLs, "openai:"+parentHash)
			})
		}
	}
}

func TestOpenAIGuardianAffinityRejectsConflictingMetadata(t *testing.T) {
	for _, test := range []struct {
		model    string
		metadata string
	}{
		{model: "gpt-5.1", metadata: `{"parent_thread_id":"parent","subagent_kind":"guardian"}`},
		{model: codexAutoReviewModel, metadata: `{"parent_thread_id":"different","subagent_kind":"guardian"}`},
		{model: codexAutoReviewModel, metadata: `{"parent_thread_id":"parent","subagent_kind":"other"}`},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Request.Header.Set(openAISubagentHeader, "guardian")
		c.Request.Header.Set(codexParentThreadIDHeader, "parent")
		c.Request.Header.Set(codexTurnMetadataHeader, test.metadata)
		ctx := WithOpenAIGuardianParentAffinity(context.Background(), c, nil, test.model)
		_, ok := openAIGuardianParentAffinityFromContext(ctx)
		require.False(t, ok)
	}
}
