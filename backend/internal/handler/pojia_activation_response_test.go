package handler

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func TestWritePojiaActivationResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name      string
		stream    bool
		responses bool
		wantSSE   bool
	}{
		{"responses json", false, true, false},
		{"responses stream", true, true, true},
		{"chat json", false, false, false},
		{"chat stream", true, false, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			writePojiaActivationResponse(c, "gpt-6.3-astra", tc.stream, tc.responses)

			body := recorder.Body.String()
			activationHead := strings.SplitN(service.PojiaActivationText, "\n", 2)[0]
			if !strings.Contains(body, activationHead) {
				t.Fatalf("activation text missing: %s", body)
			}
			if recorder.Code != 200 {
				t.Fatalf("status = %d, want 200", recorder.Code)
			}
			if tc.wantSSE {
				if got := recorder.Header().Get("Content-Type"); got != "text/event-stream" {
					t.Fatalf("content type = %q", got)
				}
				if tc.responses {
					assertPojiaActivationResponsesLifecycle(t, body)
				}
				if !tc.responses && !strings.Contains(body, "data: [DONE]") {
					t.Fatalf("chat SSE terminator missing: %s", body)
				}
				return
			}

			var payload map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("invalid JSON: %v", err)
			}
			if tc.responses && payload["status"] != "completed" {
				t.Fatalf("responses status = %v", payload["status"])
			}
			if !tc.responses && payload["object"] != "chat.completion" {
				t.Fatalf("chat object = %v", payload["object"])
			}
		})
	}
}

func assertPojiaActivationResponsesLifecycle(t *testing.T, body string) {
	t.Helper()

	wantEvents := []string{
		"response.created",
		"response.output_item.added",
		"response.content_part.added",
		"response.output_text.delta",
		"response.output_text.done",
		"response.content_part.done",
		"response.output_item.done",
		"response.completed",
	}
	frames := strings.Split(strings.TrimSpace(body), "\n\n")
	if len(frames) != len(wantEvents) {
		t.Fatalf("event count = %d, want %d: %s", len(frames), len(wantEvents), body)
	}

	responseID := ""
	itemID := ""
	for index, frame := range frames {
		lines := strings.Split(frame, "\n")
		if len(lines) != 2 || lines[0] != "event: "+wantEvents[index] || !strings.HasPrefix(lines[1], "data: ") {
			t.Fatalf("event %d malformed: %q", index, frame)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[1], "data: ")), &payload); err != nil {
			t.Fatalf("event %d invalid JSON: %v", index, err)
		}
		if payload["type"] != wantEvents[index] {
			t.Fatalf("event %d type = %v, want %s", index, payload["type"], wantEvents[index])
		}
		sequence, ok := payload["sequence_number"].(float64)
		if !ok {
			t.Fatalf("event %d sequence_number = %#v", index, payload["sequence_number"])
		}
		if got := int(sequence); got != index {
			t.Fatalf("event %d sequence = %d", index, got)
		}
		if value, ok := payload["item_id"].(string); ok {
			if itemID == "" {
				itemID = value
			} else if value != itemID {
				t.Fatalf("event %d item_id = %q, want %q", index, value, itemID)
			}
		}
		if response, ok := payload["response"].(map[string]any); ok {
			if value, ok := response["id"].(string); ok {
				if responseID == "" {
					responseID = value
				} else if value != responseID {
					t.Fatalf("event %d response id = %q, want %q", index, value, responseID)
				}
			}
		}
	}
	if responseID == "" || itemID == "" {
		t.Fatalf("missing stable response/item id: response=%q item=%q", responseID, itemID)
	}
}

func TestWritePojiaActivationAnthropicResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, stream := range []bool{false, true} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		writePojiaActivationAnthropicResponse(c, "claude-test", stream)
		body := recorder.Body.String()
		if !strings.Contains(body, strings.SplitN(service.PojiaActivationText, "\n", 2)[0]) {
			t.Fatalf("stream=%v activation text missing: %s", stream, body)
		}
		if !stream {
			var payload map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("invalid JSON: %v", err)
			}
			if payload["type"] != "message" || payload["stop_reason"] != "end_turn" {
				t.Fatalf("unexpected payload: %#v", payload)
			}
			continue
		}
		wantEvents := []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"}
		frames := strings.Split(strings.TrimSpace(body), "\n\n")
		if len(frames) != len(wantEvents) {
			t.Fatalf("event count = %d, want %d: %s", len(frames), len(wantEvents), body)
		}
		for index, event := range wantEvents {
			if !strings.HasPrefix(frames[index], "event: "+event+"\n") {
				t.Fatalf("event %d = %q, want %s", index, frames[index], event)
			}
		}
	}
}

func TestWritePojiaActivationGeminiResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, stream := range []bool{false, true} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		writePojiaActivationGeminiResponse(c, "gemini-test", stream)
		body := recorder.Body.Bytes()
		if stream {
			if !strings.HasPrefix(string(body), "data: ") {
				t.Fatalf("stream is not SSE data: %s", body)
			}
			body = []byte(strings.TrimPrefix(string(body), "data: "))
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("stream=%v invalid JSON: %v", stream, err)
		}
		candidates, ok := payload["candidates"].([]any)
		if !ok || len(candidates) != 1 {
			t.Fatalf("stream=%v candidates = %#v", stream, payload["candidates"])
		}
		candidate, ok := candidates[0].(map[string]any)
		if !ok {
			t.Fatalf("stream=%v candidate = %#v", stream, candidates[0])
		}
		if candidate["finishReason"] != "STOP" {
			t.Fatalf("stream=%v finishReason = %v", stream, candidate["finishReason"])
		}
	}
}

func TestPojiaActivationResponsesFramesMatchSSELifecycle(t *testing.T) {
	frames := pojiaActivationResponsesFrames("gpt-6.3-astra")
	var builder strings.Builder
	for _, frame := range frames {
		payload, err := json.Marshal(frame.payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", frame.event, err)
		}
		_, _ = builder.WriteString("event: " + frame.event + "\ndata: " + string(payload) + "\n\n")
	}
	assertPojiaActivationResponsesLifecycle(t, builder.String())
}
