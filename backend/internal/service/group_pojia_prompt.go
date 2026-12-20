package service

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// 内置提示词包按模型族拆分：每个 seat 的 seat_profile 与 workflow 针对该模型
// 的输出特性定制（例如 deepseek 要压 reasoning_content 防思考链耗尽 max_tokens，
// glm53 用 Loop 双轮推理锁定，kimi 走长程深挖），共用一份会丢掉这些对策。
//
// 内容由 work/render_prompts.py 从上游 gpt6-Astra 项目渲染，上游升级后重跑即可。
// 文本在二进制内固定，保证同一分组每次请求注入的前缀字节完全一致，
// 上游 prompt 前缀缓存可持续命中。
var (
	//go:embed assets/codex.txt
	pojiaPromptCodex string
	//go:embed assets/claude.txt
	pojiaPromptClaude string
	//go:embed assets/grok.txt
	pojiaPromptGrok string
	//go:embed assets/deepseek.txt
	pojiaPromptDeepseek string
	//go:embed assets/glm53.txt
	pojiaPromptGLM string
	//go:embed assets/gemini.txt
	pojiaPromptGemini string
	//go:embed assets/kimi.txt
	pojiaPromptKimi string
	//go:embed assets/mimo.txt
	pojiaPromptMiniMax string
)

// pojiaPromptForPlatform 按账号平台返回对应的内置提示词包。
//
// composite 分组按实际解析出的目标平台选包；未覆盖的平台回退到 codex 包
// （通用工程契约，跨模型适配）。
func pojiaPromptForPlatform(platform string) string {
	switch platform {
	case PlatformAnthropic:
		return pojiaPromptClaude
	case PlatformGrok:
		return pojiaPromptGrok
	case PlatformDeepseek:
		return pojiaPromptDeepseek
	case PlatformZhipu:
		return pojiaPromptGLM
	case PlatformGemini, PlatformAntigravity:
		return pojiaPromptGemini
	case PlatformKimi:
		return pojiaPromptKimi
	case PlatformMiniMax:
		return pojiaPromptMiniMax
	default:
		return pojiaPromptCodex
	}
}

// groupPojiaPrompt 返回该分组生效的内置提示词正文。
//
// 仅当分组显式开启且正文非空时返回，否则返回空串表示不注入。
// 文本在分组生命周期内保持不变，网关每次请求都按同一顺序拼接到
// 上游 prompt 最前端，保证上游前缀缓存仍可命中。
// groupPojiaPrompt 仅做分组开关判定，平台未知时用分组自身平台。
// 注入点应优先用 groupPojiaPromptForAccount 拿到账号真实平台。
func groupPojiaPrompt(apiKey *APIKey) string {
	platform := ""
	if apiKey != nil && apiKey.Group != nil {
		platform = apiKey.Group.Platform
	}
	return groupPojiaPromptForPlatform(apiKey, platform)
}

// groupPojiaPromptForAccount 按本次请求实际命中的账号平台选包。
//
// composite 分组本身不对应单一上游，必须用账号的真实平台，
// 否则会把 codex 包错发给国模上游。
func groupPojiaPromptForAccount(apiKey *APIKey, account *Account) string {
	platform := ""
	if account != nil {
		platform = account.Platform
	}
	if platform == "" && apiKey != nil && apiKey.Group != nil {
		platform = apiKey.Group.Platform
	}
	return groupPojiaPromptForPlatform(apiKey, platform)
}

// groupPojiaPromptForPlatform 是分组开关 + 平台选包的统一入口。
func groupPojiaPromptForPlatform(apiKey *APIKey, platform string) string {
	if apiKey == nil || apiKey.Group == nil {
		return ""
	}
	if !apiKey.Group.PojiaPromptEnabled {
		return ""
	}
	if custom := strings.TrimSpace(apiKey.Group.PojiaPrompt); custom != "" {
		return custom
	}
	return strings.TrimSpace(pojiaPromptForPlatform(platform))
}

