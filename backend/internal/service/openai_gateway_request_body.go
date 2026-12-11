package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (s *OpenAIGatewayService) validateUpstreamBaseURL(raw string) (string, error) {
	normalized, err := s.validateOutboundURL(raw)
	if err != nil {
		return "", fmt.Errorf("invalid base_url: %w", err)
	}
	return normalized, nil
}

func (s *OpenAIGatewayService) validateOutboundURL(raw string) (string, error) {
	if s == nil || s.cfg == nil {
		return urlvalidator.ValidateURLFormat(raw, false)
	}
	if !s.cfg.Security.URLAllowlist.Enabled {
		return urlvalidator.ValidateURLFormat(raw, s.cfg.Security.URLAllowlist.AllowInsecureHTTP)
	}
	return urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{
		AllowedHosts:     s.cfg.Security.URLAllowlist.UpstreamHosts,
		RequireAllowlist: true,
		AllowPrivate:     s.cfg.Security.URLAllowlist.AllowPrivateHosts,
	})
}

// buildOpenAIResponsesURL 组装 OpenAI Responses 端点。
// - base 以 /v1 结尾：追加 /responses
// - base 以其他版本段结尾（如 /v4）：追加 /responses
// - base 已是 /responses：原样返回
// - 其他情况：追加 /v1/responses
func buildOpenAIResponsesURL(base string) string {
	return buildOpenAIEndpointURL(base, "/v1/responses")
}

// buildOpenAIResponsesURLForPlatform 组装 Responses 端点（平台感知）。
// DeepSeek 官方 Responses 端点为 /responses（无 /v1 前缀，适配 Codex）；
// 其余平台维持 /v1/responses。
func buildOpenAIResponsesURLForPlatform(platform string, base string) string {
	if platform == PlatformDeepseek {
		return buildOpenAIEndpointURL(base, "/responses")
	}
	return buildOpenAIResponsesURL(base)
}

const openAIRequestBodyJSONValidatedKey = "openai_request_body_json_validated"

// MarkOpenAIRequestBodyJSONValidated records the ingress JSON syntax check so
// downstream normalization can skip redundant validation of the same body.
func MarkOpenAIRequestBodyJSONValidated(c *gin.Context) {
	if c != nil {
		c.Set(openAIRequestBodyJSONValidatedKey, true)
	}
}

func isOpenAIRequestBodyJSONValidated(c *gin.Context) bool {
	if c == nil {
		return false
	}
	value, _ := c.Get(openAIRequestBodyJSONValidatedKey)
	validated, _ := value.(bool)
	return validated
}

func shouldPreserveOpenAIResponsesNoneReasoningEffort(account *Account) bool {
	if account == nil {
		return false
	}
	if account.IsOpenAIPassthroughEnabled() || account.IsOpenAIOAuthLike() {
		return true
	}
	if !account.IsOpenAIApiKey() {
		return false
	}
	baseURL := strings.TrimSpace(account.GetCredential("base_url"))
	return baseURL == "" || isOfficialOpenAIModelsBaseURL(baseURL)
}

// Codex advertises "none" for visible non-reasoning models. Compatible
// upstreams often reject that catalog-only placeholder, while official OpenAI
// and explicit passthrough accounts must retain the client's request verbatim.
func filterOpenAIResponsesNoneReasoningEffortForAccount(account *Account, body []byte) ([]byte, error) {
	if len(body) == 0 || shouldPreserveOpenAIResponsesNoneReasoningEffort(account) {
		return body, nil
	}
	mayEscape := JSONMayEscapePlainASCII(body)
	seenReasoning := !bytes.Contains(body, []byte(`"reasoning"`)) && !mayEscape
	seenNestedEffort := seenReasoning
	seenReasoningEffort := !bytes.Contains(body, []byte(`"reasoning_effort"`)) && !mayEscape
	if seenReasoning && seenReasoningEffort {
		return body, nil
	}

	root := parseRawJSONView(body)
	if !root.IsObject() {
		return body, nil
	}
	var reasoning, effortVal, reasoningEffort gjson.Result
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "reasoning":
			if !seenReasoning {
				reasoning = value
				seenReasoning = true
			}
			if !seenNestedEffort {
				if v := value.Get("effort"); v.Exists() {
					effortVal = v
					seenNestedEffort = true
				}
			}
		case "reasoning_effort":
			if !seenReasoningEffort {
				reasoningEffort = value
				seenReasoningEffort = true
			}
		}
		return !seenReasoning || !seenNestedEffort || !seenReasoningEffort
	})

	dropNestedNone := effortVal.Type == gjson.String && strings.EqualFold(strings.TrimSpace(effortVal.String()), "none")
	dropTopNone := reasoningEffort.Type == gjson.String && strings.EqualFold(strings.TrimSpace(reasoningEffort.String()), "none")
	dropEmptyReasoning := reasoning.IsObject() && !gjsonObjectHasMembers(reasoning)
	if !dropNestedNone && !dropTopNone && !dropEmptyReasoning {
		return body, nil
	}

	out := body
	if dropNestedNone {
		next, err := sjson.DeleteBytes(out, "reasoning.effort")
		if err != nil {
			return body, fmt.Errorf("strip reasoning.effort none placeholder: %w", err)
		}
		out = next
	}
	if dropTopNone {
		next, err := sjson.DeleteBytes(out, "reasoning_effort")
		if err != nil {
			return body, fmt.Errorf("strip reasoning_effort none placeholder: %w", err)
		}
		out = next
	}
	if r := parseRawJSONView(out).Get("reasoning"); r.IsObject() && !gjsonObjectHasMembers(r) {
		next, err := sjson.DeleteBytes(out, "reasoning")
		if err != nil {
			return body, fmt.Errorf("strip empty reasoning object: %w", err)
		}
		out = next
	}
	return out, nil
}

func gjsonObjectHasMembers(value gjson.Result) bool {
	if !value.IsObject() {
		return false
	}
	has := false
	value.ForEach(func(_, _ gjson.Result) bool {
		has = true
		return false
	})
	return has
}

func gjsonArrayHasElements(value gjson.Result) bool {
	if !value.IsArray() {
		return false
	}
	has := false
	value.ForEach(func(_, _ gjson.Result) bool {
		has = true
		return false
	})
	return has
}

func deleteOpenAIResponsesNoneReasoningEffortFromObject(account *Account, body map[string]any) {
	if body == nil || shouldPreserveOpenAIResponsesNoneReasoningEffort(account) {
		return
	}
	if effort, ok := body["reasoning_effort"].(string); ok && strings.EqualFold(strings.TrimSpace(effort), "none") {
		delete(body, "reasoning_effort")
	}
	reasoning, ok := body["reasoning"].(map[string]any)
	if !ok {
		return
	}
	if effort, ok := reasoning["effort"].(string); ok && strings.EqualFold(strings.TrimSpace(effort), "none") {
		delete(reasoning, "effort")
	}
	if len(reasoning) == 0 {
		delete(body, "reasoning")
	}
}

// normalizeDeepSeekResponsesRequestBody adapts stateless native Responses
// endpoints. DeepSeek and Kimi reject server-side state fields.
func normalizeDeepSeekResponsesRequestBody(account *Account, body []byte) ([]byte, error) {
	if account == nil {
		return body, nil
	}
	applyStateless := account.UsesNativeCNResponses()
	applyImages := targetsDeepSeekAPIHost(account)
	if !applyStateless && !applyImages {
		return body, nil
	}
	if applyStateless && gjson.GetBytes(body, "conversation").Type != gjson.Null {
		return body, &openAIResponsesStatelessFieldError{field: "conversation"}
	}
	normalized := body
	if applyStateless {
		patched, err := sjson.SetBytes(normalized, "store", false)
		if err != nil {
			return body, fmt.Errorf("force responses store=false: %w", err)
		}
		normalized = patched
		if stripped, err := sjson.DeleteBytes(normalized, "previous_response_id"); err == nil {
			normalized = stripped
		}
	}

	var requestBody map[string]any
	if err := decodeOpenAIJSONUseNumber(normalized, &requestBody); err != nil {
		return normalized, nil
	}
	input, exists := requestBody["input"]
	if !exists {
		return normalized, nil
	}
	changed := false
	liftedInput, lifted := apicompat.LiftResponsesToolOutputMedia(input)
	if lifted {
		requestBody["input"] = liftedInput
		input = liftedInput
		changed = true
	}
	if applyImages {
		if aliasedInput, aliased := aliasDeepSeekResponsesInputImages(input); aliased {
			requestBody["input"] = aliasedInput
			changed = true
		}
	}
	if !changed {
		return normalized, nil
	}
	rebuilt, err := marshalOpenAIUpstreamJSON(requestBody)
	if err != nil {
		return normalized, nil
	}
	normalized = rebuilt
	return normalized, nil
}

// openAIResponsesStatelessFieldError 标记请求体携带无状态 Responses 端点不支持
// 的服务端状态字段（如 conversation）。网关必须把它应答为 400
// invalid_request_error，不得向上游转发，也不得触发账号 failover。
type openAIResponsesStatelessFieldError struct {
	field string
}

func (e *openAIResponsesStatelessFieldError) Error() string {
	return fmt.Sprintf(
		"%s is not supported on this stateless /responses endpoint: omit it and send the full input with store=false",
		e.field,
	)
}

// respondOpenAIStatelessFieldError 按 stripOpenAIResponsesInputNamespaces 的先例
// 把无状态端点不支持的字段应答为 400 invalid_request_error（由服务层写出响应，
// handler 侧 ensureForwardErrorResponse 检测到响应已提交便不再追加 fallback）。
// 写前 MarkResponseCommitted 与 cyber_policy / grok content 拒绝及 ollama_cloud
// 定价预检 400 同款：本 400 的错误消息（"%s is not supported ..."）不在
// openAIForwardErrorAlreadyCommunicated 识别的消息前缀里，不置位的话 handler 会因
// Writer 已写出而向 JSON body 尾部追加 SSE 终止帧，污染响应体。
func respondOpenAIStatelessFieldError(c *gin.Context, statelessErr *openAIResponsesStatelessFieldError) {
	if c == nil {
		return
	}
	writeServiceLocalInvalidRequestResponse(c, statelessErr.Error())
}

func aliasDeepSeekResponsesInputImages(input any) (any, bool) {
	items, ok := asDeepSeekResponsesSlice(input)
	if !ok {
		return input, false
	}
	changed := false
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if aliasDeepSeekResponsesImagePart(item) {
			items[i] = item
			changed = true
		}
		for _, key := range []string{"content", "output"} {
			if rewritten, did := aliasDeepSeekResponsesContent(item[key]); did {
				item[key] = rewritten
				changed = true
			}
		}
	}
	if !changed {
		return input, false
	}
	return items, changed
}

func aliasDeepSeekResponsesContent(content any) (any, bool) {
	parts, ok := asDeepSeekResponsesSlice(content)
	if !ok {
		return content, false
	}
	changed := false
	for _, raw := range parts {
		if part, ok := raw.(map[string]any); ok && aliasDeepSeekResponsesImagePart(part) {
			changed = true
		}
	}
	if !changed {
		return content, false
	}
	return parts, true
}

func aliasDeepSeekResponsesImagePart(part map[string]any) bool {
	typ := strings.TrimSpace(stringValue(part["type"]))
	if typ != "input_image" && typ != "image_url" && typ != "image" {
		return false
	}
	urlValue := extractDeepSeekResponsesImageURL(part)
	if urlValue == "" {
		return false
	}
	changed := typ != "input_image"
	part["type"] = "input_image"
	if current, ok := part["image_url"].(string); !ok || strings.TrimSpace(current) != urlValue {
		part["image_url"] = urlValue
		changed = true
	}
	if _, exists := part["url"]; exists {
		delete(part, "url")
		changed = true
	}
	return changed
}

