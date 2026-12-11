package service

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestRestoreCodexToolNamesFromSSEContext(t *testing.T) {
	for _, tc := range []struct {
		name      string
		eventType string
		body      string
		namePath  string
		wantName  string
	}{
		{
			name:      "event-only item",
			eventType: "response.output_item.added",
			body:      `{"sequence_number":9007199254740993,"item":{"type":"function_call","name":"python__sub2api"}}`,
			namePath:  "item.name",
			wantName:  "python",
		},
		{
			name:      "event-only session",
			eventType: "session.updated",
			body:      `{"session":{"tools":[{"type":"function","name":"python__sub2api"}]}}`,
			namePath:  "session.tools.0.name",
			wantName:  "session_python",
		},
		{
			name:      "payload type takes precedence",
			eventType: "session.updated",
			body:      `{"type":"response.output_item.done","item":{"type":"function_call","name":"python__sub2api"}}`,
			namePath:  "item.name",
			wantName:  "python",
		},
		{
			name:      "event-only terminal",
			eventType: "response.completed",
			body:      `{"response":{"output":[{"type":"function_call","name":"python__sub2api"}]}}`,
			namePath:  "response.output.0.name",
			wantName:  "python",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &gin.Context{}
			setCodexToolNameReverse(c, map[string]string{codexPythonToolAlias: "python"})
			storeCodexToolNameReverse(c, codexToolNameSessionKey, map[string]string{codexPythonToolAlias: "session_python"})
			body := []byte(tc.body)
			out := restoreCodexToolNamesFromSSEContext(c, body, tc.eventType)
			require.True(t, gjson.ValidBytes(out))
			require.Equal(t, tc.wantName, gjson.GetBytes(out, tc.namePath).String())
			require.Equal(t, gjson.GetBytes(body, "type").String(), gjson.GetBytes(out, "type").String())
			require.Equal(t, gjson.GetBytes(body, "sequence_number").Raw, gjson.GetBytes(out, "sequence_number").Raw)
			require.Equal(t, tc.body, string(body))
		})
	}
}

func TestRestoreCodexToolNamesFromSSEContextUnchanged(t *testing.T) {
	c := &gin.Context{}
	setCodexToolNameReverse(c, map[string]string{codexPythonToolAlias: "python"})
	for _, body := range []string{
		`{"delta":"python__sub2api"}`,
		`not json`,
	} {
		data := []byte(body)
		out := restoreCodexToolNamesFromSSEContext(c, data, "response.output_item.added")
		require.Equal(t, body, string(out))
		require.Same(t, &data[0], &out[0])
	}
	data := []byte(`{"item":{"type":"function_call","name":"search"}}`)
	require.Equal(t, data, restoreCodexToolNamesFromSSEContext(c, data, ""))
	require.Equal(t, data, restoreCodexToolNamesFromSSEContext(nil, data, "response.output_item.added"))
}