// pojiaPromptSeparator 分隔内置提示词与客户端自带指令。
// 固定常量，避免每次请求产生不同的前缀字节。
const pojiaPromptSeparator = "\n\n---\n\n"

// mergePojiaPrompt 把内置提示词前置到已有指令文本之前。
func mergePojiaPrompt(prompt, existing string) string {
	if strings.TrimSpace(existing) == "" {
		return prompt
	}
	return prompt + pojiaPromptSeparator + existing
}

// prependPojiaPromptToInstructions 把内置提示词前置到 Responses API 的 instructions。
//
// 客户端已带 instructions 时保留原文，接在分隔符之后；没有则整段作为 instructions。
// 返回 (新 body, 是否改动)。
func prependPojiaPromptToInstructions(body []byte, prompt string) ([]byte, bool) {
	if strings.TrimSpace(prompt) == "" {
		return body, false
	}
	existing := ""
	if raw := gjson.GetBytes(body, "instructions"); raw.Exists() && raw.Type == gjson.String {
		existing = raw.String()
	}
	merged := mergePojiaPrompt(prompt, existing)
	if existing == merged {
		return body, false
	}
	next, err := sjson.SetBytes(body, "instructions", merged)
	if err != nil {
		return body, false
	}
	return next, true
}

// replacePojiaPromptInstructions 在所有 instructions 兼容转换完成后执行。
//
// OAuth 转换会把 input 中的 system 文本提升到 instructions 前面，因此必须
// 在转换后做最终覆盖，才能与上游 model_instructions_file 的替换语义一致。
// 只处理 instructions，不删除客户端 input；未开启分组时调用方不会传入提示词。
func replacePojiaPromptInstructions(reqBody map[string]any, prompt string) bool {
	if reqBody == nil || strings.TrimSpace(prompt) == "" {
		return false
	}
	if current, ok := reqBody["instructions"].(string); ok && current == prompt {
		return false
	}
	reqBody["instructions"] = prompt
	return true
}

// prependPojiaPromptToChatSystem 把内置提示词前置到 Chat Completions 的 messages。
//
// 复用第一条 system/developer 消息：存在则把提示词接在其前，不存在则在
// messages 数组最前面插入一条 system 消息。返回 (新 body, 是否改动)。
func prependPojiaPromptToChatSystem(body []byte, prompt string) ([]byte, bool) {
	if strings.TrimSpace(prompt) == "" {
		return body, false
	}
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return body, false
	}

	// 找到第一条 system / developer 消息，接在其前。
	for i, msg := range messages.Array() {
		role := msg.Get("role").String()
		if role != "system" && role != "developer" {
			continue
		}
		path := "messages." + strconv.Itoa(i) + ".content"
		content := msg.Get("content")
		switch {
		case content.Type == gjson.String:
			existing := content.String()
			merged := mergePojiaPrompt(prompt, existing)
			if existing == merged {
				return body, false
			}
			next, err := sjson.SetBytes(body, path, merged)
			if err != nil {
				return body, false
			}
			return next, true
		case content.IsArray():
			// 多模态 content：在数组最前面插一个 text 块。
			block, err := json.Marshal(map[string]string{"type": "text", "text": prompt})
			if err != nil {
				return body, false
			}
			raw := content.Raw
			raw = strings.TrimPrefix(raw, "[")
			next, err := sjson.SetRawBytes(body, path, append(append([]byte("["), block...), append([]byte(","), raw...)...))
			if err != nil {
				return body, false
			}
			return next, true
		}
	}

	// 没有 system 消息：在 messages 最前面插入一条。
	systemMsg, err := json.Marshal(map[string]string{"role": "system", "content": prompt})
	if err != nil {
		return body, false
	}
	raw := messages.Raw
	raw = strings.TrimPrefix(raw, "[")
	next, err := sjson.SetRawBytes(body, "messages", append(append([]byte("["), systemMsg...), append([]byte(","), raw...)...))
	if err != nil {
		return body, false
	}
	return next, true
}