func extractDeepSeekResponsesImageURL(part map[string]any) string {
	if imageURL := deepSeekResponsesURLValue(part["image_url"]); imageURL != "" {
		return imageURL
	}
	if imageURL := deepSeekResponsesURLValue(part["url"]); imageURL != "" {
		return imageURL
	}
	if imageURL := deepSeekResponsesURLValue(part["image"]); imageURL != "" {
		return imageURL
	}
	source, ok := part["source"].(map[string]any)
	if !ok {
		return ""
	}
	if imageURL := deepSeekResponsesURLValue(source["url"]); imageURL != "" {
		return imageURL
	}
	data := strings.TrimSpace(stringValue(source["data"]))
	if data == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(data), "data:") {
		return data
	}
	mediaType := strings.TrimSpace(stringValue(source["media_type"]))
	if mediaType == "" {
		mediaType = "image/png"
	}
	return "data:" + mediaType + ";base64," + data
}

func deepSeekResponsesURLValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		if imageURL := strings.TrimSpace(stringValue(typed["url"])); imageURL != "" {
			return imageURL
		}
		return strings.TrimSpace(stringValue(typed["image_url"]))
	default:
		return ""
	}
}

func asDeepSeekResponsesSlice(value any) ([]any, bool) {
	switch items := value.(type) {
	case []any:
		return items, true
	case []map[string]any:
		out := make([]any, len(items))
		for i := range items {
			out[i] = items[i]
		}
		return out, true
	default:
		return nil, false
	}
}

const OpenAIContextUnavailableCode = "context_unavailable"
const OpenAIContextUnavailableMessage = "Encrypted conversation context is unavailable. Restore the full conversation history before retrying; the gateway will not discard compacted history."

var ErrOpenAIContextUnavailable = errors.New("encrypted conversation context is unavailable")

// Compaction replaces semantic history. Neither remaining messages nor a summary
// field prove that the caller supplied a complete, portable alternative.
func hasOpenAIEncryptedCompaction(reqBody map[string]any) bool {
	check := func(item any) bool {
		m, ok := item.(map[string]any)
		if !ok {
			return false
		}
		kind, _ := m["type"].(string)
		_, encrypted := m["encrypted_content"]
		return encrypted && (strings.TrimSpace(kind) == "compaction" || strings.TrimSpace(kind) == "compaction_summary")
	}
	switch input := reqBody["input"].(type) {
	case []any:
		for _, item := range input {
			if check(item) {
				return true
			}
		}
	case []map[string]any:
		for _, item := range input {
			if check(item) {
				return true
			}
		}
	case map[string]any:
		return check(input)
	}
	return false
}

func isOpenAIEncryptedCompactionRaw(item gjson.Result) bool {
	kind := strings.TrimSpace(item.Get("type").String())
	return (kind == "compaction" || kind == "compaction_summary") && item.Get("encrypted_content").Exists()
}

func hasOpenAIEncryptedCompactionRaw(body []byte) bool {
	input := gjson.GetBytes(body, "input")
	if input.IsObject() {
		return isOpenAIEncryptedCompactionRaw(input)
	}
	found := false
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			found = isOpenAIEncryptedCompactionRaw(item)
			return !found
		})
	}
	return found
}

func openAIContextUnavailableFrame() []byte {
	frame, _ := json.Marshal(gin.H{"type": "error", "error": gin.H{
		"type": "invalid_request_error", "code": OpenAIContextUnavailableCode,
		"message": OpenAIContextUnavailableMessage, "param": "input",
	}})
	return frame
}

func isOpenAIInvalidEncryptedContentEvent(body []byte) bool {
	return extractUpstreamErrorCode(body) == openAIWSFallbackReasonInvalidEncryptedContent ||
		gjson.GetBytes(body, "response.error.code").String() == openAIWSFallbackReasonInvalidEncryptedContent
}

// WriteOpenAIContextUnavailableResponse reports a terminal, non-failover error.
func WriteOpenAIContextUnavailableResponse(c *gin.Context) {
	if c == nil || c.Writer == nil {
		return
	}
	setOpsUpstreamError(c, http.StatusBadRequest, OpenAIContextUnavailableMessage, "")
	if c.Writer.Written() {
		_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: %s\n\n", openAIContextUnavailableFrame())
		c.Writer.Flush()
		return
	}
	c.Data(http.StatusBadRequest, "application/json", openAIContextUnavailableFrame())
}

func trimOpenAIEncryptedReasoningItems(reqBody map[string]any) bool {
	if len(reqBody) == 0 || hasOpenAIEncryptedCompaction(reqBody) {
		return false
	}

	inputValue, has := reqBody["input"]
	if !has {
		return false
	}

	switch input := inputValue.(type) {
	case []any:
		filtered := input[:0]
		changed := false
		for _, item := range input {
			nextItem, itemChanged, keep := sanitizeEncryptedReasoningInputItem(item)
			if itemChanged {
				changed = true
			}
			if !keep {
				continue
			}
			filtered = append(filtered, nextItem)
		}
		if !changed {
			return false
		}
		if len(filtered) == 0 {
			delete(reqBody, "input")
			return true
		}
		reqBody["input"] = filtered
		return true
	case []map[string]any:
		filtered := input[:0]
		changed := false
		for _, item := range input {
			nextItem, itemChanged, keep := sanitizeEncryptedReasoningInputItem(item)
			if itemChanged {
				changed = true
			}
			if !keep {
				continue
			}
			nextMap, ok := nextItem.(map[string]any)
			if !ok {
				filtered = append(filtered, item)
				continue
			}
			filtered = append(filtered, nextMap)
		}
		if !changed {
			return false
		}
		if len(filtered) == 0 {
			delete(reqBody, "input")
			return true
		}
		reqBody["input"] = filtered
		return true
	case map[string]any:
		nextItem, changed, keep := sanitizeEncryptedReasoningInputItem(input)
		if !changed {
			return false
		}
		if !keep {
			delete(reqBody, "input")
			return true
		}
		nextMap, ok := nextItem.(map[string]any)
		if !ok {
			return false
		}
		reqBody["input"] = nextMap
		return true
	default:
		return false
	}
}

func sanitizeEncryptedReasoningInputItem(item any) (next any, changed bool, keep bool) {
	inputItem, ok := item.(map[string]any)
	if !ok {
		return item, false, true
	}

	itemType, _ := inputItem["type"].(string)
	switch strings.TrimSpace(itemType) {
	case "compaction", "compaction_summary":
		// Defense in depth for lineage/replay callers: never erase semantic history.
		return item, false, true
	case "reasoning":
	default:
		return item, false, true
	}

	if _, has := inputItem["encrypted_content"]; has {
		delete(inputItem, "encrypted_content")
		changed = true
	}

	// xAI 422: "content": null 导致 untagged enum 反序列化失败
	if v, has := inputItem["content"]; has && v == nil {
		delete(inputItem, "content")
		changed = true
	}

	if !changed {
		return item, false, true
	}
	if len(inputItem) == 1 {
		return nil, true, false
	}
	return inputItem, true, true
}

// SanitizeOpenAICrossModeFailoverReasoning derives a failover attempt body from
// the canonical request body by dropping provider-specific encrypted reasoning
// input items in full (encrypted_content plus the coupled id/summary shape).
//
// This is the proactive counterpart to the reactive same-account
// invalid_encrypted_content recovery in Forward: when a failover switches from an
// OpenAI passthrough account (which forwards upstream-native encrypted reasoning,
// e.g. Kiro) to a non-passthrough account (e.g. Bedrock Mantle) that rejects the
// provider-specific reasoning IDs/shape, the whole reasoning item must go before
// the request reaches the new upstream. Unlike trimOpenAIEncryptedReasoningItems,
// which only strips the encrypted_content / null-content fields while preserving
// the reasoning item's id and summary, this drops the entire item.
//
// The input slice is treated as immutable and is never mutated; a distinct slice
// is returned only when changed is true. Encrypted compaction cannot be dropped
// without a proven full history, so those requests return a terminal error.
func SanitizeOpenAICrossModeFailoverReasoning(body []byte) (sanitized []byte, changed bool, err error) {
	if hasOpenAIEncryptedCompactionRaw(body) {
		return body, false, ErrOpenAIContextUnavailable
	}
	if len(body) == 0 {
		return body, false, nil
	}
	if !parseRawJSONView(body).Get("input").Exists() {
		return body, false, nil
	}
	var decoded map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return body, false, fmt.Errorf("decode cross-mode failover body: %w", err)
	}
	if !dropOpenAIEncryptedReasoningInputItems(decoded) {
		return body, false, nil
	}
	out, marshalErr := marshalOpenAIUpstreamJSON(decoded)
	if marshalErr != nil {
		return body, false, fmt.Errorf("serialize cross-mode failover body: %w", marshalErr)
	}
	return out, true, nil
}

// dropOpenAIEncryptedReasoningInputItems removes encrypted reasoning items with
// their coupled id and summary, but refuses requests carrying compaction. Contrast
// with trimOpenAIEncryptedReasoningItems, which only strips fields while keeping
// the reasoning item skeleton.
func dropOpenAIEncryptedReasoningInputItems(reqBody map[string]any) bool {
	if len(reqBody) == 0 || hasOpenAIEncryptedCompaction(reqBody) {
		return false
	}
	inputValue, has := reqBody["input"]
	if !has {
		return false
	}
	switch input := inputValue.(type) {
	case []any:
		filtered := input[:0]
		changed := false
		for _, item := range input {
			if isOpenAIEncryptedReasoningInputItem(item) {
				changed = true
				continue
			}
			filtered = append(filtered, item)
		}
		if !changed {
			return false
		}
		if len(filtered) == 0 {
			delete(reqBody, "input")
			return true
		}
		reqBody["input"] = filtered
		return true
	case []map[string]any:
		filtered := input[:0]
		changed := false
		for _, item := range input {
			if isOpenAIEncryptedReasoningInputItem(item) {
				changed = true
				continue
			}
			filtered = append(filtered, item)
		}
		if !changed {
			return false
		}
		if len(filtered) == 0 {
			delete(reqBody, "input")
			return true
		}
		reqBody["input"] = filtered
		return true
	case map[string]any:
		if isOpenAIEncryptedReasoningInputItem(input) {
			delete(reqBody, "input")
			return true
		}
		return false
	default:
		return false
	}
}

func isOpenAIEncryptedReasoningInputItem(item any) bool {
	inputItem, ok := item.(map[string]any)
	if !ok {
		return false
	}
	itemType, _ := inputItem["type"].(string)
	switch strings.TrimSpace(itemType) {
	case "reasoning", "compaction", "compaction_summary":
	default:
		return false
	}
	_, has := inputItem["encrypted_content"]
	return has
}

// stripOpenAIInvalidMessageInputIDs removes message IDs which do not satisfy
// the upstream Responses input schema. Older Codex clients can replay response
// output IDs such as resp_..._msg as input message IDs, while the ChatGPT
// endpoint accepts only msg_ message identifiers. Message IDs are optional in
// input history, so dropping the invalid ID preserves the conversation content
// without sending an invalid reference upstream.
func stripOpenAIInvalidMessageInputIDs(body []byte) (sanitized []byte, changed bool, err error) {
	if len(body) == 0 || !gjson.GetBytes(body, "input").Exists() {
		return body, false, nil
	}
	if !hasOpenAIInvalidMessageInputID(body) {
		return body, false, nil
	}

	var decoded map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return body, false, fmt.Errorf("decode passthrough continuation body: %w", err)
	}
	if !stripOpenAIInvalidMessageInputIDsFromBody(decoded) {
		return body, false, nil
	}
	out, marshalErr := marshalOpenAIUpstreamJSON(decoded)
	if marshalErr != nil {
		return body, false, fmt.Errorf("serialize passthrough continuation body: %w", marshalErr)
	}
	return out, true, nil
}

func hasOpenAIInvalidMessageInputID(body []byte) bool {
	input := gjson.GetBytes(body, "input")
	if !input.Exists() {
		return false
	}
	containsInvalidID := false
	inspect := func(item gjson.Result) bool {
		if item.Get("type").String() != "message" {
			return true
		}
		id := strings.TrimSpace(item.Get("id").String())
		if id != "" && !strings.HasPrefix(id, "msg_") {
			containsInvalidID = true
			return false
		}
		return true
	}
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool { return inspect(item) })
		return containsInvalidID
	}
	inspect(input)
	return containsInvalidID
}

