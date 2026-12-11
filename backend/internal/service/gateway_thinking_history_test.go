package service

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestSharedIsGeminiThoughtPart(t *testing.T) {
	for _, test := range []struct {
		name string
		part map[string]any
		want bool
	}{
		{name: "thought", part: map[string]any{"thought": true}, want: true},
		{name: "ordinary text", part: map[string]any{"text": "answer"}},
		{name: "false", part: map[string]any{"thought": false}},
		{name: "string", part: map[string]any{"thought": "true"}},
		{name: "number", part: map[string]any{"thought": 1}},
		{name: "nil"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := isGeminiThoughtPart(test.part); got != test.want {
				t.Fatalf("isGeminiThoughtPart() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestSharedDropClaudeHistoryThinkingBlocks(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "preserve text tools and request settings",
			body: `{"model":"claude-opus-4-6","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"thinking","thinking":"private","signature":"sig"},{"type":"text","text":"answer"},{"type":"tool_use","id":"tool1","name":"lookup","input":{"q":"term"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool1","content":"result"}]}]}`,
			want: `{"model":"claude-opus-4-6","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"text","text":"answer"},{"type":"tool_use","id":"tool1","name":"lookup","input":{"q":"term"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool1","content":"result"}]}]}`,
		},
		{
			name: "remove thinking only and blank messages",
			body: `{"messages":[{"role":"assistant","content":[{"type":"thinking"}]},{"role":"assistant","content":[{"type":"redacted_thinking","data":"private"},{"type":"text","text":" \n\t"}]},{"role":"user","content":"continue"}]}`,
			want: `{"messages":[{"role":"user","content":"continue"}]}`,
		},
		{
			name: "empty history",
			body: `{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"private"}]}]}`,
			want: `{"messages":[]}`,
		},
		{
			name: "preserve other message content",
			body: `{"messages":[null,"other",{"role":"user","content":"plain"},{"role":"assistant","content":[{"type":"thinking"},null,{"type":"text","text":"visible"}]}]}`,
			want: `{"messages":[null,"other",{"role":"user","content":"plain"},{"role":"assistant","content":[null,{"type":"text","text":"visible"}]}]}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got, want any
			if err := json.Unmarshal(dropClaudeHistoryThinkingBlocks([]byte(test.body)), &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(test.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("filtered history = %#v, want %#v", got, want)
			}
		})
	}
}

func TestSharedDropClaudeHistoryThinkingBlocksPreservesOriginalBytes(t *testing.T) {
	for _, body := range []string{
		`{broken`,
		`null`,
		`{"messages":null}`,
		`{"messages":"other"}`,
		`{ "messages": [{"role":"assistant","content":[{"type":"text","text":" "}]}] }`,
		`{ "messages": [{"role":"assistant","content":"thinking"}] }`,
	} {
		t.Run(body, func(t *testing.T) {
			original := []byte(body)
			if got := dropClaudeHistoryThinkingBlocks(original); !bytes.Equal(got, original) {
				t.Fatalf("body changed from %s to %s", original, got)
			}
		})
	}
}

func TestSharedDropChatReasoningContentParts(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "preserve text and tools",
			body: `[{"type":"thinking","thinking":"private"},{"type":"text","text":"answer"},{"type":"reasoning","text":"private"},{"type":"tool_use","name":"lookup","input":{}}]`,
			want: `[{"type":"text","text":"answer"},{"type":"tool_use","name":"lookup","input":{}}]`,
		},
		{
			name: "reasoning only",
			body: ` [{"type":"thinking"},{"type":"reasoning"}]`,
			want: `[]`,
		},
		{
			name: "preserve unknown values",
			body: `[null,"text",{"type":"reasoning"},{"type":"image_url","image_url":{"url":"image"}}]`,
			want: `[null,"text",{"type":"image_url","image_url":{"url":"image"}}]`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropChatReasoningContentParts(json.RawMessage(test.body)); string(got) != test.want {
				t.Fatalf("filtered content = %s, want %s", got, test.want)
			}
		})
	}
}

func TestSharedDropChatReasoningContentPartsPreservesOriginalBytes(t *testing.T) {
	for _, body := range []string{
		`"answer"`,
		`null`,
		`[{broken]`,
		`{ "type": "thinking" }`,
		` [ { "type": "text", "text": "answer" } ] `,
	} {
		t.Run(body, func(t *testing.T) {
			original := json.RawMessage(body)
			if got := dropChatReasoningContentParts(original); !bytes.Equal(got, original) {
				t.Fatalf("content changed from %s to %s", original, got)
			}
		})
	}
}
