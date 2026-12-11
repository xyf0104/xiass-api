//go:build unit

package apicompat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesEventToChatChunks_URLCitation(t *testing.T) {
	state := NewResponsesEventToChatState()
	state.Model = "gemini-4-hydrogen"
	annotation := &ResponsesAnnotation{
		Type:       "url_citation",
		URL:        "https://go.dev/doc/devel/release",
		Title:      "Go Release History",
		StartIndex: 0,
		EndIndex:   29,
	}
	chunks := ResponsesEventToChatChunks(&ResponsesStreamEvent{
		Type:       "response.output_text.annotation.added",
		Annotation: annotation,
	}, state)
	require.Len(t, chunks, 1)
	require.Equal(t, state.ID, chunks[0].ID)
	require.Equal(t, state.Model, chunks[0].Model)
	require.Len(t, chunks[0].Choices, 1)
	require.Nil(t, chunks[0].Choices[0].FinishReason)
	require.Nil(t, chunks[0].Choices[0].Delta.Content)
	require.False(t, state.Finalized)

	sse, err := ChatChunkToSSE(chunks[0])
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(sse, "data: "))
	require.True(t, strings.HasSuffix(sse, "\n\n"))
	var decoded ChatCompletionsChunk
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(sse, "data: "))), &decoded))
	require.Equal(t, []ChatAnnotation{{
		Type: "url_citation",
		URLCitation: &ChatURLCitation{
			URL:        annotation.URL,
			Title:      annotation.Title,
			StartIndex: annotation.StartIndex,
			EndIndex:   annotation.EndIndex,
		},
	}}, decoded.Choices[0].Delta.Annotations)
}

func TestResponsesEventToChatChunks_SkipsInvalidURLCitation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		annotation *ResponsesAnnotation
	}{
		{name: "missing annotation"},
		{name: "missing URL", annotation: &ResponsesAnnotation{Type: "url_citation"}},
		{name: "blank URL", annotation: &ResponsesAnnotation{Type: "url_citation", URL: " \t"}},
		{name: "other annotation", annotation: &ResponsesAnnotation{Type: "file_citation", URL: "https://go.dev"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Empty(t, ResponsesEventToChatChunks(&ResponsesStreamEvent{
				Type:       "response.output_text.annotation.added",
				Annotation: tc.annotation,
			}, NewResponsesEventToChatState()))
		})
	}
}