func stripOpenAIInvalidMessageInputIDsFromBody(reqBody map[string]any) bool {
	if len(reqBody) == 0 {
		return false
	}
	inputValue, has := reqBody["input"]
	if !has {
		return false
	}

	changed := false
	strip := func(item any) {
		inputItem, ok := item.(map[string]any)
		if !ok {
			return
		}
		itemType, _ := inputItem["type"].(string)
		if strings.TrimSpace(itemType) != "message" {
			return
		}
		id, ok := inputItem["id"].(string)
		if !ok || strings.HasPrefix(strings.TrimSpace(id), "msg_") {
			return
		}
		delete(inputItem, "id")
		changed = true
	}

	switch input := inputValue.(type) {
	case []any:
		for _, item := range input {
			strip(item)
		}
	case []map[string]any:
		for _, item := range input {
			strip(item)
		}
	case map[string]any:
		strip(input)
	}
	return changed
}

// IsOpenAIResponsesCompactPath reports whether a request targets the legacy
// /responses/compact endpoint, including forwardable subpaths.
func IsOpenAIResponsesCompactPath(c *gin.Context) bool {
	return isOpenAIResponsesCompactPath(c)
}

func IsOpenAIResponsesCompactPathForTest(c *gin.Context) bool {
	return IsOpenAIResponsesCompactPath(c)
}

func OpenAICompactSessionSeedKeyForTest() string {
	return openAICompactSessionSeedKey
}

func NormalizeOpenAICompactRequestBodyForTest(body []byte) ([]byte, bool, error) {
	return normalizeOpenAICompactRequestBody(body)
}

func isOpenAIResponsesCompactPath(c *gin.Context) bool {
	suffix := strings.TrimSpace(openAIResponsesRequestPathSuffix(c))
	return suffix == "/compact" || strings.HasPrefix(suffix, "/compact/")
}

func normalizeOpenAICompactRequestBody(body []byte) ([]byte, bool, error) {
	if len(body) == 0 {
		return body, false, nil
	}

	normalized := []byte(`{}`)
	// Keep the current Codex /compact schema while still dropping request-scoped
	// fields such as prompt_cache_key, store, and stream.
	for _, field := range []string{
		"model",
		"input",
		"instructions",
		"tools",
		"parallel_tool_calls",
		"reasoning",
		"text",
		"previous_response_id",
	} {
		value := gjson.GetBytes(body, field)
		if !value.Exists() {
			continue
		}
		next, err := sjson.SetRawBytes(normalized, field, []byte(value.Raw))
		if err != nil {
			return body, false, fmt.Errorf("normalize compact body %s: %w", field, err)
		}
		normalized = next
	}
	if next, removed, err := normalizeOpenAIParallelToolCallsWithoutTools(normalized, false); err != nil {
		return body, false, err
	} else if removed {
		normalized = next
	}

	if bytes.Equal(bytes.TrimSpace(body), bytes.TrimSpace(normalized)) {
		return body, false, nil
	}
	return normalized, true, nil
}

func normalizeOpenAIParallelToolCallsWithoutTools(body []byte, responsesLite bool) ([]byte, bool, error) {
	if responsesLite {
		return body, false, nil
	}
	parallel := gjson.GetBytes(body, "parallel_tool_calls")
	if !parallel.Exists() {
		return body, false, nil
	}
	if openAIRequestBodyHasTools(body) {
		return body, false, nil
	}
	normalized, err := sjson.DeleteBytes(body, "parallel_tool_calls")
	if err != nil {
		return body, false, fmt.Errorf("normalize parallel_tool_calls without tools: %w", err)
	}
	return normalized, true, nil
}

// openAIRequestBodyHasTools is the []byte counterpart of openAIResponsesLiteHasTools:
// besides the top-level "tools" array it also recognizes the Responses Lite carrier.
// normalizeOpenAIResponsesLiteTools moves namespace tools into an input item of type
// "additional_tools" and drops the top-level "tools" key; the request still carries
// tools at that point. Looking only at the top level therefore misreads such a body as
// "no tools" and deletes the parallel_tool_calls:false that
// ensureOpenAIResponsesLiteParallelToolCalls had just pinned, and OpenAI falls back to
// its default of true and rejects the request with
// 400 unsupported_value: "X-OpenAI-Internal-Codex-Responses-Lite requires
// `parallel_tool_calls` to be false."
func openAIRequestBodyHasTools(body []byte) bool {
	if tools := gjson.GetBytes(body, "tools"); tools.IsArray() && len(tools.Array()) > 0 {
		return true
	}
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if strings.TrimSpace(item.Get("type").String()) != "additional_tools" {
			continue
		}
		if tools := item.Get("tools"); tools.IsArray() && len(tools.Array()) > 0 {
			return true
		}
	}
	return false
}

func normalizeOpenAIAPIKeyStoreFalseReasoningReplay(body []byte, knownStoreFalse bool) ([]byte, bool, error) {
	if !knownStoreFalse && gjson.GetBytes(body, "store").Type != gjson.False {
		return body, false, nil
	}
	root := parseRawJSONView(body)
	input := root.Get("input")
	if !input.IsArray() {
		return body, false, nil
	}
	if !root.IsObject() || !gjson.ValidBytes(body) || !utf8.Valid(body) || hasDuplicateJSONObjectKeys(root) {
		return normalizeOpenAIAPIKeyStoreFalseReasoningReplayDecoded(body, knownStoreFalse)
	}

	items := make([]string, 0)
	changed := false
	fallback := false
	var itemErr error
	input.ForEach(func(_, item gjson.Result) bool {
		if !item.IsObject() {
			items = append(items, item.Raw)
			return true
		}
		if hasDuplicateJSONObjectKeys(item) {
			fallback = true
			return false
		}
		typ := strings.TrimSpace(item.Get("type").String())
		id := strings.TrimSpace(item.Get("id").String())
		encrypted := item.Get("encrypted_content")
		if (typ == "reasoning" && (encrypted.Type != gjson.String || strings.TrimSpace(encrypted.Str) == "")) ||
			(typ == "item_reference" && strings.HasPrefix(id, "rs_")) {
			changed = true
			return true
		}
		stripID := typ == "reasoning" && strings.HasPrefix(id, "rs_")
		addSummary := typ == "reasoning" && item.Get("summary").Type == gjson.Null
		stripCallID := shouldStripOpenAIResponsesNonPairCallID(typ) && item.Get("call_id").Exists()
		if !stripID && !addSummary && !stripCallID {
			items = append(items, item.Raw)
			return true
		}
		var decoded map[string]any
		if err := decodeOpenAIJSONUseNumber([]byte(item.Raw), &decoded); err != nil {
			itemErr = err
			return false
		}
		if stripID {
			delete(decoded, "id")
		}
		if addSummary {
			decoded["summary"] = []any{}
		}
		if stripCallID {
			delete(decoded, "call_id")
		}
		encoded, err := marshalOpenAIUpstreamJSON(decoded)
		if err != nil {
			itemErr = err
			return false
		}
		items = append(items, string(encoded))
		changed = true
		return true
	})
	if fallback {
		return normalizeOpenAIAPIKeyStoreFalseReasoningReplayDecoded(body, knownStoreFalse)
	}
	if itemErr != nil {
		return body, false, fmt.Errorf("normalize API-key store=false reasoning replay: %w", itemErr)
	}
	if !changed {
		return body, false, nil
	}
	return replaceOpenAIRawInput(body, input, items), true, nil
}

func normalizeOpenAIAPIKeyStoreFalseReasoningReplayDecoded(body []byte, knownStoreFalse bool) ([]byte, bool, error) {
	if !knownStoreFalse && gjson.GetBytes(body, "store").Type != gjson.False {
		return body, false, nil
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body, false, nil
	}

	var reqBody map[string]any
	if err := decodeOpenAIJSONUseNumber(body, &reqBody); err != nil {
		return body, false, fmt.Errorf("normalize API-key store=false reasoning replay: %w", err)
	}
	items, ok := reqBody["input"].([]any)
	if !ok {
		return body, false, nil
	}
	filtered := make([]any, 0, len(items))
	changed := false
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			filtered = append(filtered, rawItem)
			continue
		}
		typ := strings.TrimSpace(firstNonEmptyString(item["type"]))
		id := strings.TrimSpace(firstNonEmptyString(item["id"]))
		switch typ {
		case "reasoning":
			encryptedContent, hasEncryptedContent := item["encrypted_content"].(string)
			if !hasEncryptedContent || strings.TrimSpace(encryptedContent) == "" {
				changed = true
				continue
			}
			if strings.HasPrefix(id, "rs_") {
				delete(item, "id")
				changed = true
			}
			if summary, ok := item["summary"]; !ok || summary == nil {
				item["summary"] = []any{}
				changed = true
			}
		case "item_reference":
			if strings.HasPrefix(id, "rs_") {
				changed = true
				continue
			}
		}
		if shouldStripOpenAIResponsesNonPairCallID(typ) {
			if _, hasCallID := item["call_id"]; hasCallID {
				delete(item, "call_id")
				changed = true
			}
		}
		filtered = append(filtered, item)
	}
	if !changed {
		return body, false, nil
	}
	reqBody["input"] = filtered
	normalized, err := marshalOpenAIUpstreamJSON(reqBody)
	if err != nil {
		return body, false, fmt.Errorf("serialize API-key store=false reasoning replay: %w", err)
	}
	return normalized, true, nil
}

func normalizeOpenAICodexCompactReasoningEffortForAccount(c *gin.Context, account *Account, body []byte) ([]byte, bool, error) {
	if account == nil || !account.IsOpenAIOAuth() || !isOpenAIResponsesCompactPath(c) {
		return body, false, nil
	}

	requestedModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	effectiveModel := account.GetMappedModel(requestedModel)
	return normalizeOpenAICodexCompactReasoningEffort(body, effectiveModel)
}

func normalizeOpenAICodexCompactReasoningEffort(body []byte, effectiveModel string) ([]byte, bool, error) {
	if !isOpenAIGPT56Model(effectiveModel) ||
		!strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "reasoning.effort").String()), "max") {
		return body, false, nil
	}

	// Codex Ultra 在客户端编排层会下发 max；ChatGPT compact 端点目前只接受到
	// xhigh。这里只降级 OpenAI OAuth 的 GPT-5.6 compact 子请求，普通 Responses、
	// API Key 请求和其他平台的 OAuth 请求保留 max。
	normalized, err := sjson.SetBytes(body, "reasoning.effort", "xhigh")
	if err != nil {
		return body, false, fmt.Errorf("normalize codex compact reasoning effort: %w", err)
	}
	return normalized, true, nil
}

func resolveOpenAICompactSessionID(c *gin.Context) string {
	if c != nil {
		if sessionID := strings.TrimSpace(c.GetHeader("session_id")); sessionID != "" {
			return sessionID
		}
		if conversationID := strings.TrimSpace(c.GetHeader("conversation_id")); conversationID != "" {
			return conversationID
		}
		if seed, ok := c.Get(openAICompactSessionSeedKey); ok {
			if seedStr, ok := seed.(string); ok && strings.TrimSpace(seedStr) != "" {
				return strings.TrimSpace(seedStr)
			}
		}
	}
	return uuid.NewString()
}

// openAIResponsesRequestPathSuffix 返回可拼接到上游 /responses URL 后面的子路径。
// 不可转发的子路径返回空串（退化为裸 /responses）；真正的拒绝由入口守卫
// IsForwardableOpenAIResponsesRequestPath 负责。这样即便将来新增路由漏挂守卫，
// 拼进上游 URL 的也只会是合规片段。
func openAIResponsesRequestPathSuffix(c *gin.Context) string {
	suffix, ok := sanitizedUpstreamPathSuffix(rawOpenAIResponsesRequestPathSuffix(c))
	if !ok {
		return ""
	}
	return suffix
}

// IsForwardableOpenAIResponsesRequestPath 判断入站请求携带的 /responses 子路径
// 是否可以安全转发。路由层用它在鉴权后、调度前直接拒绝畸形子路径。
func IsForwardableOpenAIResponsesRequestPath(c *gin.Context) bool {
	_, ok := sanitizedUpstreamPathSuffix(rawOpenAIResponsesRequestPathSuffix(c))
	return ok
}

