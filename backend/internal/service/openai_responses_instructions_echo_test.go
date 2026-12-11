package service

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesInstructionsEchoNormalEntry(t *testing.T) {
	for _, test := range []struct {
		name     string
		client   string
		upstream string
		want     string
	}{
		{name: "rewritten", client: `{"instructions":"client\ntext"}`, upstream: `{"instructions":"injected"}`, want: `"client\ntext"`},
		{name: "absent", client: `{}`, upstream: `{"instructions":"injected"}`, want: "null"},
		{name: "escaped key", client: `{"\u0069nstructions":"original"}`, upstream: `{"\u0069nstructions":"injected"}`, want: `"original"`},
		{name: "unchanged", client: `{"instructions":"same"}`, upstream: `{"instructions":"same"}`, want: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			rememberOpenAIResponsesClientInstructions(c, []byte(test.client))
			syncOpenAIResponsesInstructionsEcho(c, []byte(test.upstream))
			require.Equal(t, test.want, openAIResponsesInstructionsEchoRestoreValue(c))
			if test.want == "" {
				return
			}
			response := restoreOpenAIResponsesInstructionsEchoInResponse(c, []byte(`{"instructions":"injected","unknown":9007199254740993}`))
			require.Equal(t, test.want, gjson.GetBytes(response, "instructions").Raw)
			require.Contains(t, string(response), `9007199254740993`)
			event := restoreOpenAIResponsesInstructionsEchoInEvent(c, []byte(`{"type":"response.completed","response":{"instructions":"injected"}}`))
			require.Equal(t, test.want, gjson.GetBytes(event, "response.instructions").Raw)
		})
	}
}
