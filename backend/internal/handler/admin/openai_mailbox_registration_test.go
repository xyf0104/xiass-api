package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMailboxRegistrationUsesAdminMailboxOnly(t *testing.T) {
	const id = "standalone-synthetic-id"
	t.Setenv("TEAM_CHILD_AUTOMATION_TOKEN", "test-only")
	h, router := setupTeamMailboxTestHandler(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/mails", r.URL.Path)
		_, _ = w.Write([]byte(`{"messages":[{"to_email":"team1000@example.test","from":"noreply@openai.com","subject":"Your verification code is 418204"}]}`))
	})
	provider, err := h.loadTeamMailboxProviderConfig(nil)
	require.NoError(t, err)
	for name, owner := range map[string]int64{"mine": 42, "other": 7, "legacy": 0} {
		h.teamMailboxStore.sessions[name] = openAITeamMailboxSession{
			adminUserID: owner, email: "team1000@example.test", config: provider, token: "inbox-secret", expiresAt: time.Now().Add(time.Minute),
		}
	}
	var visited []string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "test-only", r.Header.Get("X-XIASS-Team-Child-Token"))
		visited = append(visited, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			var payload map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			if strings.HasSuffix(r.URL.Path, "/email-code") {
				require.Equal(t, map[string]any{"email": "team1000@example.test", "code": "418204"}, payload)
			} else {
				require.Len(t, payload["previous_digest"], 64)
				delete(payload, "previous_digest")
				require.Equal(t, map[string]any{"email": "team1000@example.test", "confirmed": true}, payload)
			}
		}
		_, _ = w.Write([]byte(`{"workflow":null,"accounts":[]}`))
	}))
	t.Cleanup(service.Close)
	t.Setenv("TEAM_CHILD_AUTOMATION_URL", service.URL)
	router.GET("/reg", h.MailboxRegistration)
	router.POST("/reg", h.MailboxRegistration)
	router.POST("/reg/:workflow_id/email-code", h.MailboxRegistration)
	router.DELETE("/reg/:workflow_id", h.MailboxRegistration)
	request := func(method, path, body string, status int) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "418204")
		require.NotContains(t, w.Body.String(), "inbox-secret")
	}
	request("POST", "/reg", `{"session_id":"mine"}`, 400)
	request("POST", "/reg", `{"session_id":"legacy","confirmed":true}`, 400)
	request("POST", "/reg", `{"session_id":"other","confirmed":true}`, 400)
	request("POST", "/reg/short/email-code", `{"session_id":"mine"}`, 400)
	require.Empty(t, visited)
	request("GET", "/reg", "", 200)
	request("POST", "/reg", `{"session_id":"mine","confirmed":true,"owner_id":7,"email":"wrong@example.test","seat_email":"old@example.test","auth_url":"abc"}`, 200)
	request("POST", "/reg/"+id+"/email-code", `{"session_id":"mine","code":"123456"}`, 200)
	request("DELETE", "/reg/"+id, "", 200)
	require.Equal(t, []string{"GET /registrations/42", "POST /registrations/42", "POST /registrations/42/" + id + "/email-code", "DELETE /registrations/42/" + id}, visited)
}

func TestMailboxRegistrationExcludesDelegatedWorkbench(t *testing.T) {
	for _, role := range []string{"workbench_admin", "user"} {
		router := gin.New()
		router.Use(teamChildAdminTestMiddleware(role))
		router.GET("/reg", (&OpenAIOAuthHandler{}).MailboxRegistration)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/reg?pool_grant_id=42", nil))
		require.Equal(t, http.StatusForbidden, w.Code)
	}
}