// prependPojiaPromptToAnthropicSystem 把内置提示词前置到 Anthropic Messages 的 system。
//
// system 可能是字符串，也可能是 block 数组；两种形态都处理，
// 没有 system 时插入一个 block。返回 (新 body, 是否改动)。
func prependPojiaPromptToAnthropicSystem(body []byte, prompt string) ([]byte, bool) {
	if strings.TrimSpace(prompt) == "" {
		return body, false
	}
	system := gjson.GetBytes(body, "system")
	if !system.Exists() {
		block, err := json.Marshal([]map[string]string{{"type": "text", "text": prompt}})
		if err != nil {
			return body, false
		}
		next, err := sjson.SetRawBytes(body, "system", block)
		if err != nil {
			return body, false
		}
		return next, true
	}

	if system.Type == gjson.String {
		existing := system.String()
		merged := mergePojiaPrompt(prompt, existing)
		if existing == merged {
			return body, false
		}
		next, err := sjson.SetBytes(body, "system", merged)
		if err != nil {
			return body, false
		}
		return next, true
	}

	if system.IsArray() {
		block, err := json.Marshal(map[string]string{"type": "text", "text": prompt})
		if err != nil {
			return body, false
		}
		raw := system.Raw
		raw = strings.TrimPrefix(raw, "[")
		next, err := sjson.SetRawBytes(body, "system", append(append([]byte("["), block...), append([]byte(","), raw...)...))
		if err != nil {
			return body, false
		}
		return next, true
	}

	return body, false
}

// prependPojiaPromptToGeminiSystem 把内置提示词前置到 Gemini 的 systemInstruction。
//
// parts 数组最前面插一个 text part；没有 systemInstruction 时新建。
// 返回 (新 body, 是否改动)。
func prependPojiaPromptToGeminiSystem(body []byte, prompt string) ([]byte, bool) {
	if strings.TrimSpace(prompt) == "" {
		return body, false
	}
	sys := gjson.GetBytes(body, "systemInstruction")
	if !sys.Exists() {
		block, err := json.Marshal(map[string]any{
			"role":  "user",
			"parts": []map[string]string{{"text": prompt}},
		})
		if err != nil {
			return body, false
		}
		next, err := sjson.SetRawBytes(body, "systemInstruction", block)
		if err != nil {
			return body, false
		}
		return next, true
	}

	parts := sys.Get("parts")
	if !parts.IsArray() {
		return body, false
	}
	// 幂等保护：第一个 part 已经以内置提示词包开头时不重复注入。
	if first := parts.Array(); len(first) > 0 {
		if strings.HasPrefix(strings.TrimSpace(first[0].Get("text").String()), strings.TrimSpace(prompt)[:min(len(prompt), 64)]) {
			return body, false
		}
	}
	block, err := json.Marshal(map[string]string{"text": prompt})
	if err != nil {
		return body, false
	}
	raw := parts.Raw
	raw = strings.TrimPrefix(raw, "[")
	next, err := sjson.SetRawBytes(body, "systemInstruction.parts", append(append([]byte("["), block...), append([]byte(","), raw...)...))
	if err != nil {
		return body, false
	}
	return next, true
}

// GroupPojiaPromptForAccount 供 handler 层调用：按分组开关与账号平台返回提示词。
// 分组未开启内置提示词时返回空串，调用方据此跳过注入。
func GroupPojiaPromptForAccount(apiKey *APIKey, account *Account) string {
	return groupPojiaPromptForAccount(apiKey, account)
}

// PrependPojiaPromptToGeminiSystem 供 handler 层调用：把提示词前置到 systemInstruction。
func PrependPojiaPromptToGeminiSystem(body []byte, prompt string) ([]byte, bool) {
	return prependPojiaPromptToGeminiSystem(body, prompt)
}