// IsOpenAIResponsesInputTokensRequestPath reports whether the request targets
// the native Responses input-token counting endpoint.
func IsOpenAIResponsesInputTokensRequestPath(c *gin.Context) bool {
	return openAIResponsesRequestPathSuffix(c) == "/input_tokens"
}

// rawOpenAIResponsesRequestPathSuffix 仅做提取，不做任何安全判断。
func rawOpenAIResponsesRequestPathSuffix(c *gin.Context) string {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return ""
	}
	normalizedPath := strings.TrimRight(strings.TrimSpace(c.Request.URL.Path), "/")
	if normalizedPath == "" {
		return ""
	}
	idx := strings.LastIndex(normalizedPath, "/responses")
	if idx < 0 {
		return ""
	}
	suffix := normalizedPath[idx+len("/responses"):]
	if suffix == "" || suffix == "/" {
		return ""
	}
	if !strings.HasPrefix(suffix, "/") {
		return ""
	}
	return suffix
}

func appendOpenAIResponsesRequestPathSuffix(baseURL, suffix string) string {
	trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	// 兜底：调用方漏了校验时，这里也不会把不合规的片段拼进上游 URL。
	trimmedSuffix, ok := sanitizedUpstreamPathSuffix(suffix)
	if !ok || trimmedBase == "" || trimmedSuffix == "" {
		return trimmedBase
	}
	return trimmedBase + trimmedSuffix
}

func (s *OpenAIGatewayService) replaceModelInResponseBody(body []byte, fromModel, toModel string) []byte {
	// Only rewrite an exact upstream model match; aliases and unrelated values stay untouched.
	if fromModel == "" || toModel == "" || fromModel == toModel || !gjson.ValidBytes(body) {
		return body
	}
	if m := gjson.GetBytes(body, "model"); m.Type == gjson.String && m.String() == fromModel {
		newBody, err := sjson.SetBytes(body, "model", toModel)
		if err != nil {
			return body
		}
		return newBody
	}
	return body
}

func getOpenAIReasoningEffortFromReqBody(reqBody map[string]any) (value string, present bool) {
	if reqBody == nil {
		return "", false
	}

	// Primary: reasoning.effort
	if reasoning, ok := reqBody["reasoning"].(map[string]any); ok {
		if effort, ok := reasoning["effort"].(string); ok {
			return normalizeOpenAIWireReasoningEffortForUsage(effort), true
		} else if reasoning["effort"] != nil {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=non_string")
			return "", true
		}
	}

	// Fallback: some clients may use a flat field.
	if effort, ok := reqBody["reasoning_effort"].(string); ok {
		return normalizeOpenAIWireReasoningEffortForUsage(effort), true
	} else if reqBody["reasoning_effort"] != nil {
		logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=non_string")
		return "", true
	}

	return "", false
}

func deriveOpenAIReasoningEffortFromModel(model string) string {
	if strings.TrimSpace(model) == "" {
		return ""
	}

	modelID := strings.TrimSpace(model)
	if strings.Contains(modelID, "/") {
		parts := strings.Split(modelID, "/")
		modelID = parts[len(parts)-1]
	}

	parts := strings.FieldsFunc(strings.ToLower(modelID), func(r rune) bool {
		switch r {
		case '-', '_', ' ':
			return true
		default:
			return false
		}
	})
	if len(parts) == 0 {
		return ""
	}

	return normalizeOpenAIReasoningEffortForModel(parts[len(parts)-1], modelID)
}

// deriveOpenAIReasoningEffortFromModelCandidates 依次对每个候选模型做后缀推导，
// 返回第一个非空结果。
func deriveOpenAIReasoningEffortFromModelCandidates(models []string) string {
	for _, model := range models {
		if value := deriveOpenAIReasoningEffortFromModel(model); value != "" {
			return value
		}
	}
	return ""
}

type openAIRequestView struct {
	body                    []byte
	Model                   string
	Stream                  bool
	PromptCacheKey          string
	PreviousResponseID      string
	HasPreviousResponseID   bool
	ServiceTier             string
	ReasoningEffort         string
	ReasoningEffortTop      string
	MetadataUserID          string
	HasInstructions         bool
	InstructionsEmpty       bool
	InstructionsRaw         string
	StoreIsFalse            bool
	HasParallelToolCalls    bool
	HasTextVerbosity        bool
	TextFormatType          string
	ResponseFormatType      string
	MaxOutputTokens         gjson.Result
	MaxTokens               gjson.Result
	HasMaxCompletionTokens  bool
	HasPromptCacheRetention bool
	HasSafetyIdentifier     bool
	HasPromptCacheOptions   bool
	Input                   gjson.Result
	patches                 []openAIRequestPatch
	patchesDisabled         bool

	reasoningEffortInvalid    bool
	reasoningEffortTopInvalid bool
}

type openAIRequestPatch struct {
	path   string
	delete bool
	value  any
}

func newOpenAIRequestView(body []byte) openAIRequestView {
	if len(body) == 0 {
		return openAIRequestView{InstructionsEmpty: true}
	}

	const (
		modelField uint32 = 1 << iota
		streamField
		promptCacheKeyField
		previousResponseIDField
		serviceTierField
		reasoningField
		reasoningEffortTopField
		metadataField
		instructionsField
		storeField
		parallelToolCallsField
		textVerbosityField
		textFormatTypeField
		responseFormatField
		maxOutputTokensField
		maxTokensField
		maxCompletionTokensField
		promptCacheRetentionField
		safetyIdentifierField
		promptCacheOptionsField
		inputField
		allRequestViewFields = modelField | streamField | promptCacheKeyField |
			previousResponseIDField | serviceTierField | reasoningField | reasoningEffortTopField |
			metadataField | instructionsField | storeField | parallelToolCallsField |
			textVerbosityField | textFormatTypeField | responseFormatField |
			maxOutputTokensField | maxTokensField |
			maxCompletionTokensField | promptCacheRetentionField | safetyIdentifierField |
			promptCacheOptionsField | inputField
	)

	view := openAIRequestView{body: body, InstructionsEmpty: true}
	root := parseRawJSONView(body)
	if !root.IsObject() {
		return view
	}
	var seen uint32
	// parseRawJSONView reads body without copying, so extracted strings alias the
	// body. They flow into usage logs and async tasks that outlive the request, so
	// clone them; otherwise a multi-MB body stays alive after its budget is freed.
	field := func(value gjson.Result) string {
		return strings.Clone(strings.TrimSpace(value.String()))
	}
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "model":
			if seen&modelField == 0 {
				view.Model = field(value)
				seen |= modelField
			}
		case "stream":
			if seen&streamField == 0 {
				view.Stream = value.Bool()
				seen |= streamField
			}
		case "prompt_cache_key":
			if seen&promptCacheKeyField == 0 {
				view.PromptCacheKey = field(value)
				seen |= promptCacheKeyField
			}
		case "previous_response_id":
			if seen&previousResponseIDField == 0 {
				view.HasPreviousResponseID = true
				view.PreviousResponseID = field(value)
				seen |= previousResponseIDField
			}
		case "service_tier":
			if seen&serviceTierField == 0 {
				view.ServiceTier = field(value)
				seen |= serviceTierField
			}
		case "reasoning":
			if seen&reasoningField == 0 {
				if effort := value.Get("effort"); effort.Exists() {
					view.ReasoningEffort = field(effort)
					view.reasoningEffortInvalid = effort.Type != gjson.String && effort.Type != gjson.Null
					seen |= reasoningField
				}
			}
		case "reasoning_effort":
			if seen&reasoningEffortTopField == 0 {
				view.ReasoningEffortTop = field(value)
				view.reasoningEffortTopInvalid = value.Type != gjson.String && value.Type != gjson.Null
				seen |= reasoningEffortTopField
			}
		case "metadata":
			if seen&metadataField == 0 {
				if uid := value.Get("user_id"); uid.Exists() {
					view.MetadataUserID = field(uid)
					seen |= metadataField
				}
			}
		case "instructions":
			if seen&instructionsField == 0 {
				view.HasInstructions = true
				view.InstructionsRaw = value.Raw
				view.InstructionsEmpty = value.Type != gjson.String || strings.TrimSpace(value.String()) == ""
				seen |= instructionsField
			}
		case "store":
			if seen&storeField == 0 {
				view.StoreIsFalse = value.Type == gjson.False
				seen |= storeField
			}
		case "parallel_tool_calls":
			if seen&parallelToolCallsField == 0 {
				view.HasParallelToolCalls = true
				seen |= parallelToolCallsField
			}
		case "text":
			if value.IsObject() {
				if seen&textVerbosityField == 0 && value.Get("verbosity").Exists() {
					view.HasTextVerbosity = true
					seen |= textVerbosityField
				}
				if seen&textFormatTypeField == 0 {
					if ft := value.Get("format.type"); ft.Exists() {
						view.TextFormatType = field(ft)
						seen |= textFormatTypeField
					}
				}
			}
		case "response_format":
			if seen&responseFormatField == 0 && value.IsObject() {
				if rt := value.Get("type"); rt.Exists() {
					view.ResponseFormatType = field(rt)
					seen |= responseFormatField
				}
			}
		case "max_output_tokens":
			if seen&maxOutputTokensField == 0 {
				view.MaxOutputTokens = value
				seen |= maxOutputTokensField
			}
		case "max_tokens":
			if seen&maxTokensField == 0 {
				view.MaxTokens = value
				seen |= maxTokensField
			}
		case "max_completion_tokens":
			if seen&maxCompletionTokensField == 0 {
				view.HasMaxCompletionTokens = true
				seen |= maxCompletionTokensField
			}
		case "prompt_cache_retention":
			if seen&promptCacheRetentionField == 0 {
				view.HasPromptCacheRetention = true
				seen |= promptCacheRetentionField
			}
		case "safety_identifier":
			if seen&safetyIdentifierField == 0 {
				view.HasSafetyIdentifier = true
				seen |= safetyIdentifierField
			}
		case "prompt_cache_options":
			if seen&promptCacheOptionsField == 0 {
				view.HasPromptCacheOptions = true
				seen |= promptCacheOptionsField
			}
		case "input":
			if seen&inputField == 0 {
				view.Input = value
				seen |= inputField
			}
		}
		return seen != allRequestViewFields
	})
	return view
}

// Decode 保留阶段一既有 full-map 行为；后续阶段会把调用点下沉到复杂分支。
func (v openAIRequestView) Decode(c *gin.Context) (map[string]any, error) {
	return getOpenAIRequestBodyMap(c, v.body)
}

func (v *openAIRequestView) MarkPatchSet(path string, value any) {
	if v == nil || v.patchesDisabled {
		return
	}
	path = strings.TrimSpace(path)
	if !isSimpleOpenAIRequestPatchPath(path) {
		v.DisablePatches()
		return
	}
	v.patches = append(v.patches, openAIRequestPatch{path: path, value: value})
}

func (v *openAIRequestView) MarkPatchDelete(path string) {
	if v == nil || v.patchesDisabled {
		return
	}
	path = strings.TrimSpace(path)
	if !isSimpleOpenAIRequestPatchPath(path) {
		v.DisablePatches()
		return
	}
	v.patches = append(v.patches, openAIRequestPatch{path: path, delete: true})
}

func isSimpleOpenAIRequestPatchPath(path string) bool {
	if path == "" || strings.ContainsRune(path, '\\') {
		return false
	}
	for _, part := range strings.Split(path, ".") {
		if strings.TrimSpace(part) == "" {
			return false
		}
	}
	return true
}

func (v *openAIRequestView) DisablePatches() {
	if v == nil {
		return
	}
	v.patchesDisabled = true
	v.patches = nil
}

func (v openAIRequestView) HasPatches() bool {
	return !v.patchesDisabled && len(v.patches) > 0
}

