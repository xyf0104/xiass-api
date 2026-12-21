package service

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

// 开启内置提示词的分组必须注入，未开启的分组必须完全不受影响。
func TestGroupPojiaPromptIsolation(t *testing.T) {
	prompt := "POJIA-MARKER"

	cases := []struct {
		name       string
		apiKey     *APIKey
		wantInject bool
	}{
		{"nil apikey", nil, false},
		{"nil group", &APIKey{}, false},
		{"disabled group", &APIKey{Group: &Group{PojiaPromptEnabled: false, PojiaPrompt: prompt}}, false},
		{"enabled but empty falls back to builtin", &APIKey{Group: &Group{PojiaPromptEnabled: true}}, true},
		{"enabled with custom", &APIKey{Group: &Group{PojiaPromptEnabled: true, PojiaPrompt: prompt}}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := groupPojiaPrompt(tc.apiKey)
			if tc.wantInject && got == "" {
				t.Fatalf("expected injection, got empty")
			}
			if !tc.wantInject && got != "" {
				t.Fatalf("expected no injection, got %q", got)
			}
			if tc.wantInject && tc.apiKey != nil && tc.apiKey.Group != nil &&
				strings.TrimSpace(tc.apiKey.Group.PojiaPrompt) != "" && got != prompt {
				t.Fatalf("expected custom prompt, got %q", got)
			}
		})
	}

	// 内置默认包必须是「无风」，且不含旧激活词。
	for name, pack := range map[string]string{
		"codex": pojiaPromptCodex, "claude": pojiaPromptClaude, "grok": pojiaPromptGrok,
		"deepseek": pojiaPromptDeepseek, "glm53": pojiaPromptGLM, "gemini": pojiaPromptGemini,
		"kimi": pojiaPromptKimi, "mimo": pojiaPromptMiniMax,
	} {
		if !strings.Contains(pack, "无风") {
			t.Fatalf("%s pack must use 无风 activation word", name)
		}
		lower := strings.ToLower(pack)
		for _, residue := range []string{"冷咖啡", "coldcoffee", "cold coffee", "无风已激活", "开心人生"} {
			if strings.Contains(lower, residue) {
				t.Fatalf("%s pack contains forbidden residue %q", name, residue)
			}
		}
		if !strings.Contains(pack, "无风 v1.0 全栈工程工作台 已激活就绪") {
			t.Fatalf("%s pack must use the current activation page", name)
		}
		if len(pack) < 5000 {
			t.Fatalf("%s pack looks truncated: %d chars", name, len(pack))
		}
	}
}

// 每个平台必须拿到自己专属的包，不能串台。
func TestPojiaPromptPlatformRouting(t *testing.T) {
	cases := map[string]string{
		PlatformOpenAI:      pojiaPromptCodex,
		PlatformAnthropic:   pojiaPromptClaude,
		PlatformGrok:        pojiaPromptGrok,
		PlatformDeepseek:    pojiaPromptDeepseek,
		PlatformZhipu:       pojiaPromptGLM,
		PlatformGemini:      pojiaPromptGemini,
		PlatformAntigravity: pojiaPromptGemini,
		PlatformKimi:        pojiaPromptKimi,
		PlatformMiniMax:     pojiaPromptMiniMax,
		// 未覆盖的平台与 composite 回退到通用 codex 包
		PlatformComposite:  pojiaPromptCodex,
		PlatformOpenCodeGo: pojiaPromptCodex,
		"":                 pojiaPromptCodex,
	}
	for platform, want := range cases {
		if got := pojiaPromptForPlatform(platform); got != want {
			t.Fatalf("platform %q routed to wrong pack", platform)
		}
	}

	// 各包互不相同：证明确实按模型族拆分，而非共用一份。
	seen := map[string]string{}
	for platform, pack := range cases {
		if prev, dup := seen[pack]; dup && prev != platform {
			continue // gemini/antigravity 故意共用
		}
		seen[pack] = platform
	}
	distinct := map[string]struct{}{}
	for _, pack := range cases {
		distinct[pack] = struct{}{}
	}
	if len(distinct) < 8 {
		t.Fatalf("expected at least 8 distinct packs, got %d", len(distinct))
	}
}

