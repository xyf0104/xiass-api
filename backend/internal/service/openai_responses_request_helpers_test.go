package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCanonicalRequestedReasoningEffortHelperEntrypoints(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"latest update", `[{"type":"configuration_update","reasoning":{"effort":"high"}},{"type":"configuration_update","reasoning":{"effort":"MAX"}},{"type":"configuration_update","text":{"verbosity":"low"}}]`, "max"},
		{"escaped update", `[{"type":"configuration\u005fupdate","reasoning":{"effort":"none"}}]`, "none"},
		{"unknown update", `[{"type":"configuration_update","reasoning":{"effort":"future"}}]`, ""},
		{"non-string update", `[{"type":"configuration_update","reasoning":{"effort":123}}]`, "medium"},
		{"nested update", `[{"type":"message","content":[{"type":"configuration_update","reasoning":{"effort":"low"}}]}]`, "medium"},
		{"non-array input", `{"type":"configuration_update","reasoning":{"effort":"low"}}`, "medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5.4-high","reasoning":{"effort":"medium"},"input":` + tc.input + `}`)
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(body, &parsed))
			for _, got := range []*string{
				CanonicalRequestedReasoningEffort(body, "gpt-5.4-high"),
				CanonicalRequestedReasoningEffortWithFields(body, "medium", "", "", "gpt-5.4-high"),
				CanonicalRequestedReasoningEffortFromReqBody(parsed, "gpt-5.4-high"),
			} {
				if tc.want == "" {
					require.Nil(t, got)
				} else {
					require.NotNil(t, got)
					require.Equal(t, tc.want, *got)
				}
			}
		})
	}
	for _, body := range []string{
		`{"model":"gpt-5.4-high"}`,
		`{"output_config":{"effort":"x-high"}}`,
		`{"reasoning_effort":"unknown","model":"gpt-5.4-high"}`,
	} {
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &parsed))
		require.Equal(t, CanonicalRequestedReasoningEffort([]byte(body)), CanonicalRequestedReasoningEffortFromReqBody(parsed))
	}
	require.Equal(t, CanonicalRequestedReasoningEffort(nil, "gpt-5.4-high"), CanonicalRequestedReasoningEffortFromReqBody(nil, "gpt-5.4-high"))
}

func TestExtractOpenAIReasoningEffortFromViewMatchesBody(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"max", `{"reasoning":{"effort":"max"}}`, "max"},
		{"minimal", `{"reasoning":{"effort":"minimal"}}`, "minimal"},
		{"ultra", `{"reasoning_effort":"Ultra"}`, "ultra"},
		{"unknown", `{"reasoning":{"effort":"future_v2"}}`, "future_v2"},
		{"alias", `{"reasoning_effort":" extra-high "}`, "xhigh"},
		{"nested precedence", `{"reasoning":{"effort":"high"},"reasoning_effort":"low"}`, "high"},
		{"null fallback", `{"reasoning":{"effort":null},"reasoning_effort":"low"}`, "low"},
		{"empty fallback", `{"reasoning":{"effort":" "},"reasoning_effort":"low"}`, "low"},
		{"model fallback", `{}`, "high"},
		{"null model fallback", `{"reasoning_effort":null}`, "high"},
		{"escaped keys", `{"rea\u0073oning":{"ef\u0066ort":"max"}}`, "max"},
		{"number", `{"reasoning":{"effort":1},"reasoning_effort":"low"}`, ""},
		{"boolean", `{"reasoning_effort":true}`, ""},
		{"object", `{"reasoning_effort":{}}`, ""},
		{"array", `{"reasoning_effort":[]}`, ""},
		{"invalid identifier", `{"reasoning_effort":"invalid value"}`, ""},
		{"too long", `{"reasoning_effort":"` + strings.Repeat("a", 21) + `"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			got := extractOpenAIReasoningEffortFromView(newOpenAIRequestView(body), "gpt-5.4-high")
			require.Equal(t, extractOpenAIReasoningEffortFromBody(body, "gpt-5.4-high"), got)
			if tc.want == "" {
				require.Nil(t, got)
			} else {
				require.NotNil(t, got)
				require.Equal(t, tc.want, *got)
			}
		})
	}
}

