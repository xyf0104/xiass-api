package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForEachOpenAISSEFrame(t *testing.T) {
	type frame struct {
		eventType string
		data      string
	}
	for _, tc := range []struct {
		name string
		body string
		want []frame
	}{
		{
			name: "event-only CRLF and EOF",
			body: "event: response.completed\r\ndata: {\"response\":{\"id\":\"resp_1\"}}",
			want: []frame{{"response.completed", `{"response":{"id":"resp_1"}}`}},
		},
		{
			name: "payload type takes precedence and event resets",
			body: "event: response.completed\ndata: {\"type\":\"response.failed\"}\n\ndata: {}\n\n",
			want: []frame{{"response.failed", `{"type":"response.failed"}`}, {"", `{}`}},
		},
		{
			name: "multiline JSON",
			body: "event: response.completed\ndata: {\ndata: \"response\":{\"usage\":{\"input_tokens\":7}}}\n\n",
			want: []frame{{"response.completed", "{\n\"response\":{\"usage\":{\"input_tokens\":7}}}"}},
		},
		{
			name: "coalesced payloads and done",
			body: "event: response.completed\ndata: {\"id\":\"a\"}\ndata: {\"id\":\"b\"}\n\ndata: [DONE]\n\n: keepalive\n\n",
			want: []frame{{"response.completed", `{"id":"a"}`}, {"response.completed", `{"id":"b"}`}},
		},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []frame
			forEachOpenAISSEFrame(tc.body, func(eventType string, data []byte) {
				got = append(got, frame{eventType, string(data)})
			})
			require.Equal(t, tc.want, got)
		})
	}
	forEachOpenAISSEFrame("data: {}\n\n", nil)
}
