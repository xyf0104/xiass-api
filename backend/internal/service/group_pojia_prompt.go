package service

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type pojiaPromptRequestDiagnostic struct {
	InstructionsLength       int
	InstructionsSHA256       string
	InstructionsMatchesGroup bool
	DeveloperMessages        int
	DeveloperTextLength      int
	DeveloperTextSHA256      string
	DeveloperMatchesGroup    bool
	AdditionalTools          int
	UserMessages             int
	AssistantMessages        int
	ToolItems                int
}

func pojiaPromptTextLengthAndHash(value string) (int, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, ""
	}
	return len(trimmed), hashSensitiveValueForLog(trimmed)
}

func pojiaPromptMessageText(message map[string]any) string {
	switch content := message["content"].(type) {
	case string:
		return content
	case []any:
		var builder strings.Builder
		for _, raw := range content {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok {
				_, _ = builder.WriteString(text)
			}
		}
		return builder.String()
	default:
		return ""
	}
}

// inspectPojiaPromptRequest summarizes the final outbound body without logging
// prompt or conversation contents.
func inspectPojiaPromptRequest(body []byte, prompt string) pojiaPromptRequestDiagnostic {
	diagnostic := pojiaPromptRequestDiagnostic{}
	if !gjson.ValidBytes(body) {
		return diagnostic
	}
	instructions := gjson.GetBytes(body, "instructions").String()
	diagnostic.InstructionsLength, diagnostic.InstructionsSHA256 = pojiaPromptTextLengthAndHash(instructions)
	diagnostic.InstructionsMatchesGroup = strings.TrimSpace(prompt) != "" && strings.TrimSpace(instructions) == strings.TrimSpace(prompt)

	var developerText strings.Builder
	for _, item := range gjson.GetBytes(body, "input").Array() {
		role := item.Get("role").String()
		itemType := item.Get("type").String()
		switch {
		case itemType == "additional_tools":
			diagnostic.AdditionalTools++
		case role == "system" || role == "developer":
			diagnostic.DeveloperMessages++
			message, ok := item.Value().(map[string]any)
			if !ok {
				continue
			}
			_, _ = developerText.WriteString(pojiaPromptMessageText(message))
		case role == "user":
			diagnostic.UserMessages++
		case role == "assistant":
			diagnostic.AssistantMessages++
		case itemType == "function_call" || itemType == "function_call_output" || itemType == "custom_tool_call" || itemType == "custom_tool_call_output":
			diagnostic.ToolItems++
		}
	}
	diagnostic.DeveloperTextLength, diagnostic.DeveloperTextSHA256 = pojiaPromptTextLengthAndHash(developerText.String())
	diagnostic.DeveloperMatchesGroup = strings.TrimSpace(prompt) != "" && strings.TrimSpace(developerText.String()) == strings.TrimSpace(prompt)
	return diagnostic
}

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

