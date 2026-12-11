//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAISilentRefusalDetector_PreservesExplicitRefusals(t *testing.T) {
	for _, payload := range []string{
		`{"choices":[{"delta":{"refusal":"I cannot help with that."},"finish_reason":"stop"}]}`,
		`{"type":"response.refusal.delta","delta":"I cannot help with that."}`,
		`{"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"refusal","refusal":"I cannot help with that."}]}]}}`,
	} {
		detector := newOpenAIChatSilentRefusalDetector(openAISilentRefusalMinRequestBodyBytes)
		detector.ObservePayload([]byte(payload))
		detector.ObservePayload([]byte(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`))
		require.True(t, detector.ShouldReleaseClientOutput(), payload)
		require.False(t, detector.IsSilentRefusal(), payload)
	}
	refusal, finish := "I cannot help with that.", "stop"
	detector := newOpenAIChatSilentRefusalDetector(openAISilentRefusalMinRequestBodyBytes)
	detector.ObserveChatChunk(apicompat.ChatCompletionsChunk{Choices: []apicompat.ChatChunkChoice{{
		Delta: apicompat.ChatDelta{Refusal: &refusal}, FinishReason: &finish,
	}}})
	require.True(t, detector.ShouldReleaseClientOutput())
	require.False(t, detector.IsSilentRefusal())
}

func TestOpenAICompatStreaming_ExplicitRefusalIsDeliveredOnce(t *testing.T) {
	const refusal = "I cannot help with that."
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		for _, delivery := range []string{"delta", "terminal_only"} {
			t.Run(path+"/"+delivery, func(t *testing.T) {
				gin.SetMode(gin.TestMode)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				body := []byte(`{"model":"gpt-5.5","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"` + strings.Repeat("x", openAISilentRefusalMinRequestBodyBytes) + `"}]}`)
				c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
				events := []string{bufferedHostedItemsCreated}
				if delivery == "delta" {
					events = append(events, `{"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"`+refusal+`"}`)
				}
				events = append(events, `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"`+refusal+`"}]}]}}`)
				upstream := &httpUpstreamRecorder{resp: bufferedHostedItemsSSEResponse(bufferedItemsSSE(events...))}
				svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
				var result *OpenAIForwardResult
				var err error
				if path == "/v1/messages" {
					result, err = svc.ForwardAsAnthropic(context.Background(), c, bufferedHostedItemsOAuthAccount(), body, "", "")
				} else {
					result, err = svc.ForwardAsChatCompletions(context.Background(), c, bufferedHostedItemsOAuthAccount(), body, "", "")
				}
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Len(t, upstream.requests, 1)
				require.Equal(t, 1, strings.Count(rec.Body.String(), refusal), rec.Body.String())
			})
		}
	}
}

func TestResponsesStreamingConverters_DuplicateTerminalEmitsUsageOnce(t *testing.T) {
	created := &apicompat.ResponsesStreamEvent{Type: "response.created", Response: &apicompat.ResponsesResponse{ID: "resp_1"}}
	terminal := &apicompat.ResponsesStreamEvent{Type: "response.completed", Response: &apicompat.ResponsesResponse{
		ID: "resp_1", Status: "completed", Usage: &apicompat.ResponsesUsage{InputTokens: 5, OutputTokens: 2, TotalTokens: 7},
	}}
	chat := apicompat.NewResponsesEventToChatState()
	chat.IncludeUsage = true
	apicompat.ResponsesEventToChatChunks(created, chat)
	chunks := apicompat.ResponsesEventToChatChunks(terminal, chat)
	require.Len(t, chunks, 2)
	require.Equal(t, 5, chunks[1].Usage.PromptTokens)
	require.Equal(t, 2, chunks[1].Usage.CompletionTokens)
	require.Empty(t, apicompat.ResponsesEventToChatChunks(terminal, chat))
	require.Empty(t, apicompat.FinalizeResponsesChatStream(chat))

	anthropic := apicompat.NewResponsesEventToAnthropicState()
	apicompat.ResponsesEventToAnthropicEvents(created, anthropic)
	events := apicompat.ResponsesEventToAnthropicEvents(terminal, anthropic)
	require.Len(t, events, 2)
	require.Equal(t, 5, events[0].Usage.InputTokens)
	require.Equal(t, 2, events[0].Usage.OutputTokens)
	require.Empty(t, apicompat.ResponsesEventToAnthropicEvents(terminal, anthropic))
	require.Empty(t, apicompat.FinalizeResponsesAnthropicStream(anthropic))
}

type terminalReadTracker struct {
	io.Reader
	exhaustedReads int
}

func (r *terminalReadTracker) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		r.exhaustedReads++
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestAnthropicStreamingBridges_ValidateTerminalAndEmitUsageOnce(t *testing.T) {
	for _, path := range []string{"chat", "responses"} {
		for _, terminal := range []string{"valid", "truncated"} {
			t.Run(path+"/"+terminal, func(t *testing.T) {
				c, rec := tnStaticContext(t)
				stream := tnHeldStream(t) + tnSSEEvent(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`)
				if terminal == "valid" {
					stream += tnSSEEvent(`{"type":"message_stop"}`)
				} else {
					stream += "event: message_stop\ndata: {\"type\":\"message_stop\"\n\n"
				}
				reader := &terminalReadTracker{Reader: strings.NewReader(stream)}
				resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(reader)}
				var result *ForwardResult
				var err error
				if path == "chat" {
					result, err = (&GatewayService{}).handleCCStreamingFromAnthropic(resp, c, "model", "model", nil, time.Now())
				} else {
					result, err = (&GatewayService{}).handleResponsesStreamingResponse(resp, c, "model", "model", nil, time.Now(), apicompat.ResponsesClientToolMapping{})
				}
				require.NotNil(t, result)
				require.Equal(t, 1, result.Usage.InputTokens)
				require.Equal(t, 2, result.Usage.OutputTokens)
				out := rec.Body.String()
				if terminal == "truncated" {
					require.Error(t, err)
					require.NotContains(t, out, `"finish_reason":"stop"`)
					require.NotContains(t, out, `"type":"response.completed"`)
					require.NotContains(t, out, "[DONE]")
					require.Contains(t, out, "interrupted")
					return
				}
				require.NoError(t, err)
				require.Zero(t, reader.exhaustedReads, "valid terminal must end upstream reading")
				if path == "chat" {
					require.Equal(t, 1, strings.Count(out, `"finish_reason":"stop"`), out)
					require.Equal(t, 1, strings.Count(out, `"prompt_tokens":1`), out)
				} else {
					require.Equal(t, 1, strings.Count(out, `"type":"response.completed"`), out)
				}
			})
		}
	}
}