func (v openAIRequestView) ApplyPatches() ([]byte, error) {
	if v.patchesDisabled || len(v.patches) == 0 {
		return nil, errors.New("openai request patches disabled")
	}
	body := v.body
	for _, patch := range v.patches {
		var err error
		if patch.delete {
			body, err = sjson.DeleteBytes(body, patch.path)
		} else {
			body, err = sjson.SetBytes(body, patch.path, patch.value)
		}
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}

func setOpenAIRequestMapPath(reqBody map[string]any, path string, value any) {
	path = strings.TrimSpace(path)
	if reqBody == nil || path == "" {
		return
	}
	parts := strings.Split(path, ".")
	current := reqBody
	for _, part := range parts[:len(parts)-1] {
		part = strings.TrimSpace(part)
		if part == "" {
			return
		}
		next, _ := current[part].(map[string]any)
		if next == nil {
			next = map[string]any{}
			current[part] = next
		}
		current = next
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	if last != "" {
		current[last] = value
	}
}

func deleteOpenAIRequestMapPath(reqBody map[string]any, path string) {
	path = strings.TrimSpace(path)
	if reqBody == nil || path == "" {
		return
	}
	parts := strings.Split(path, ".")
	current := reqBody
	for _, part := range parts[:len(parts)-1] {
		part = strings.TrimSpace(part)
		if part == "" {
			return
		}
		next, _ := current[part].(map[string]any)
		if next == nil {
			return
		}
		current = next
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	if last != "" {
		delete(current, last)
	}
}

func extractOpenAIRequestMetaFromBody(body []byte) (model string, stream bool, promptCacheKey string) {
	view := newOpenAIRequestView(body)
	return view.Model, view.Stream, view.PromptCacheKey
}

// normalizeOpenAIPassthroughOAuthBody 将透传 OAuth 请求体收敛为旧链路关键行为：
// 1) 删除 ChatGPT internal API 不支持的顶层 Responses 参数
// 2) store=false 3) 非 compact 保持 stream=true；compact 强制 stream=false
// Continuation anchors and encrypted history remain intact; input may be delta-only.
func normalizeOpenAIPassthroughOAuthBody(body []byte, compact bool) ([]byte, bool, error) {
	if len(body) == 0 {
		return body, false, nil
	}

	normalized := body
	changed := false
	if oauthBody, oauthChanged, err := normalizeOpenAIOAuthResponsesCompatibilityBody(normalized); err != nil {
		return body, false, err
	} else if oauthChanged {
		normalized = oauthBody
		changed = true
	}

	for _, field := range openAIChatGPTInternalUnsupportedFields {
		if value := gjson.GetBytes(normalized, field); !value.Exists() {
			continue
		}
		next, err := sjson.DeleteBytes(normalized, field)
		if err != nil {
			return body, false, fmt.Errorf("normalize passthrough body delete %s: %w", field, err)
		}
		normalized = next
		changed = true
	}

	// Some Codex history replays include a response output ID as a message ID
	// even when they omit previous_response_id. That is not valid on the HTTP
	// passthrough endpoint, so normalize this narrow invalid shape independently
	// of continuation-anchor presence.
	next, removedInvalidMessageIDs, err := stripOpenAIInvalidMessageInputIDs(normalized)
	if err != nil {
		return body, false, fmt.Errorf("normalize passthrough body strip invalid message IDs: %w", err)
	}
	if removedInvalidMessageIDs {
		normalized = next
		changed = true
	}

	if inputResult := parseRawJSONView(normalized).Get("input"); inputResult.Exists() {
		switch {
		case inputResult.Type == gjson.String:
			text := inputResult.String()
			var inputValue any
			if strings.TrimSpace(text) != "" {
				inputValue = []any{map[string]any{
					"type": "message", "role": "user", "content": text,
				}}
			} else {
				inputValue = []any{}
			}
			next, err := sjson.SetBytes(normalized, "input", inputValue)
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body input string: %w", err)
			}
			normalized = next
			changed = true
		case inputResult.Type == gjson.JSON && !inputResult.IsArray():
			next, err := sjson.SetRawBytes(normalized, "input", []byte("["+inputResult.Raw+"]"))
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body input object: %w", err)
			}
			normalized = next
			changed = true
		}
	}

	if compact {
		if store := gjson.GetBytes(normalized, "store"); store.Exists() {
			next, err := sjson.DeleteBytes(normalized, "store")
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body delete store: %w", err)
			}
			normalized = next
			changed = true
		}
		if stream := gjson.GetBytes(normalized, "stream"); stream.Exists() {
			next, err := sjson.DeleteBytes(normalized, "stream")
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body delete stream: %w", err)
			}
			normalized = next
			changed = true
		}
	} else {
		if store := gjson.GetBytes(normalized, "store"); !store.Exists() || store.Type != gjson.False {
			next, err := sjson.SetBytes(normalized, "store", false)
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body store=false: %w", err)
			}
			normalized = next
			changed = true
		}
		if stream := gjson.GetBytes(normalized, "stream"); !stream.Exists() || stream.Type != gjson.True {
			next, err := sjson.SetBytes(normalized, "stream", true)
			if err != nil {
				return body, false, fmt.Errorf("normalize passthrough body stream=true: %w", err)
			}
			normalized = next
			changed = true
		}
	}

	return normalized, changed, nil
}

// Only an empty anchor can be removed without guessing whether input contains
// the full history. Real response IDs must remain account-pinned, even on 400.
func normalizeOpenAIOAuthEmptyPreviousResponseIDRetryBody(account *Account, statusCode int, body, responseBody []byte) ([]byte, bool, error) {
	if account == nil || !account.IsOpenAIOAuth() || statusCode != http.StatusBadRequest {
		return body, false, nil
	}
	previous := gjson.GetBytes(body, "previous_response_id")
	if !previous.Exists() || (previous.Type != gjson.Null && (previous.Type != gjson.String || previous.String() != "")) {
		return body, false, nil
	}
	if gjson.GetBytes(responseBody, "error.param").String() != "previous_response_id" {
		return body, false, nil
	}
	switch gjson.GetBytes(responseBody, "error.code").String() {
	case "unknown_parameter", "unsupported_parameter":
	default:
		return body, false, nil
	}
	next, err := sjson.DeleteBytes(body, "previous_response_id")
	if err != nil {
		return body, false, fmt.Errorf("remove rejected empty previous_response_id: %w", err)
	}
	return next, true, nil
}

func detectOpenAIPassthroughInstructionsRejectReason(reqModel string, body []byte) string {
	if !isOpenAICodexModel(reqModel) {
		return ""
	}

	instructions := gjson.GetBytes(body, "instructions")
	if !instructions.Exists() {
		return ""
	}
	if instructions.Type != gjson.String {
		return "instructions_not_string"
	}
	if strings.TrimSpace(instructions.String()) == "" {
		return "instructions_empty"
	}
	return ""
}

func isOpenAICodexModel(model string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(model)), "codex")
}

// Migration 046 limits usage_logs.reasoning_effort to VARCHAR(20). Never
// truncate unrecognized client input into a different effort or log its value.
func normalizeOpenAIWireReasoningEffortForUsage(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if len(value) > 20 {
		logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=too_long length=%d", len(value))
		return ""
	}
	alias := strings.ToLower(value)
	switch alias {
	case "none", "minimal", "low", "medium", "high", "max", "ultra":
		return alias
	case "xhigh", "x-high", "x_high", "x high", "extrahigh", "extra-high", "extra_high", "extra high":
		return "xhigh"
	}
	for i := 0; i < len(value); i++ {
		ch := value[i]
		letter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		if !letter && (i == 0 || ((ch < '0' || ch > '9') && ch != '_' && ch != '-')) {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=invalid_identifier length=%d", len(value))
			return ""
		}
	}
	return value
}

// Explicit effort is usage metadata for the forwarded body, not a protocol
// conversion. Preserve unknown values and never label a wire max as xhigh.
// Model suffix inference remains a fallback only when effort is omitted.
func extractOpenAIReasoningEffortFromView(view openAIRequestView, modelCandidates ...string) *string {
	for _, field := range []struct {
		value   string
		invalid bool
	}{
		{view.ReasoningEffort, view.reasoningEffortInvalid},
		{view.ReasoningEffortTop, view.reasoningEffortTopInvalid},
	} {
		if field.invalid {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=non_string")
			return nil
		}
		if raw := strings.TrimSpace(field.value); raw != "" {
			if effort := normalizeOpenAIWireReasoningEffortForUsage(raw); effort != "" {
				return &effort
			}
			return nil
		}
	}
	value := deriveOpenAIReasoningEffortFromModelCandidates(modelCandidates)
	if value == "" {
		return nil
	}
	return &value
}

func extractOpenAIReasoningEffortFromBody(body []byte, modelCandidates ...string) *string {
	for _, path := range []string{"reasoning.effort", "reasoning_effort"} {
		field := gjson.GetBytes(body, path)
		if field.Exists() && field.Type != gjson.String && field.Type != gjson.Null {
			logger.LegacyPrintf("service.openai_gateway", "[OpenAI] Omitted reasoning effort usage metadata: reason=non_string")
			return nil
		}
		if field.Type == gjson.String {
			if raw := strings.TrimSpace(field.String()); raw != "" {
				if effort := normalizeOpenAIWireReasoningEffortForUsage(raw); effort != "" {
					return &effort
				}
				return nil
			}
		}
	}

	value := deriveOpenAIReasoningEffortFromModelCandidates(modelCandidates)
	if value == "" {
		return nil
	}
	return &value
}

const responsesConfigurationUpdate = "configuration_update"

// Responses clients can keep the top-level effort fixed for prompt caching.
// Each input update takes effect from its position until another sets effort.
func latestResponsesInputEffort(body []byte) string {
	if !bytes.Contains(body, []byte(responsesConfigurationUpdate)) && !JSONMayEscapePlainASCII(body) {
		return ""
	}
	input := parseRawJSONView(body).Get("input")
	if !input.IsArray() {
		return ""
	}
	var latest string
	input.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").Str == responsesConfigurationUpdate {
			if effort := strings.TrimSpace(item.Get("reasoning.effort").Str); effort != "" {
				latest = effort
			}
		}
		return true
	})
	return latest
}

func explicitRequestedReasoningEffortFromBody(body []byte) string {
	if latest := latestResponsesInputEffort(body); latest != "" {
		return latest
	}
	for _, path := range []string{"reasoning.effort", "reasoning_effort", "output_config.effort"} {
		if raw := strings.TrimSpace(gjson.GetBytes(body, path).String()); raw != "" {
			return raw
		}
	}
	return ""
}

// CanonicalRequestedReasoningEffortWithFields reuses effort fields extracted
// during ingress while honoring the latest Responses configuration update.
func CanonicalRequestedReasoningEffortWithFields(body []byte, reasoningEffort, reasoningEffortTop, outputConfigEffort string, modelCandidates ...string) *string {
	for _, raw := range []string{latestResponsesInputEffort(body), reasoningEffort, reasoningEffortTop, outputConfigEffort} {
		if raw = strings.TrimSpace(raw); raw != "" {
			return optionalTrimmedStringPtr(normalizeReasoningEffortMappingSource(raw))
		}
	}
	for _, model := range modelCandidates {
		if value := canonicalReasoningEffortFromModelSuffix(model); value != "" {
			return &value
		}
	}
	return nil
}

// CanonicalRequestedReasoningEffort extracts the client-requested value before
// group policy rewriting and model-family normalization. Unknown values are
// intentionally omitted instead of being mislabeled in usage records.
func CanonicalRequestedReasoningEffort(body []byte, modelCandidates ...string) *string {
	if raw := explicitRequestedReasoningEffortFromBody(body); raw != "" {
		return optionalTrimmedStringPtr(normalizeReasoningEffortMappingSource(raw))
	}
	for _, model := range modelCandidates {
		if value := canonicalReasoningEffortFromModelSuffix(model); value != "" {
			return &value
		}
	}
	if model := strings.TrimSpace(gjson.GetBytes(body, "model").String()); model != "" {
		if value := canonicalReasoningEffortFromModelSuffix(model); value != "" {
			return &value
		}
	}
	return nil
}