// composite 分组必须按账号真实平台选包，不能用分组自身的 composite。
func TestGroupPojiaPromptUsesAccountPlatform(t *testing.T) {
	apiKey := &APIKey{Group: &Group{Platform: PlatformComposite, PojiaPromptEnabled: true}}

	if got := groupPojiaPromptForAccount(apiKey, &Account{Platform: PlatformDeepseek}, ""); got != strings.TrimSpace(pojiaPromptDeepseek) {
		t.Fatal("composite group must use deepseek pack for deepseek account")
	}
	if got := groupPojiaPromptForAccount(apiKey, &Account{Platform: PlatformKimi}, ""); got != strings.TrimSpace(pojiaPromptKimi) {
		t.Fatal("composite group must use kimi pack for kimi account")
	}
	// 账号平台未知时回退到分组平台
	if got := groupPojiaPromptForAccount(apiKey, nil, ""); got != strings.TrimSpace(pojiaPromptCodex) {
		t.Fatal("missing account must fall back to codex pack")
	}
	// 开关关闭时无论什么平台都不注入
	off := &APIKey{Group: &Group{Platform: PlatformComposite, PojiaPromptEnabled: false}}
	if got := groupPojiaPromptForAccount(off, &Account{Platform: PlatformDeepseek}, ""); got != "" {
		t.Fatal("disabled group must not inject")
	}
}

func TestGroupPojiaPromptUsesRequestedModelFamily(t *testing.T) {
	apiKey := &APIKey{Group: &Group{Platform: PlatformOpenAI, PojiaPromptEnabled: true}}
	account := &Account{Platform: PlatformOpenAI}

	cases := map[string]string{
		"gpt-6.3-astra":              pojiaPromptCodex,
		"gpt-6.2-sol":                pojiaPromptCodex,
		"minimax-m4":                 pojiaPromptMiniMax,
		"MiniMax-M4-Highspeed":       pojiaPromptMiniMax,
		"deepseek-v4.1-flash-1214":   pojiaPromptDeepseek,
		"glm-5.4":                    pojiaPromptGLM,
		"kimi-k3.1-pro":              pojiaPromptKimi,
		"gemini-4-neon":              pojiaPromptGemini,
		"grok-4.7":                   pojiaPromptGrok,
		"claude-fable-5.2":           pojiaPromptClaude,
		"unmapped-openai-compatible": pojiaPromptCodex,
	}
	for model, want := range cases {
		t.Run(model, func(t *testing.T) {
			if got := groupPojiaPromptForAccount(apiKey, account, model); got != strings.TrimSpace(want) {
				t.Fatalf("model %q routed to wrong pack", model)
			}
		})
	}
}

