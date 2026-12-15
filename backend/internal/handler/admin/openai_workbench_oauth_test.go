package admin

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type workbenchOAuthFixture struct{ *workbenchAdminStub }

func (s *workbenchOAuthFixture) GetAccountPool(context.Context, int64) (*service.AccountPool, error) {
	proxy := int64(3)
	p := &service.AccountPool{ID: 3, Name: "sample", ProxyID: &proxy}
	if s.getAccountResult != nil {
		p.AccountIDs = []int64{300}
	}
	return p, nil
}

func (s *workbenchOAuthFixture) GetGroup(_ context.Context, id int64) (*service.Group, error) {
	return &service.Group{ID: id, Platform: service.PlatformOpenAI, Status: service.StatusActive}, nil
}

func (s *workbenchOAuthFixture) CreateAccount(ctx context.Context, in *service.CreateAccountInput) (*service.Account, error) {
	a, err := s.stubAdminService.CreateAccount(ctx, in)
	if err != nil {
		return nil, err
	}
	a.Platform, a.Type, a.Extra, a.Credentials = in.Platform, in.Type, in.Extra, in.Credentials
	a.Extra[service.AccountPoolExtraKey] = "3"
	a.GroupIDs, a.ProxyID, a.Concurrency, a.Priority, a.Schedulable = in.GroupIDs, in.ProxyID, in.Concurrency, in.Priority, *in.Schedulable
	s.getAccountResult = a
	return a, nil
}

func TestWorkbenchManualOAuthSharesAdmission(t *testing.T) {
	f := newBatchOAuthFixture(t)
	admin := &workbenchOAuthFixture{&workbenchAdminStub{stubAdminService: f.admin}}
	admin.proxies = []service.Proxy{{ID: 3, Name: "bound", Protocol: "http", Host: "127.0.0.1", Port: 8090, Status: service.StatusActive}}
	configureOpenAIReauthorizationProxy(t, f, admin.proxies[0])
	f.h.adminService = admin
	r := batchOAuthRouter(f.h, 7, service.RoleUser)
	group := r.Group("/oauth", f.h.RequireWorkbenchScope)
	group.POST("", f.h.StartWorkbenchOAuth)
	group.POST("/:task_id/complete", f.h.CompleteWorkbenchOAuth)
	group.DELETE("/:task_id", f.h.CancelWorkbenchOAuth)
	const q = "?pool_grant_id=8"
	const config = `{"group_ids":[1],"pool_id":3,"proxy_id":3,"concurrency":2,"priority":1}`
	for _, invalid := range []string{
		strings.Replace(config, "{", `{"browser_mode":"server",`, 1), strings.Replace(config, `"proxy_id":3`, `"proxy_id":null`, 1),
		strings.Replace(config, `"pool_id":3`, `"pool_id":4`, 1), strings.Replace(config, "[1]", "[2]", 1),
		strings.Replace(config, "{", `{"password":"forbidden",`, 1), strings.Replace(config, `"priority":1`, `"priority":5`, 1),
		strings.Replace(config, `"concurrency":2`, `"concurrency":1`, 1),
	} {
		require.Equal(t, 400, batchOAuthRequest(r, "POST", "/oauth"+q, invalid).Code)
	}
	require.Zero(t, f.sidecarCalls.Load())
	start := func() (string, string) {
		w := batchOAuthRequest(r, "POST", "/oauth"+q, config)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "session_id")
		require.NotContains(t, w.Body.String(), "code_verifier")
		var result struct {
			Data struct {
				ID  string `json:"task_id"`
				URL string `json:"auth_url"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.NotEmpty(t, result.Data.ID)
		u, err := url.Parse(result.Data.URL)
		require.NoError(t, err)
		require.Equal(t, openai.AuthorizeURL, u.Scheme+"://"+u.Host+u.Path)
		require.Equal(t, openai.DefaultRedirectURI, u.Query().Get("redirect_uri"))
		require.NotEmpty(t, u.Query().Get("code_challenge"))
		require.NotEmpty(t, u.Query().Get("state"))
		return "/oauth/" + result.Data.ID, u.Query().Get("state")
	}
	callback := func(state string) string {
		body, err := json.Marshal(gin.H{"callback_url": openai.DefaultRedirectURI + "?code=private-code&state=" + url.QueryEscape(state)})
		require.NoError(t, err)
		return string(body)
	}
	canceled, oldState := start()
	require.Equal(t, 200, batchOAuthRequest(r, "DELETE", canceled+q, "").Code)
	require.Equal(t, 409, batchOAuthRequest(r, "POST", canceled+"/complete"+q, callback(oldState)).Code)
	path, state := start()
	require.NotEqual(t, oldState, state)
	for _, invalid := range []string{"{}", callback(oldState), strings.Replace(callback(state), "localhost", "example.invalid", 1), callback(state) + "{}"} {
		w := batchOAuthRequest(r, "POST", path+"/complete"+q, invalid)
		require.Equal(t, 400, w.Code)
		require.NotContains(t, w.Body.String(), "private-code")
	}
	admin.revoked = true
	require.Equal(t, 403, batchOAuthRequest(r, "POST", path+"/complete"+q, callback(state)).Code)
	require.Zero(t, f.client.calls.Load())
	admin.revoked = false
	for range 2 {
		w := batchOAuthRequest(r, "POST", path+"/complete"+q, callback(state))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"status":"completed"`)
		for _, s := range []string{"private-code", "access-token", "refresh-token", "callback_url", "session_id"} {
			require.NotContains(t, w.Body.String(), s)
		}
	}
	require.EqualValues(t, 1, f.client.calls.Load())
	require.Len(t, admin.createdAccounts, 1)
	in := admin.createdAccounts[0]
	require.Equal(t, &service.OAuthPoolTarget{OwnerID: 7, GrantID: 8, PoolID: 3}, in.OAuthPool)
	require.Equal(t, []int64{1}, in.GroupIDs)
	require.EqualValues(t, 3, *in.ProxyID)
	require.Equal(t, "sampleteam1", in.Name)
	require.NotContains(t, in.Credentials, service.OpenAIOAuthReauthorizationPasswordCredentialKey)
	require.NotContains(t, in.Credentials, service.OpenAIOAuthReauthorizationTOTPSecretCredentialKey)
	require.NotContains(t, in.Credentials, service.OpenAIOAuthReauthorizationEmailCodeTokenCredentialKey)
	require.Equal(t, 2, in.Concurrency)
	require.Equal(t, 1, in.Priority)
	require.Zero(t, f.sidecarCalls.Load())
}