func CanonicalRequestedReasoningEffortFromReqBody(reqBody map[string]any, modelCandidates ...string) *string {
	if reqBody == nil {
		return CanonicalRequestedReasoningEffort(nil, modelCandidates...)
	}
	var latest string
	items, _ := reqBody["input"].([]any)
	for i := len(items) - 1; i >= 0; i-- {
		item, _ := items[i].(map[string]any)
		if item["type"] == responsesConfigurationUpdate {
			reasoning, _ := item["reasoning"].(map[string]any)
			if effort, _ := reasoning["effort"].(string); strings.TrimSpace(effort) != "" {
				latest = effort
				break
			}
		}
	}
	if latest != "" {
		return optionalTrimmedStringPtr(normalizeReasoningEffortMappingSource(latest))
	}
	reasoning, _ := reqBody["reasoning"].(map[string]any)
	nested, _ := reasoning["effort"].(string)
	flat, _ := reqBody["reasoning_effort"].(string)
	outputConfig, _ := reqBody["output_config"].(map[string]any)
	output, _ := outputConfig["effort"].(string)
	if effort := CanonicalRequestedReasoningEffortWithFields(nil, nested, flat, output, modelCandidates...); effort != nil {
		return effort
	}
	if strings.TrimSpace(nested) != "" || strings.TrimSpace(flat) != "" || strings.TrimSpace(output) != "" {
		return nil
	}
	model, _ := reqBody["model"].(string)
	return CanonicalRequestedReasoningEffort(nil, model)
}

func canonicalReasoningEffortFromModelSuffix(model string) string {
	modelID := strings.TrimSpace(model)
	if modelID == "" {
		return ""
	}
	if slash := strings.LastIndex(modelID, "/"); slash >= 0 {
		modelID = modelID[slash+1:]
	}
	parts := strings.FieldsFunc(strings.ToLower(modelID), func(r rune) bool {
		switch r {
		case '-', '_', ' ':
			return true
		default:
			return false
		}
	})
	if len(parts) == 0 {
		return ""
	}
	return NormalizeMaxReasoningEffort(parts[len(parts)-1])
}

func extractOpenAIServiceTier(reqBody map[string]any) *string {
	if reqBody == nil {
		return nil
	}
	raw, ok := reqBody["service_tier"].(string)
	if !ok {
		return nil
	}
	return normalizeOpenAIServiceTier(raw)
}

func extractOpenAIServiceTierFromBody(body []byte) *string {
	if len(body) == 0 {
		return nil
	}
	return normalizeOpenAIServiceTier(gjson.GetBytes(body, "service_tier").String())
}

func normalizeOpenAIServiceTier(raw string) *string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return nil
	}
	if value == "fast" {
		value = "priority"
	}
	// 放过 OpenAI 官方文档定义的合法 tier 值，以及 Codex/API 的 ultrafast。
	// Codex 客户端可发 priority、flex 或 ultrafast；直连 OpenAI SDK 的用户还会
	// 透传 auto/default/scale 以便抓包和调试。
	// 真未知值仍返回 nil，由 normalizeResponsesBodyServiceTier 从 body 中删除。
	switch value {
	case "priority", "flex", "auto", "default", "scale", OpenAIFastTierUltrafast:
		return &value
	default:
		return nil
	}
}

// OpenAIFastBlockedError indicates a request was rejected by the OpenAI fast
// policy (action=block). Mirrors BetaBlockedError on the Claude side.
type OpenAIFastBlockedError struct {
	Message string
}

func (e *OpenAIFastBlockedError) Error() string { return e.Message }

// evaluateOpenAIFastPolicy returns the action and error message that should be
// applied for a request with the given account/model/service_tier. When the
// policy service is unavailable or no rule matches, it returns
// (BetaPolicyActionPass, "") so callers can short-circuit safely.
//
// Matching rules:
//   - Scope filters by account type (all / oauth / apikey / bedrock)
//   - UserIDs, when present, filters by the trusted XIASS API user that owns the API key
//   - ServiceTier must be empty (= any), "all", or equal the normalized tier
//   - ModelWhitelist narrows the rule to specific models; FallbackAction
//     handles the non-matching case (default: pass)
//   - User-specific rules take precedence over global rules; each group keeps
//     the configured first-match order
//
// 与 Claude BetaPolicy 的差异（保留首条匹配 short-circuit）：
//   - BetaPolicy 处理的是 anthropic-beta header 中的 token 集合，不同
//     规则可能针对不同 token，filter 需要累加成 set；block 则 first-match。
//   - OpenAI fast policy 操作的是单个字段 service_tier：filter 即删字段，
//     没有可累加的对象。一次请求只携带一个 service_tier，规则的 tier
//     维度天然互斥；同一 (scope, tier) 下若多条规则的 model whitelist
//     发生重叠，admin 可通过规则顺序明确意图。因此采用 first-match 而
//     非 BetaPolicy 那样的"block 覆盖 filter 覆盖 pass"语义。
func (s *OpenAIGatewayService) evaluateOpenAIFastPolicy(ctx context.Context, account *Account, model, serviceTier string) (action, errMsg string) {
	if s == nil || s.settingService == nil {
		return BetaPolicyActionPass, ""
	}
	tier := strings.ToLower(strings.TrimSpace(serviceTier))
	if tier == "" {
		return BetaPolicyActionPass, ""
	}
	settings := openAIFastPolicySettingsFromContext(ctx)
	if settings == nil {
		fetched, err := s.settingService.GetOpenAIFastPolicySettings(ctx)
		if err != nil || fetched == nil {
			return BetaPolicyActionPass, ""
		}
		settings = fetched
	}
	return evaluateOpenAIFastPolicyWithSettings(settings, openAIFastPolicyUserID(ctx), account, model, tier)
}

func (s *OpenAIGatewayService) shouldForceOpenAIFastPriorityForMissingTier(ctx context.Context, account *Account, model string) bool {
	if account == nil || account.Platform != PlatformOpenAI {
		return false
	}
	action, _ := s.evaluateOpenAIFastPolicy(ctx, account, model, OpenAIFastTierMissing)
	return action == OpenAIFastPolicyActionForcePriority
}

// evaluateOpenAIFastPolicyWithSettings is the pure-function core extracted so
// long-lived sessions (e.g. WS) can prefetch settings once and avoid hitting
// the settingService on every frame. See WSSession entry and
// openAIFastPolicySettingsFromContext for the caching glue.
func evaluateOpenAIFastPolicyWithSettings(settings *OpenAIFastPolicySettings, userID int64, account *Account, model, tier string) (action, errMsg string) {
	if settings == nil {
		return BetaPolicyActionPass, ""
	}
	isOAuth := account != nil && account.IsOAuth()
	isBedrock := account != nil && account.IsBedrock()

	// 用户专属规则先于全局规则。规则组内仍按配置顺序首条命中，允许
	// 管理员为某位用户配置例外，而不被先出现的全局规则覆盖。
	for _, userScoped := range []bool{true, false} {
		for _, rule := range settings.Rules {
			if (len(rule.UserIDs) > 0) != userScoped || !openAIFastPolicyUserMatches(rule.UserIDs, userID) {
				continue
			}
			if !betaPolicyScopeMatches(rule.Scope, isOAuth, isBedrock) {
				continue
			}
			ruleTier := strings.ToLower(strings.TrimSpace(rule.ServiceTier))
			if tier == OpenAIFastTierMissing {
				if ruleTier != OpenAIFastTierMissing {
					continue
				}
			} else if ruleTier != "" && ruleTier != OpenAIFastTierAny && ruleTier != tier {
				continue
			}
			eff := BetaPolicyRule{
				Action:               rule.Action,
				ErrorMessage:         rule.ErrorMessage,
				ModelWhitelist:       rule.ModelWhitelist,
				FallbackAction:       rule.FallbackAction,
				FallbackErrorMessage: rule.FallbackErrorMessage,
			}
			return resolveRuleAction(eff, model)
		}
	}
	return BetaPolicyActionPass, ""
}

func openAIFastPolicyUserID(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	userID, _ := ctx.Value(ctxkey.UserID).(int64)
	if userID <= 0 {
		return 0
	}
	return userID
}

func openAIFastPolicyUserMatches(ruleUserIDs []int64, userID int64) bool {
	if len(ruleUserIDs) == 0 {
		return true
	}
	for _, ruleUserID := range ruleUserIDs {
		if ruleUserID == userID {
			return true
		}
	}
	return false
}

// openAIFastPolicyCtxKey 是 context 中预取的 OpenAIFastPolicySettings 缓存
// 键，仅用于 WebSocket 长会话内多帧复用同一份策略快照，避免每帧 DB 命中。
//
// Trade-off：策略变更不会影响当前 WS session（只影响新 session）。这是
// 有意为之 —— 对长会话来说，"策略一致性"比"立刻生效"更重要，且 Claude
// BetaPolicy 的 gin.Context 缓存也是同样取舍。需要 hot-reload 时管理员
// 可以通过踢断 session 强制刷新。
type openAIFastPolicyCtxKeyType struct{}

var openAIFastPolicyCtxKey = openAIFastPolicyCtxKeyType{}

// withOpenAIFastPolicyContext 将一份 settings 快照绑定到 context，供该 ctx
// 衍生 goroutine 中的 evaluateOpenAIFastPolicy 复用。
func withOpenAIFastPolicyContext(ctx context.Context, settings *OpenAIFastPolicySettings) context.Context {
	if ctx == nil || settings == nil {
		return ctx
	}
	return context.WithValue(ctx, openAIFastPolicyCtxKey, settings)
}

func openAIFastPolicySettingsFromContext(ctx context.Context) *OpenAIFastPolicySettings {
	if ctx == nil {
		return nil
	}
	if v, ok := ctx.Value(openAIFastPolicyCtxKey).(*OpenAIFastPolicySettings); ok {
		return v
	}
	return nil
}

func openAIModelSupportsUltrafast(model string) bool {
	normalized := normalizeKnownOpenAICodexModel(model)
	return isOpenAIGPT6AstraModel(normalized) || normalized == "gpt-6.1-sol" || openai.GPT62ModelID(normalized) != ""
}

// The ingress body can still contain a public alias before model mapping.
// Resolve it without rewriting the requested model used by XIASS usage logs.
func normalizeOpenAIResponsesReasoningModeForAccount(account *Account, body []byte, compact bool) ([]byte, bool, error) {
	if account != nil && account.IsOpenAIOAuthLike() {
		model := gjson.GetBytes(body, "model").String()
		if !account.IsOpenAIPassthroughEnabled() {
			model = resolveOpenAIForwardModel(account, model, "")
		}
		if compact {
			model = resolveOpenAICompactForwardModel(account, model)
		}
		if openai.GPT62ModelID(normalizeOpenAIModelForUpstream(account, model)) != "" {
			return body, false, nil
		}
	}
	return normalizeOpenAIResponsesReasoningMode(body)
}

func openAIGroupForcedServiceTier(ctx context.Context, account *Account, model string) string {
	if ctx == nil || account == nil || !account.IsOpenAI() {
		return ""
	}
	group, _ := ctx.Value(ctxkey.Group).(*Group)
	if !IsGroupContextValid(group) || !groupSupportsOpenAIFast(group.Platform) {
		return ""
	}
	if group.ForceOpenAIUltrafast && openAIModelSupportsUltrafast(model) {
		if base := openai.GPT62ModelID(model); base != "" && account.IsOpenAIOAuthLike() {
			if gpt62PlanIncludesUltrafast(account, base) {
				return OpenAIFastTierUltrafast
			}
			metadata, ok := account.GetUpstreamModelMetadata(base)
			if ok && gjson.GetBytes(metadata.CodexToolCapabilities["service_tiers"], `#(id=="ultrafast")`).Exists() {
				return OpenAIFastTierUltrafast
			}
		} else {
			return OpenAIFastTierUltrafast
		}
	}
	if group.ForceOpenAIFast {
		return OpenAIFastTierPriority
	}
	return ""
}

