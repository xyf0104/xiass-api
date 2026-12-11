package service

import (
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const OllamaCloudMaxTokensCapExtraKey = "ollama_max_tokens_cap"
const ollamaCloudDefaultMaxTokensCap = 65535

func clampOllamaCloudUpstreamMaxTokens(account *Account, body []byte) []byte {
	if account == nil || len(body) == 0 || !isOllamaCloudOutboundBaseURL(account.GetOpenAIBaseURL()) {
		return body
	}
	return clampOllamaCloudMaxTokens(account, body)
}

func ollamaCloudResponsesUpstreamBaseURL(account *Account) string {
	if account != nil && account.UsesNativeCNResponses() && account.IsAdaptiveAPIProtocol() {
		return account.GetCNProtocolBaseURL(APIProtocolResponses)
	}
	if account == nil {
		return ""
	}
	return account.GetOpenAIBaseURL()
}

func ollamaCloudResponsesMaxOutputTokensClamp(account *Account, upstreamModel string, body []byte) (int64, bool, string) {
	if account == nil || account.Type != AccountTypeAPIKey ||
		!isOllamaCloudOutboundBaseURL(ollamaCloudResponsesUpstreamBaseURL(account)) {
		return 0, false, ""
	}
	cap := ollamaCloudMaxTokensCap(account)
	if cap <= 0 {
		return 0, false, ""
	}
	maxOutput := gjson.GetBytes(body, "max_output_tokens")
	maxTokens := gjson.GetBytes(body, "max_tokens")
	hasOverCapMaxTokens := maxTokens.Exists() && maxTokens.Type == gjson.Number && maxTokens.Int() > cap
	if maxOutput.Exists() {
		if maxOutput.Type == gjson.Number && maxOutput.Int() > cap {
			sourceField := ""
			if maxTokens.Exists() {
				sourceField = "max_tokens"
			}
			return cap, true, sourceField
		}
		if hasOverCapMaxTokens && maxOutput.Type == gjson.Number {
			return maxOutput.Int(), true, "max_tokens"
		}
		return 0, false, ""
	}
	if !hasOverCapMaxTokens {
		return 0, false, ""
	}
	return cap, true, "max_tokens"
}

// ollamaCloudClampResponsesMaxOutputTokensBody 是原生 /v1/responses 出站 body 的
// 字节级 clamp 应用（供 CC→Responses、Messages→Responses 转换路径使用）：命中
// ollama.com 时把 max_output_tokens 改写为 cap，生效值来自 max_tokens 时
// 一并清除残留的 max_tokens。未命中或改写失败时原样返回。
func ollamaCloudClampResponsesMaxOutputTokensBody(account *Account, upstreamModel string, body []byte) []byte {
	cap, ok, sourceField := ollamaCloudResponsesMaxOutputTokensClamp(account, upstreamModel, body)
	if !ok {
		return body
	}
	out, err := sjson.SetBytes(body, "max_output_tokens", cap)
	if err != nil {
		return body
	}
	if sourceField == "max_tokens" {
		if stripped, err := sjson.DeleteBytes(out, "max_tokens"); err == nil {
			out = stripped
		}
	}
	return out
}

func ollamaCloudMaxTokensCap(account *Account) int64 {
	if account == nil || account.Extra == nil {
		return ollamaCloudDefaultMaxTokensCap
	}
	value, ok := account.Extra[OllamaCloudMaxTokensCapExtraKey]
	if !ok {
		return ollamaCloudDefaultMaxTokensCap
	}
	switch number := value.(type) {
	case float64:
		return int64(number)
	case int64:
		return number
	case int:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err == nil {
			return parsed
		}
	}
	return ollamaCloudDefaultMaxTokensCap
}

func clampOllamaCloudMaxTokens(account *Account, body []byte) []byte {
	cap := ollamaCloudMaxTokensCap(account)
	if cap <= 0 || !gjson.ValidBytes(body) {
		return body
	}
	out := body
	clamped := false
	for _, key := range []string{"max_tokens", "max_completion_tokens"} {
		result := gjson.GetBytes(out, key)
		if !result.Exists() || result.Type != gjson.Number || result.Int() <= cap {
			continue
		}
		updated, err := sjson.SetBytes(out, key, cap)
		if err != nil {
			return body
		}
		out = updated
		clamped = true
	}
	if clamped && account != nil {
		logger.L().Debug("openai chat_completions raw: clamped max_tokens for ollama cloud account",
			zap.Int64("account_id", account.ID), zap.Int64("cap", cap))
	}
	return out
}
