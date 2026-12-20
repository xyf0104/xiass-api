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

	if got := groupPojiaPromptForAccount(apiKey, &Account{Platform: PlatformDeepseek}); got != strings.TrimSpace(pojiaPromptDeepseek) {
		t.Fatal("composite group must use deepseek pack for deepseek account")
	}
	if got := groupPojiaPromptForAccount(apiKey, &Account{Platform: PlatformKimi}); got != strings.TrimSpace(pojiaPromptKimi) {
		t.Fatal("composite group must use kimi pack for kimi account")
	}
	// 账号平台未知时回退到分组平台
	if got := groupPojiaPromptForAccount(apiKey, nil); got != strings.TrimSpace(pojiaPromptCodex) {
		t.Fatal("missing account must fall back to codex pack")
	}
	// 开关关闭时无论什么平台都不注入
	off := &APIKey{Group: &Group{Platform: PlatformComposite, PojiaPromptEnabled: false}}
	if got := groupPojiaPromptForAccount(off, &Account{Platform: PlatformDeepseek}); got != "" {
		t.Fatal("disabled group must not inject")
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
			map[string]any{"role": "user", "content": "无风"},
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