// This port only changes GPT-6.2. Other models retain XIASS's existing sampling policy.
func normalizeGPT6ResponsesSampling(body []byte, model string) ([]byte, bool, error) {
	if openai.GPT62ModelID(model) == "" {
		return body, false, nil
	}
	out := body
	changed := false
	for _, key := range []string{"temperature", "top_p", "top_logprobs", "logprobs"} {
		if !gjson.GetBytes(out, key).Exists() {
			continue
		}
		var err error
		out, err = sjson.DeleteBytes(out, key)
		if err != nil {
			return body, false, fmt.Errorf("remove GPT-6.2 sampling parameter %s: %w", key, err)
		}
		changed = true
	}
	if include := gjson.GetBytes(out, "include"); include.IsArray() {
		items := include.Array()
		for i := len(items) - 1; i >= 0; i-- {
			if items[i].String() != "message.output_text.logprobs" {
				continue
			}
			var err error
			out, err = sjson.DeleteBytes(out, fmt.Sprintf("include.%d", i))
			if err != nil {
				return body, false, fmt.Errorf("remove GPT-6.2 logprobs include: %w", err)
			}
			changed = true
		}
	}
	return out, changed, nil
}

// applyOpenAIFastPolicyToBody applies the OpenAI fast policy to a raw request
// body. When action=filter it removes the service_tier field; when
// action=block it returns (body, *OpenAIFastBlockedError). On pass it
// normalizes the service_tier value (e.g. client alias "fast" → "priority").
// action=force_priority rewrites any matched known tier to "priority".
//
// Rationale for normalize-on-pass: chat-completions / messages 入口在调用本
// 函数之前已经通过 normalizeResponsesBodyServiceTier 把 service_tier 归一化
// 到了上游可识别值；passthrough（OpenAI 自动透传） / native /responses 等
// 入口没有这一前置步骤，pass 路径下若不在此处归一化，"fast" 就会被原样
// 透传到 OpenAI 上游导致 400/拒绝。把归一化收敛到本函数，所有入口行为一致。
func (s *OpenAIGatewayService) applyOpenAIFastPolicyToBody(ctx context.Context, account *Account, model string, body []byte) ([]byte, error) {
	if len(body) == 0 {
		return body, nil
	}
	// Every HTTP forwarding path reaches this boundary with its final mapped model.
	if normalized, _, err := normalizeGPT6ResponsesSampling(body, model); err != nil {
		return body, err
	} else {
		body = normalized
	}
	if forcedTier := openAIGroupForcedServiceTier(ctx, account, model); forcedTier != "" {
		updated, err := sjson.SetBytes(body, "service_tier", forcedTier)
		if err != nil {
			return body, fmt.Errorf("force group service_tier %s on body: %w", forcedTier, err)
		}
		body = updated
	}
	rawTier := gjson.GetBytes(body, "service_tier").String()
	if rawTier == "" {
		if s.shouldForceOpenAIFastPriorityForMissingTier(ctx, account, model) {
			updated, err := sjson.SetBytes(body, "service_tier", OpenAIFastTierPriority)
			if err != nil {
				return body, fmt.Errorf("force missing service_tier priority on body: %w", err)
			}
			return updated, nil
		}
		return body, nil
	}
	normTier := normalizedOpenAIServiceTierValue(rawTier)
	if normTier == "" {
		return body, nil
	}
	action, errMsg := s.evaluateOpenAIFastPolicy(ctx, account, model, normTier)
	switch action {
	case BetaPolicyActionBlock:
		msg := errMsg
		if msg == "" {
			msg = fmt.Sprintf("openai service_tier=%s is not allowed for model %s", normTier, model)
		}
		return body, &OpenAIFastBlockedError{Message: msg}
	case BetaPolicyActionFilter:
		trimmed, err := sjson.DeleteBytes(body, "service_tier")
		if err != nil {
			return body, fmt.Errorf("strip service_tier from body: %w", err)
		}
		return trimmed, nil
	case OpenAIFastPolicyActionForcePriority:
		updated, err := sjson.SetBytes(body, "service_tier", OpenAIFastTierPriority)
		if err != nil {
			return body, fmt.Errorf("force service_tier priority on body: %w", err)
		}
		return updated, nil
	default:
		// pass：把别名（如 "fast"）写回为规范值（"priority"）。
		if normTier == rawTier {
			return body, nil
		}
		updated, err := sjson.SetBytes(body, "service_tier", normTier)
		if err != nil {
			return body, fmt.Errorf("normalize service_tier on pass: %w", err)
		}
		return updated, nil
	}
}

// writeOpenAIFastPolicyBlockedResponse writes a 403 JSON response for a
// request blocked by the OpenAI fast policy.
func writeOpenAIFastPolicyBlockedResponse(c *gin.Context, err *OpenAIFastBlockedError) {
	if c == nil || err == nil {
		return
	}
	MarkOpsClientBusinessLimited(c, OpsClientBusinessLimitedReasonLocalPolicyDenied)
	// body-signal compact 心跳可能已把响应头提交为 200（长排队后才进入
	// Forward），此时以 response.failed 终止事件回传；未提交时先停拍再写
	// JSON，保持原状态码语义（#3887）。
	if StopOpenAICompactSSEKeepaliveCommitted(c) {
		writeOpenAICompactSSEFailureMessage(c, http.StatusForbidden, "permission_error", err.Message)
		return
	}
	c.JSON(http.StatusForbidden, gin.H{
		"error": gin.H{
			"type":    "permission_error",
			"message": err.Message,
		},
	})
}

// applyOpenAIFastPolicyToWSResponseCreate evaluates the OpenAI fast policy
// against a single client→upstream WebSocket frame whose top-level
// "type"=="response.create". It mirrors the HTTP-side
// applyOpenAIFastPolicyToBody contract but operates on a Realtime/Responses
// WS payload:
//
//   - pass: keeps service_tier, normalizing aliases such as "fast" to "priority"
//   - filter: returns a copy with top-level service_tier removed
//   - force_priority: keeps service_tier and rewrites it to "priority"
//   - block: returns (frame, *OpenAIFastBlockedError)
//
// Only frames whose "type" field strictly equals "response.create" are
// inspected/mutated. Any other frame type — including the empty string —
// passes through untouched. The OpenAI Realtime client-event spec requires
// "type" to be set, so an empty type is treated as a malformed frame we do
// not police; the upstream is the source of truth for rejecting it.
//
// service_tier lives at the top level of response.create — same as the
// Responses HTTP body shape (see openai_gateway_chat_completions.go:304 +
// extractOpenAIServiceTierFromBody at line 5593, and the test fixture at
// openai_ws_forwarder_ingress_session_test.go:402). We therefore only need
// to inspect / strip the top-level field; there is no nested form in the
// schema today.
//
// The caller is responsible for choosing the upstream model passed in —
// this helper does not re-derive it.
func (s *OpenAIGatewayService) applyOpenAIFastPolicyToWSResponseCreate(
	ctx context.Context,
	account *Account,
	model string,
	frame []byte,
) ([]byte, *OpenAIFastBlockedError, error) {
	if len(frame) == 0 {
		return frame, nil, nil
	}
	if !gjson.ValidBytes(frame) {
		return frame, nil, nil
	}
	frameType := strings.TrimSpace(gjson.GetBytes(frame, "type").String())
	// Strict match: only response.create is policy-checked. Empty / other
	// types pass through untouched so we never accidentally strip fields
	// from response.cancel, conversation.item.create, or any future
	// client-event the spec adds. The Realtime spec requires "type" on
	// every client event, so an empty type is malformed input — let the
	// upstream reject it rather than guessing at our layer.
	if frameType != "response.create" {
		return frame, nil, nil
	}
	if normalized, _, err := normalizeGPT6ResponsesSampling(frame, model); err != nil {
		return frame, nil, err
	} else {
		frame = normalized
	}
	if forcedTier := openAIGroupForcedServiceTier(ctx, account, model); forcedTier != "" {
		updated, err := sjson.SetBytes(frame, "service_tier", forcedTier)
		if err != nil {
			return frame, nil, fmt.Errorf("force group service_tier %s in ws frame: %w", forcedTier, err)
		}
		frame = updated
	}
	rawTier := gjson.GetBytes(frame, "service_tier").String()
	if rawTier == "" {
		if s.shouldForceOpenAIFastPriorityForMissingTier(ctx, account, model) {
			updated, err := sjson.SetBytes(frame, "service_tier", OpenAIFastTierPriority)
			if err != nil {
				return frame, nil, fmt.Errorf("force missing service_tier priority in ws frame: %w", err)
			}
			return updated, nil, nil
		}
		return frame, nil, nil
	}
	normTier := normalizedOpenAIServiceTierValue(rawTier)
	if normTier == "" {
		return frame, nil, nil
	}
	action, errMsg := s.evaluateOpenAIFastPolicy(ctx, account, model, normTier)
	switch action {
	case BetaPolicyActionBlock:
		msg := errMsg
		if msg == "" {
			msg = fmt.Sprintf("openai service_tier=%s is not allowed for model %s", normTier, model)
		}
		return frame, &OpenAIFastBlockedError{Message: msg}, nil
	case BetaPolicyActionFilter:
		trimmed, err := sjson.DeleteBytes(frame, "service_tier")
		if err != nil {
			return frame, nil, fmt.Errorf("strip service_tier from ws frame: %w", err)
		}
		return trimmed, nil, nil
	case OpenAIFastPolicyActionForcePriority:
		updated, err := sjson.SetBytes(frame, "service_tier", OpenAIFastTierPriority)
		if err != nil {
			return frame, nil, fmt.Errorf("force service_tier priority in ws frame: %w", err)
		}
		return updated, nil, nil
	default:
		if normTier == rawTier {
			return frame, nil, nil
		}
		updated, err := sjson.SetBytes(frame, "service_tier", normTier)
		if err != nil {
			return frame, nil, fmt.Errorf("normalize service_tier in ws frame: %w", err)
		}
		return updated, nil, nil
	}
}

// newOpenAIFastPolicyWSEventID returns a Realtime-style event_id for a
// server-emitted error event. Matches the loose "evt_<rand>" convention used
// by upstream Realtime servers; the exact value is not load-bearing and is
// only required for client-side log correlation. We reuse the existing
// google/uuid dependency rather than pulling a new one.
func newOpenAIFastPolicyWSEventID() string {
	id, err := uuid.NewRandom()
	if err != nil {
		// Extremely unlikely; fall back to a fixed prefix so the field is
		// still non-empty and the schema stays self-consistent.
		return "evt_openai_fast_policy"
	}
	// Strip dashes so it visually matches "evt_<hex>" rather than UUID v4
	// canonical form, mirroring what real Realtime traces look like.
	return "evt_" + strings.ReplaceAll(id.String(), "-", "")
}

// buildOpenAIFastPolicyBlockedWSEvent renders an OpenAI Realtime/Responses
// style "error" event payload for a request blocked by the OpenAI fast
// policy. The shape mirrors Realtime error events as observed in upstream
// traces and per the spec's server "error" event:
//
//	{
//	  "event_id": "evt_<random>",
//	  "type": "error",
//	  "error": {
//	    "type": "invalid_request_error",
//	    "code": "policy_violation",
//	    "message": "..."
//	  }
//	}
//
// event_id lets clients correlate the rejection in their logs; "code" gives
// programmatic clients a stable identifier (HTTP-side equivalent is the
// 403 permission_error JSON body).
func buildOpenAIFastPolicyBlockedWSEvent(err *OpenAIFastBlockedError) []byte {
	if err == nil {
		return nil
	}
	eventID := newOpenAIFastPolicyWSEventID()
	payload, mErr := json.Marshal(map[string]any{
		"event_id": eventID,
		"type":     "error",
		"error": map[string]any{
			"type":    "invalid_request_error",
			"code":    "policy_violation",
			"message": err.Message,
		},
	})
	if mErr != nil {
		// Fallback to a minimal hand-rolled payload; Marshal of the literal
		// shape above should never fail in practice.
		return []byte(`{"event_id":"` + eventID + `","type":"error","error":{"type":"invalid_request_error","code":"policy_violation","message":"openai fast policy blocked this request"}}`)
	}
	return payload
}

func openAIRequestBodyMayContainImageInput(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	root := parseRawJSONView(body)
	input := root.Get("input")
	messages := root.Get("messages.#-1")
	return openAIJSONValueMayContainImageInput(input) || openAIJSONValueMayContainImageInput(messages)
}