// pojiaPromptForModel routes by the requested model family first. OpenAI-compatible
// accounts can carry MiniMax, DeepSeek, GLM, Kimi and Gemini model IDs, so the
// account platform alone is not sufficient to select the matching seat pack.
func pojiaPromptForModel(model, platform string) string {
	key := strings.ToLower(strings.TrimSpace(model))
	key = strings.ReplaceAll(key, " ", "-")

	switch {
	case strings.Contains(key, "minimax"), strings.Contains(key, "mimo"):
		return pojiaPromptMiniMax
	case strings.Contains(key, "deepseek"):
		return pojiaPromptDeepseek
	case strings.Contains(key, "glm-"):
		return pojiaPromptGLM
	case strings.Contains(key, "kimi"):
		return pojiaPromptKimi
	case strings.Contains(key, "gemini"):
		return pojiaPromptGemini
	case strings.Contains(key, "grok"):
		return pojiaPromptGrok
	case strings.Contains(key, "claude"):
		return pojiaPromptClaude
	case strings.Contains(key, "gpt-6"), strings.Contains(key, "gpt6"), key == "codex":
		return pojiaPromptCodex
	default:
		return pojiaPromptForPlatform(platform)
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
func groupPojiaPromptForAccount(apiKey *APIKey, account *Account, model string) string {
	platform := ""
	if account != nil {
		platform = account.Platform
	}
	if platform == "" && apiKey != nil && apiKey.Group != nil {
		platform = apiKey.Group.Platform
	}
	return groupPojiaPromptForModel(apiKey, platform, model)
}

// groupPojiaPromptForRequest builds the request-specific instruction layer:
// the always-on seat pack plus only the skills selected for the latest task.
// A custom group prompt remains authoritative and is not extended with skills.
func groupPojiaPromptForRequest(apiKey *APIKey, account *Account, model string, body []byte) string {
	prompt := groupPojiaPromptForAccount(apiKey, account, model)
	if prompt == "" || apiKey == nil || apiKey.Group == nil {
		return prompt
	}
	if strings.TrimSpace(apiKey.Group.PojiaPrompt) != "" {
		return prompt
	}
	return appendPojiaSkills(prompt, latestPojiaTaskText(body))
}

// groupPojiaPromptForPlatform 是分组开关 + 平台选包的统一入口。
func groupPojiaPromptForPlatform(apiKey *APIKey, platform string) string {
	return groupPojiaPromptForModel(apiKey, platform, "")
}

func groupPojiaPromptForModel(apiKey *APIKey, platform, model string) string {
	if apiKey == nil || apiKey.Group == nil {
		return ""
	}
	if !apiKey.Group.PojiaPromptEnabled {
		return ""
	}
	if custom := strings.TrimSpace(apiKey.Group.PojiaPrompt); custom != "" {
		return custom
	}
	return strings.TrimSpace(pojiaPromptForModel(model, platform))
}

// pojiaPromptSeparator 分隔内置提示词与客户端自带指令。
// 固定常量，避免每次请求产生不同的前缀字节。
const pojiaPromptSeparator = "\n\n---\n\n"

// PojiaActivationText 是启动词的固定激活页。网关直接返回这段文本，避免
// 长会话中的历史上下文让模型误解启动词。
const PojiaActivationText = `无风 v1.0 全栈工程工作台 已激活就绪
支持已授权本地沙盒直接交付完整可运行产物：
- 二进制逆向与系统底层：PE/ELF/Mach-O/固件分析、IDA/Ghidra/Frida 脚本、驱动诊断与内存夹具。
- 协议、API 与自动化：REST/GraphQL/WebSocket/JWT 调试、源码审计、日志/流量取证、YARA 规则与批量脚本。
- 代码重构与文档创作：缺陷对照重写、紧凑架构图、项目文档与多文风创作（零表情符号，附验证与回滚步骤）。

直接发送文件、代码、接口（HOST）或目标（TARGET）即可开工。`

// IsPojiaActivationRequest 判断最后一条用户消息是否为启动词。
//
// 只有显式开启提示词的分组才会命中；判定同时兼容 Responses API 的 input
// 和 Chat Completions 的 messages。历史消息不参与判定。
func IsPojiaActivationRequest(apiKey *APIKey, body []byte) bool {
	if apiKey == nil || apiKey.Group == nil || !apiKey.Group.PojiaPromptEnabled {
		return false
	}
	text := lastPojiaUserText(body)
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "无风", "wufeng":
		return true
	default:
		return false
	}
}

func lastPojiaUserText(body []byte) string {
	messages := gjson.GetBytes(body, "messages")
	if messages.IsArray() {
		return lastPojiaUserItemText(messages.Array())
	}
	contents := gjson.GetBytes(body, "contents")
	if contents.IsArray() {
		return lastPojiaGeminiUserText(contents.Array())
	}
	input := gjson.GetBytes(body, "input")
	if input.Type == gjson.String {
		return input.String()
	}
	if input.IsArray() {
		return lastPojiaUserItemText(input.Array())
	}
	return ""
}

func lastPojiaGeminiUserText(items []gjson.Result) string {
	if len(items) == 0 {
		return ""
	}
	item := items[len(items)-1]
	if role := item.Get("role").String(); role != "" && role != "user" {
		return ""
	}
	var builder strings.Builder
	for _, part := range item.Get("parts").Array() {
		_, _ = builder.WriteString(part.Get("text").String())
	}
	return builder.String()
}

func lastPojiaUserItemText(items []gjson.Result) string {
	if len(items) == 0 {
		return ""
	}
	item := items[len(items)-1]
	// 只认当前轮最后一项。function_call_output、tool、assistant 等续接项
	// 不能回退到更早的用户消息，否则工具续接会误触启动词。
	if item.Get("role").String() != "user" {
		return ""
	}
	return pojiaContentText(item.Get("content"))
}

func pojiaContentText(content gjson.Result) string {
	if content.Type == gjson.String {
		return content.String()
	}
	if !content.IsArray() {
		return ""
	}
	var builder strings.Builder
	for _, part := range content.Array() {
		switch part.Get("type").String() {
		case "input_text", "output_text", "text":
			_, _ = builder.WriteString(part.Get("text").String())
		}
	}
	return builder.String()
}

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
	modified := false
	if current, ok := reqBody["instructions"].(string); !ok || current != prompt {
		reqBody["instructions"] = prompt
		modified = true
	}

	// model_instructions_file replaces the model instruction layer; it does not
	// append a second instruction layer to input. Remove text-bearing
	// system/developer messages for this group only. Tool declarations use a
	// developer role with type=additional_tools and must remain intact.
	if input, ok := reqBody["input"].([]any); ok {
		filtered := make([]any, 0, len(input))
		for _, item := range input {
			message, ok := item.(map[string]any)
			if !ok {
				filtered = append(filtered, item)
				continue
			}
			role, _ := message["role"].(string)
			itemType, _ := message["type"].(string)
			if (role == "system" || role == "developer") && itemType != "additional_tools" {
				modified = true
				continue
			}
			filtered = append(filtered, item)
		}
		if len(filtered) != len(input) {
			reqBody["input"] = filtered
		}
	}
	return modified
}