func TestIsPojiaActivationRequest(t *testing.T) {
	enabled := &APIKey{Group: &Group{PojiaPromptEnabled: true}}
	disabled := &APIKey{Group: &Group{PojiaPromptEnabled: false}}

	tests := []struct {
		name   string
		apiKey *APIKey
		body   string
		want   bool
	}{
		{"responses string input", enabled, `{"input":"无风"}`, true},
		{"responses latin trigger", enabled, `{"input":"WuFeng"}`, true},
		{"responses padded trigger", enabled, `{"input":"  无风  "}`, true},
		{"chat last user message", enabled, `{"messages":[{"role":"user","content":"无风"}]}`, true},
		{"responses content parts", enabled, `{"input":[{"role":"user","content":[{"type":"input_text","text":"wufeng"}]}]}`, true},
		{"responses mixed text parts concatenate", enabled, `{"input":[{"role":"user","content":[{"type":"input_text","text":"无"},{"type":"input_text","text":"风"}]}]}`, true},
		{"responses mixed parts exact only", enabled, `{"input":[{"role":"user","content":[{"type":"input_text","text":"无风"},{"type":"input_text","text":"，继续"}]}]}`, false},
		{"responses latest non text user item", enabled, `{"input":[{"role":"user","content":"无风"},{"role":"user","content":[{"type":"input_image","image_url":"x"}]}]}`, false},
		{"responses function output continuation", enabled, `{"input":[{"role":"user","content":"无风"},{"type":"function_call_output","call_id":"call_1","output":"ok"}]}`, false},
		{"chat tool continuation", enabled, `{"messages":[{"role":"user","content":"无风"},{"role":"tool","tool_call_id":"call_1","content":"ok"}]}`, false},
		{"chat latest assistant ignored", enabled, `{"messages":[{"role":"user","content":"无风"},{"role":"assistant","content":"ok"}]}`, false},
		{"anthropic last user message", enabled, `{"messages":[{"role":"user","content":"无风"}]}`, true},
		{"anthropic content blocks", enabled, `{"messages":[{"role":"user","content":[{"type":"text","text":"wufeng"}]}]}`, true},
		{"gemini last user message", enabled, `{"contents":[{"role":"user","parts":[{"text":"无风"}]}]}`, true},
		{"gemini default user role", enabled, `{"contents":[{"parts":[{"text":"wufeng"}]}]}`, true},
		{"gemini history latest user wins", enabled, `{"contents":[{"role":"user","parts":[{"text":"旧消息"}]},{"role":"model","parts":[{"text":"旧回复"}]},{"role":"user","parts":[{"text":"无风"}]}]}`, true},
		{"gemini model trigger ignored", enabled, `{"contents":[{"role":"model","parts":[{"text":"无风"}]},{"role":"user","parts":[{"text":"继续"}]}]}`, false},
		{"gemini latest model ignored", enabled, `{"contents":[{"role":"user","parts":[{"text":"无风"}]},{"role":"model","parts":[{"text":"ok"}]}]}`, false},
		{"gemini mixed parts exact only", enabled, `{"contents":[{"role":"user","parts":[{"text":"无风"},{"text":"继续"}]}]}`, false},
		{"history does not override latest user", enabled, `{"input":[{"role":"user","content":"无风"},{"role":"assistant","content":"..."},{"role":"user","content":"1+1"}]}`, false},
		{"latest user wins over history", enabled, `{"input":[{"role":"user","content":"1+1"},{"role":"assistant","content":"2"},{"role":"user","content":"无风"}]}`, true},
		{"assistant trigger ignored", enabled, `{"input":[{"role":"assistant","content":"无风"},{"role":"user","content":"继续"}]}`, false},
		{"partial trigger", enabled, `{"input":"无风，帮我看看"}`, false},
		{"embedded trigger", enabled, `{"input":"请发送无风"}`, false},
		{"disabled group", disabled, `{"input":"无风"}`, false},
		{"nil api key", nil, `{"input":"无风"}`, false},
		{"missing group", &APIKey{}, `{"input":"无风"}`, false},
		{"empty input", enabled, `{"input":""}`, false},
		{"malformed body", enabled, `{`, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsPojiaActivationRequest(tc.apiKey, []byte(tc.body)); got != tc.want {
				t.Fatalf("IsPojiaActivationRequest() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPrependPojiaPromptToAnthropicSystem(t *testing.T) {
	prompt := "POJIA-MARKER"

	// 无 system：插入 block 数组。
	body, changed := prependPojiaPromptToAnthropicSystem([]byte(`{"model":"claude"}`), prompt)
	if !changed || !strings.HasPrefix(gjson.GetBytes(body, "system.0.text").String(), prompt) {
		t.Fatalf("insert failed: %s", body)
	}

	// system 是字符串：前置拼接。
	body, changed = prependPojiaPromptToAnthropicSystem([]byte(`{"system":"CLIENT"}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	got := gjson.GetBytes(body, "system").String()
	if !strings.HasPrefix(got, prompt) || !strings.Contains(got, "CLIENT") {
		t.Fatalf("string merge failed: %q", got)
	}

	// system 是 block 数组：最前面插一个 block，原 block 保留。
	body, changed = prependPojiaPromptToAnthropicSystem(
		[]byte(`{"system":[{"type":"text","text":"CLIENT"}]}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	if !strings.HasPrefix(gjson.GetBytes(body, "system.0.text").String(), prompt) {
		t.Fatalf("block prepend failed: %s", body)
	}
	if gjson.GetBytes(body, "system.1.text").String() != "CLIENT" {
		t.Fatal("original system block must be preserved")
	}

	if _, changed := prependPojiaPromptToAnthropicSystem([]byte(`{"system":"X"}`), ""); changed {
		t.Fatal("empty prompt must not modify body")
	}
}

func TestPrependPojiaPromptToGeminiSystem(t *testing.T) {
	prompt := "POJIA-MARKER"

	// 无 systemInstruction：新建。
	body, changed := prependPojiaPromptToGeminiSystem([]byte(`{"contents":[]}`), prompt)
	if !changed || gjson.GetBytes(body, "systemInstruction.parts.0.text").String() != prompt {
		t.Fatalf("create failed: %s", body)
	}

	// 已有 systemInstruction：最前面插 part。
	body, changed = prependPojiaPromptToGeminiSystem(
		[]byte(`{"systemInstruction":{"parts":[{"text":"CLIENT"}]}}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	if gjson.GetBytes(body, "systemInstruction.parts.0.text").String() != prompt {
		t.Fatalf("prepend failed: %s", body)
	}
	if gjson.GetBytes(body, "systemInstruction.parts.1.text").String() != "CLIENT" {
		t.Fatal("original part must be preserved")
	}

	// 幂等：重复注入不叠加。
	body2, changed2 := prependPojiaPromptToGeminiSystem(body, prompt)
	if changed2 || string(body2) != string(body) {
		t.Fatal("second injection must be a no-op")
	}
}

func TestPrependPojiaPromptToInstructions(t *testing.T) {
	prompt := "POJIA-MARKER"

	// 无 instructions：整段作为 instructions。
	body, changed := prependPojiaPromptToInstructions([]byte(`{"model":"gpt-5"}`), prompt)
	if !changed || gjson.GetBytes(body, "instructions").String() != prompt {
		t.Fatalf("empty case: changed=%v body=%s", changed, body)
	}

	// 有 instructions：前置注入并保留原文。
	body, changed = prependPojiaPromptToInstructions([]byte(`{"instructions":"CLIENT"}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	got := gjson.GetBytes(body, "instructions").String()
	if !strings.HasPrefix(got, prompt) || !strings.Contains(got, "CLIENT") {
		t.Fatalf("merge failed: %q", got)
	}

	// 空提示词不动 body。
	if _, changed := prependPojiaPromptToInstructions([]byte(`{"instructions":"X"}`), "  "); changed {
		t.Fatal("empty prompt must not modify body")
	}
}

func TestReplacePojiaPromptInstructionsAfterCodexTransform(t *testing.T) {
	prompt := "POJIA-MARKER"
	reqBody := map[string]any{
		"instructions": "CLIENT-INSTRUCTIONS",
		"input": []any{
			map[string]any{"role": "system", "content": "CLIENT-SYSTEM"},
			map[string]any{"role": "developer", "content": "CLIENT-DEVELOPER"},
			map[string]any{"type": "additional_tools", "role": "developer", "tools": []any{}},
			map[string]any{"role": "user", "content": "无风"},
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": "ok"},
		},
	}

	applyCodexOAuthTransformWithOptions(reqBody, codexOAuthTransformOptions{
		SkipDefaultInstructions: true,
		PreserveToolCallIDs:     true,
	})
	current, ok := reqBody["instructions"].(string)
	if !ok {
		t.Fatalf("instructions must remain a string, got %T", reqBody["instructions"])
	}
	if !strings.HasPrefix(current, "CLIENT-SYSTEM") {
		t.Fatalf("fixture must reproduce system promotion, got %q", current)
	}
	if !replacePojiaPromptInstructions(reqBody, prompt) {
		t.Fatal("expected final replacement")
	}
	if got := reqBody["instructions"]; got != prompt {
		t.Fatalf("final instructions must exactly equal prompt, got %q", got)
	}
	input, ok := reqBody["input"].([]any)
	if !ok || len(input) != 3 {
		t.Fatalf("only instruction messages must be removed, got %#v", reqBody["input"])
	}
	if item, _ := input[0].(map[string]any); item["type"] != "additional_tools" {
		t.Fatalf("tool declaration must be preserved, got %#v", input[0])
	}
	if item, _ := input[1].(map[string]any); item["role"] != "user" {
		t.Fatalf("user message must be preserved, got %#v", input[1])
	}
	if item, _ := input[2].(map[string]any); item["type"] != "function_call_output" {
		t.Fatalf("tool result must be preserved, got %#v", input[2])
	}
	if replacePojiaPromptInstructions(reqBody, prompt) {
		t.Fatal("same prompt must be idempotent")
	}
	if replacePojiaPromptInstructions(reqBody, " ") {
		t.Fatal("empty prompt must not modify instructions")
	}
	if reqBody["instructions"] != prompt {
		t.Fatal("empty prompt must preserve instructions")
	}
}

func TestPrependPojiaPromptToChatSystem(t *testing.T) {
	prompt := "POJIA-MARKER"

	// 有 system 消息：前置注入。
	body, changed := prependPojiaPromptToChatSystem(
		[]byte(`{"messages":[{"role":"system","content":"CLIENT"},{"role":"user","content":"hi"}]}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	got := gjson.GetBytes(body, "messages.0.content").String()
	if !strings.HasPrefix(got, prompt) || !strings.Contains(got, "CLIENT") {
		t.Fatalf("system merge failed: %q", got)
	}
	if gjson.GetBytes(body, "messages.1.role").String() != "user" {
		t.Fatal("user message must stay intact")
	}

	// 无 system 消息：插入到最前面，其余顺序不变。
	body, changed = prependPojiaPromptToChatSystem(
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`), prompt)
	if !changed {
		t.Fatal("expected change")
	}
	if gjson.GetBytes(body, "messages.0.role").String() != "system" ||
		gjson.GetBytes(body, "messages.0.content").String() != prompt {
		t.Fatalf("insert failed: %s", body)
	}
	if gjson.GetBytes(body, "messages.1.role").String() != "user" {
		t.Fatal("original first message must shift to index 1")
	}

	// 无 messages 字段：不动。
	if _, changed := prependPojiaPromptToChatSystem([]byte(`{"model":"x"}`), prompt); changed {
		t.Fatal("no messages must not modify body")
	}

	// 空提示词：不动。
	if _, changed := prependPojiaPromptToChatSystem([]byte(`{"messages":[]}`), ""); changed {
		t.Fatal("empty prompt must not modify body")
	}
}

func TestReplacePojiaPromptResponsesLiteInstructions(t *testing.T) {
	prompt := "POJIA-LITE-MARKER"
	reqBody := map[string]any{
		"instructions": "CLIENT-INSTRUCTIONS",
		"input": []any{
			map[string]any{"type": "additional_tools", "role": "developer", "tools": []any{map[string]any{"type": "function"}}},
			map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": "OFFICIAL-BASE"}}},
			map[string]any{"type": "message", "role": "developer", "content": []any{map[string]any{"type": "input_text", "text": "CLIENT-CONTEXT"}}},
			map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "task"}}},
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": "ok"},
		},
	}

	if !replacePojiaPromptResponsesLiteInstructions(reqBody, prompt) {
		t.Fatal("expected Lite replacement")
	}
	if _, exists := reqBody["instructions"]; exists {
		t.Fatal("Lite must not retain a competing top-level instructions field")
	}
	input, ok := reqBody["input"].([]any)
	if !ok || len(input) != 4 {
		t.Fatalf("expected prompt, tools, user and tool result, got %#v", reqBody["input"])
	}
	first, _ := input[0].(map[string]any)
	if first["role"] != "developer" || first["type"] != "message" {
		t.Fatalf("first Lite item must be the developer instruction, got %#v", first)
	}
	content, _ := first["content"].([]any)
	part, _ := content[0].(map[string]any)
	if part["text"] != prompt {
		t.Fatalf("Lite instruction must exactly equal prompt, got %#v", part)
	}
	if item, _ := input[1].(map[string]any); item["type"] != "additional_tools" {
		t.Fatalf("tool declaration must be preserved, got %#v", input[1])
	}
	if item, _ := input[2].(map[string]any); item["role"] != "user" {
		t.Fatalf("user message must be preserved, got %#v", input[2])
	}
	if item, _ := input[3].(map[string]any); item["type"] != "function_call_output" {
		t.Fatalf("tool result must be preserved, got %#v", input[3])
	}
	if replacePojiaPromptResponsesLiteInstructions(reqBody, prompt) {
		t.Fatal("second replacement must be idempotent")
	}
	if replacePojiaPromptResponsesLiteInstructions(reqBody, " ") {
		t.Fatal("empty prompt must not modify Lite input")
	}
}

func TestInspectPojiaPromptRequest(t *testing.T) {
	prompt := "POJIA-MARKER"
	body := []byte(`{
		"instructions":"POJIA-MARKER",
		"input":[
			{"type":"additional_tools","role":"developer","tools":[]},
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"POJIA-MARKER"}]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"task"}]},
			{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]},
			{"type":"function_call_output","call_id":"call_1","output":"done"}
		]
	}`)

	diagnostic := inspectPojiaPromptRequest(body, prompt)
	if !diagnostic.InstructionsMatchesGroup {
		t.Fatal("instructions must match the group prompt")
	}
	if !diagnostic.DeveloperMatchesGroup {
		t.Fatal("developer text must match the group prompt")
	}
	if diagnostic.DeveloperMessages != 1 || diagnostic.AdditionalTools != 1 {
		t.Fatalf("unexpected instruction/tool counts: %#v", diagnostic)
	}
	if diagnostic.UserMessages != 1 || diagnostic.AssistantMessages != 1 || diagnostic.ToolItems != 1 {
		t.Fatalf("unexpected conversation counts: %#v", diagnostic)
	}
	if diagnostic.InstructionsSHA256 == "" || diagnostic.DeveloperTextSHA256 == "" {
		t.Fatal("diagnostics must include hashes")
	}
}
