package apicompat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatMessageReasoningRoundTripPreservesHistory(t *testing.T) {
	const payload = `{"role":"assistant","content":"checking","reasoning":"provider reasoning","reasoning_content":"existing reasoning","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`
	var message ChatMessage
	require.NoError(t, json.Unmarshal([]byte(payload), &message))
	require.Equal(t, "provider reasoning", message.Reasoning)
	require.Equal(t, "existing reasoning", message.ReasoningContent)

	encoded, err := json.Marshal(message)
	require.NoError(t, err)
	require.JSONEq(t, payload, string(encoded))
}

func TestChatMessageEmptyReasoningOmitted(t *testing.T) {
	message := ChatMessage{Role: "assistant", Content: json.RawMessage(`"answer"`)}
	encoded, err := json.Marshal(message)
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"assistant","content":"answer"}`, string(encoded))
}

func TestChatMessageReasoningCanBeClearedIndependently(t *testing.T) {
	message := ChatMessage{
		Role: "assistant", Content: json.RawMessage(`"answer"`),
		Reasoning: "provider reasoning", ReasoningContent: "existing reasoning",
	}
	message.Reasoning = ""
	encoded, err := json.Marshal(message)
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"assistant","content":"answer","reasoning_content":"existing reasoning"}`, string(encoded))
	message.ReasoningContent = ""
	encoded, err = json.Marshal(message)
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"assistant","content":"answer"}`, string(encoded))
}