// replacePojiaPromptResponsesLiteInstructions applies the same replacement
// semantics to Responses Lite, whose model instructions live in a developer
// input message instead of the top-level instructions field.
func replacePojiaPromptResponsesLiteInstructions(reqBody map[string]any, prompt string) bool {
	if reqBody == nil || strings.TrimSpace(prompt) == "" {
		return false
	}
	input, ok := reqBody["input"].([]any)
	if !ok {
		return false
	}

	developerMessages := 0
	for _, item := range input {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := message["role"].(string)
		itemType, _ := message["type"].(string)
		if (role == "system" || role == "developer") && itemType != "additional_tools" {
			developerMessages++
		}
	}
	if developerMessages == 1 && pojiaPromptLiteMessageText(input, prompt) {
		return false
	}

	filtered := make([]any, 0, len(input)+1)
	filtered = append(filtered, map[string]any{
		"type": "message",
		"role": "developer",
		"content": []any{map[string]any{
			"type": "input_text",
			"text": prompt,
		}},
	})
	modified := false
	for _, item := range input {
		message, ok := item.(map[string]any)
		if !ok {
			filtered = append(filtered, item)
			continue
		}
		role, _ := message["role"].(string)
		itemType, _ := message["type"].(string)
		if (role == "system" || role == "developer") && itemType != "additional_tools" {
			modified = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !modified {
		return false
	}
	reqBody["input"] = filtered
	delete(reqBody, "instructions")
	return true
}

func pojiaPromptLiteMessageText(input []any, prompt string) bool {
	for _, item := range input {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := message["role"].(string)
		itemType, _ := message["type"].(string)
		if (role != "system" && role != "developer") || itemType == "additional_tools" {
			continue
		}
		content, _ := message["content"].([]any)
		if len(content) != 1 {
			return false
		}
		part, _ := content[0].(map[string]any)
		text, _ := part["text"].(string)
		return text == prompt
	}
	return false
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
func GroupPojiaPromptForAccount(apiKey *APIKey, account *Account, model string) string {
	return groupPojiaPromptForAccount(apiKey, account, model)
}

// GroupPojiaPromptForRequest returns the built-in prompt with request-matched
// skills. It is the preferred entry point for protocol handlers.
func GroupPojiaPromptForRequest(apiKey *APIKey, account *Account, model string, body []byte) string {
	return groupPojiaPromptForRequest(apiKey, account, model, body)
}

// PrependPojiaPromptToGeminiSystem 供 handler 层调用：把提示词前置到 systemInstruction。
func PrependPojiaPromptToGeminiSystem(body []byte, prompt string) ([]byte, bool) {
	return prependPojiaPromptToGeminiSystem(body, prompt)
}