func TestNormalizeOpenAIResponsesReasoningReplayWithEscapedInput(t *testing.T) {
	body := []byte(`{"previous_response_id":"resp_keep","service_tier":"priority","input":[{"type":"rea\u0073oning","content":[{"text":"private"}],"encrypted_content":"opaque","summary":[],"id":"rs_keep","sequence":9007199254740993},{"type":"message","content":"hello"}]}`)
	out, changed, err := normalizeOpenAIResponsesReasoningContentReplayWithInput(body, parseRawJSONView(body).Get("input"))
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "input.0.content").Exists())
	require.Equal(t, "opaque", gjson.GetBytes(out, "input.0.encrypted_content").String())
	require.Equal(t, "rs_keep", gjson.GetBytes(out, "input.0.id").String())
	require.Equal(t, "9007199254740993", gjson.GetBytes(out, "input.0.sequence").Raw)
	require.Equal(t, "resp_keep", gjson.GetBytes(out, "previous_response_id").String())
	require.Equal(t, "priority", gjson.GetBytes(out, "service_tier").String())
	require.Equal(t, "hello", gjson.GetBytes(out, "input.1.content").String())
}

func TestNormalizeOpenAIResponsesLegacyIngressValidatedMatchesUnvalidated(t *testing.T) {
	for _, raw := range []string{
		`{"input":"hello","previous_response_id":"resp_keep","service_tier":"priority"}`,
		`{"mess\u0061ges":[{"role":"user","content":"hello"}],"previous_response_id":"resp_stale"}`,
		`{"pro\u006dpt":"hello"}`,
		`{"com\u006dands":[],"input":"hello"}`,
		`{"input":"hello","messages":[{"role":"user","content":"ignored"}],"previous_response_id":"resp_keep"}`,
		`{"prompt":{"id":"pmpt_keep"}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			body := []byte(raw)
			want, wantChanged, wantErr := normalizeOpenAIResponsesLegacyIngressWithConfig(nil, body)
			for _, validated := range []bool{false, true} {
				got, changed, err := normalizeOpenAIResponsesLegacyIngressValidated(nil, body, validated)
				require.Equal(t, wantErr, err)
				require.Equal(t, wantChanged, changed)
				require.Equal(t, want, got)
			}
		})
	}
}

func TestNormalizeCompactionTriggerInputOrderValidatedEscapes(t *testing.T) {
	body := []byte(`{"previous_response_id":"resp_keep","input":[{"type":"compaction_\u0074rigger"},{"type":"message","content":"hello","sequence":9007199254740993},{"type":"compaction_trigger"}]}`)
	out, changed, err := normalizeCompactionTriggerInputOrderValidated(body, true)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, int64(2), gjson.GetBytes(out, "input.#").Int())
	require.Equal(t, "message", gjson.GetBytes(out, "input.0.type").String())
	require.Equal(t, "9007199254740993", gjson.GetBytes(out, "input.0.sequence").Raw)
	require.Equal(t, "compaction_trigger", gjson.GetBytes(out, "input.1.type").String())
	require.Equal(t, "resp_keep", gjson.GetBytes(out, "previous_response_id").String())
}

func TestOpenAIRequestBodyJSONValidationMarker(t *testing.T) {
	require.False(t, isOpenAIRequestBodyJSONValidated(nil))
	MarkOpenAIRequestBodyJSONValidated(nil)
	c := &gin.Context{}
	require.False(t, isOpenAIRequestBodyJSONValidated(c))
	c.Set(openAIRequestBodyJSONValidatedKey, "true")
	require.False(t, isOpenAIRequestBodyJSONValidated(c))
	c.Set(openAIRequestBodyJSONValidatedKey, false)
	require.False(t, isOpenAIRequestBodyJSONValidated(c))
	MarkOpenAIRequestBodyJSONValidated(c)
	require.True(t, isOpenAIRequestBodyJSONValidated(c))
}