func openAIJSONValueMayContainImageInput(value gjson.Result) bool {
	if !value.Exists() {
		return false
	}
	if value.IsArray() {
		found := false
		value.ForEach(func(_, item gjson.Result) bool {
			if openAIJSONValueMayContainImageInput(item) {
				found = true
				return false
			}
			return true
		})
		return found
	}
	if value.IsObject() {
		if strings.TrimSpace(value.Get("type").String()) == "input_image" || value.Get("image_url").Exists() {
			return true
		}
		return openAIJSONValueMayContainImageInput(value.Get("content"))
	}
	return false
}

var openAIBase64PrefixBytes = []byte("base64,")

func openAIRequestBodyMayContainEmptyBase64InputImage(body []byte) bool {
	if len(body) == 0 || !openAIRequestBodyMayContainEmptyBase64DataURI(body) || !openAIRequestBodyMayContainInputImageToken(body) {
		return false
	}
	input := gjson.GetBytes(body, "input")
	if !input.Exists() {
		return false
	}
	return openAIJSONValueMayContainEmptyBase64InputImage(input)
}

// openAIRequestBodyMayContainEmptyBase64DataURI 检查请求体是否存在可能解码为空 base64 data URI 的候选片段。
// 非空 base64 图片在 "base64," 后紧跟 ASCII base64 字符，单字节即可跳过；
// 仅当存在 \u 平面 ASCII 转义、或某个 "base64," 后紧跟纯空白/转义并以引号结束时返回 true。
func openAIRequestBodyMayContainEmptyBase64DataURI(body []byte) bool {
	if JSONMayEscapePlainASCII(body) {
		return true
	}
	rest := body
	for {
		idx := bytes.Index(rest, openAIBase64PrefixBytes)
		if idx < 0 {
			return false
		}
		i := idx + len(openAIBase64PrefixBytes)
		for i < len(rest) {
			b := rest[i]
			switch b {
			case '"':
				return true
			case ' ', '\t', '\n', '\r':
				i++
			case '\\':
				if i+1 >= len(rest) {
					return true
				}
				switch rest[i+1] {
				case 't', 'n', 'r', 'f', 'u':
					// 可能是转义空白（如 \n/\t/\u0020/\u3000），继续或保守放行
					if rest[i+1] == 'u' {
						return true
					}
					i += 2
				default:
					// 非空白转义（如 \/），不为空
					goto nextMatch
				}
			default:
				if b >= 0x80 {
					// 可能是多字节 Unicode 空白，保守交由结构扫描判定
					return true
				}
				goto nextMatch
			}
		}
		if i >= len(rest) {
			return true
		}
	nextMatch:
		rest = rest[idx+len(openAIBase64PrefixBytes):]
	}
}

func openAIRequestBodyMayContainInputImageToken(body []byte) bool {
	if bytes.Contains(body, []byte("input_image")) {
		return true
	}
	// JSON 字符串任意字符都可能被 unicode escape，遇到 \u 时交给 gjson 解码后的结构扫描兜底。
	return bytes.Contains(body, []byte("\\u"))
}

func openAIJSONValueMayContainEmptyBase64InputImage(value gjson.Result) bool {
	if !value.Exists() {
		return false
	}
	if value.IsArray() {
		found := false
		value.ForEach(func(_, item gjson.Result) bool {
			if openAIJSONValueMayContainEmptyBase64InputImage(item) {
				found = true
				return false
			}
			return true
		})
		return found
	}
	if value.IsObject() {
		var (
			itemType     string
			imageURL     string
			content      gjson.Result
			seenType     bool
			seenImageURL bool
			seenContent  bool
		)
		value.ForEach(func(key, v gjson.Result) bool {
			switch key.Str {
			case "type":
				if !seenType {
					seenType = true
					itemType = strings.TrimSpace(v.String())
				}
			case "image_url":
				if !seenImageURL {
					seenImageURL = true
					imageURL = v.String()
				}
			case "content":
				if !seenContent {
					seenContent = true
					content = v
				}
			}
			return !seenType || !seenImageURL || !seenContent
		})
		if itemType == "input_image" && isEmptyBase64DataURI(imageURL) {
			return true
		}
		if seenContent {
			return openAIJSONValueMayContainEmptyBase64InputImage(content)
		}
		return false
	}
	return false
}

func sanitizeEmptyBase64InputImagesInOpenAIBody(body []byte) ([]byte, bool, error) {
	if !openAIRequestBodyMayContainEmptyBase64InputImage(body) {
		return body, false, nil
	}

	var reqBody map[string]any
	if err := json.Unmarshal(body, &reqBody); err != nil {
		return body, false, fmt.Errorf("sanitize request body: %w", err)
	}
	if !sanitizeEmptyBase64InputImagesInOpenAIRequestBodyMap(reqBody) {
		return body, false, nil
	}
	normalized, err := marshalOpenAIUpstreamJSON(reqBody)
	if err != nil {
		return body, false, fmt.Errorf("serialize sanitized request body: %w", err)
	}
	return normalized, true, nil
}

func sanitizeEmptyBase64InputImagesInOpenAIRequestBodyMap(reqBody map[string]any) bool {
	if reqBody == nil {
		return false
	}
	input, ok := reqBody["input"]
	if !ok {
		return false
	}
	normalizedInput, changed := sanitizeEmptyBase64InputImagesInOpenAIInput(input)
	if !changed {
		return false
	}
	reqBody["input"] = normalizedInput
	return true
}

func sanitizeEmptyBase64InputImagesInOpenAIInput(input any) (any, bool) {
	items, ok := input.([]any)
	if !ok {
		return input, false
	}

	normalizedItems := make([]any, 0, len(items))
	changed := false
	for _, item := range items {
		itemMap, ok := item.(map[string]any)
		if !ok {
			normalizedItems = append(normalizedItems, item)
			continue
		}
		if shouldDropEmptyBase64InputImagePart(itemMap) {
			changed = true
			continue
		}
		content, ok := itemMap["content"]
		if !ok {
			normalizedItems = append(normalizedItems, itemMap)
			continue
		}
		parts, ok := content.([]any)
		if !ok {
			normalizedItems = append(normalizedItems, itemMap)
			continue
		}

		normalizedParts := make([]any, 0, len(parts))
		itemChanged := false
		for _, part := range parts {
			if shouldDropEmptyBase64InputImagePart(part) {
				changed = true
				itemChanged = true
				continue
			}
			normalizedParts = append(normalizedParts, part)
		}
		if itemChanged {
			if len(normalizedParts) == 0 {
				continue
			}
			itemMap["content"] = normalizedParts
		}
		normalizedItems = append(normalizedItems, itemMap)
	}
	if !changed {
		return input, false
	}
	return normalizedItems, true
}

func shouldDropEmptyBase64InputImagePart(part any) bool {
	partMap, ok := part.(map[string]any)
	if !ok {
		return false
	}
	typeValue, _ := partMap["type"].(string)
	if strings.TrimSpace(typeValue) != "input_image" {
		return false
	}
	imageURL, _ := partMap["image_url"].(string)
	return isEmptyBase64DataURI(imageURL)
}

func isEmptyBase64DataURI(raw string) bool {
	if !strings.HasPrefix(raw, "data:") {
		return false
	}
	rest := strings.TrimPrefix(raw, "data:")
	semicolonIdx := strings.Index(rest, ";")
	if semicolonIdx < 0 {
		return false
	}
	rest = rest[semicolonIdx+1:]
	if !strings.HasPrefix(rest, "base64,") {
		return false
	}
	payload := strings.TrimPrefix(rest, "base64,")
	for i := 0; i < len(payload); {
		if b := payload[i]; b < 0x80 {
			if b != ' ' && b != '\t' && b != '\n' && b != '\r' && b != '\v' && b != '\f' {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(payload[i:])
		if !unicode.IsSpace(r) {
			return false
		}
		i += size
	}
	return true
}

func getOpenAIRequestBodyMap(_ *gin.Context, body []byte) (map[string]any, error) {
	var reqBody map[string]any
	if err := json.Unmarshal(body, &reqBody); err != nil {
		return nil, fmt.Errorf("parse request: %w", err)
	}
	return reqBody, nil
}

// extractOpenAIReasoningEffort 的模型候选语义同 extractOpenAIReasoningEffortFromBody。
func extractOpenAIReasoningEffort(reqBody map[string]any, modelCandidates ...string) *string {
	if value, present := getOpenAIReasoningEffortFromReqBody(reqBody); present {
		if value == "" {
			return nil
		}
		return &value
	}

	value := deriveOpenAIReasoningEffortFromModelCandidates(modelCandidates)
	if value == "" {
		return nil
	}
	return &value
}

func normalizeOpenAIReasoningEffort(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}

	// Normalize separators for "x-high"/"x_high" variants.
	value = strings.NewReplacer("-", "", "_", "", " ", "").Replace(value)

	switch value {
	case "none", "minimal":
		return ""
	case "low", "medium", "high":
		return value
	case "xhigh", "extrahigh", "max":
		return "xhigh"
	default:
		// Only store known effort levels for now to keep UI consistent.
		return ""
	}
}

func normalizeOpenAIReasoningEffortForModel(raw, model string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "max") && supportsOpenAIReasoningEffortMax(model) {
		return "max"
	}
	return normalizeOpenAIReasoningEffort(raw)
}

// supportsOpenAIReasoningEffortMax reports model families whose upstream scale
// has a distinct max level. Other models keep the legacy max -> xhigh behavior.
func supportsOpenAIReasoningEffortMax(model string) bool {
	if isOpenAIGPT6Model(model) || isOpenAIGPT56Model(model) {
		return true
	}

	normalized := strings.ToLower(lastOpenAIModelSegment(model))
	normalized = strings.ReplaceAll(normalized, "_", "-")
	switch {
	case normalized == "minimax-m4":
		return true
	case strings.HasPrefix(normalized, "deepseek-v4"), strings.HasPrefix(normalized, "deepseek-flash"):
		return true
	case strings.HasPrefix(normalized, "glm-"):
		return true
	case strings.HasPrefix(normalized, "kimi-"), strings.HasPrefix(normalized, "moonshot-"):
		return true
	case normalized == "k3" || strings.HasPrefix(normalized, "k3-") || isKimiK31Model(normalized):
		return true
	default:
		return false
	}
}

// validateGPT61SolCompatRequest retains the existing call sites for final validation.
func validateGPT61SolCompatRequest(body []byte, model string) error {
	return validateGPT61CompatRequest(body, model)
}

func validateGPT61CompatRequest(body []byte, model string) error {
	if err := validateGPT61RawEffort(body, model); err != nil {
		return err
	}
	if gjson.GetBytes(body, "thinking.type").String() == "disabled" {
		return openai.ValidateGPT61ReasoningEffort(model, "none")
	}
	return nil
}

// Native Responses policies run in the handler, before account mapping and
// compatibility cleanup. Validate both the post-policy input and the wire body
// against the actual upstream model without applying the policy a second time.
func validateOpenAIResponsesFinalReasoning(policyBody, wireBody []byte, model string) error {
	if err := validateGPT61CompatRequest(policyBody, model); err != nil {
		return err
	}
	return validateGPT61CompatRequest(wireBody, model)
}

// Explicit invalid effort cannot be hidden by conversion or a later mapping.
func validateGPT61RawEffort(body []byte, model string) error {
	if !openai.IsGPT61SolModelSpelling(model) && !openai.IsGPT61TerraModelSpelling(model) && openai.GPT62ModelID(model) == "" {
		return nil
	}
	for _, path := range []string{"reasoning.effort", "reasoning_effort", "output_config.effort"} {
		if err := openai.ValidateGPT61ReasoningEffort(model, gjson.GetBytes(body, path).String()); err != nil {
			return err
		}
	}
	requestedModel := openai.CanonicalizeOpenAIModelAliasSpelling(gjson.GetBytes(body, "model").String())
	for _, effort := range []string{"none", "minimal"} {
		if strings.HasSuffix(strings.ToLower(requestedModel), "-"+effort) {
			return openai.ValidateGPT61ReasoningEffort(model, effort)
		}
	}
	return nil
}
