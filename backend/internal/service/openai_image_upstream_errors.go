package service

import (
	"strings"

	"github.com/tidwall/gjson"
)

// Missing models must not be treated as missing native image endpoints.
func isOpenAICompatibleModelNotFoundBody(respBody []byte) bool {
	if code := strings.TrimSpace(extractUpstreamErrorCode(respBody)); code != "" {
		return strings.EqualFold(code, "model_not_found")
	}
	message := strings.ToLower(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
	if message == "" && !gjson.ValidBytes(respBody) {
		message = strings.ToLower(strings.TrimSpace(string(respBody)))
	}
	return strings.Contains(message, "unknown provider for model") ||
		strings.Contains(message, "unknown model") ||
		strings.Contains(message, "model not found") ||
		strings.Contains(message, "model is not supported")
}
