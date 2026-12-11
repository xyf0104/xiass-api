package service

import "strings"

// Keep mapping admission separate from retirement checks so compact mappings
// can be checked against their actual upstream model without recursion.
func (a *Account) isModelMappingSupported(requestedModel string) bool {
	if a == nil {
		return false
	}
	if a.Platform == PlatformAntigravity {
		return mapAntigravityModel(a, requestedModel) != ""
	}
	if a.IsOpenAIPassthroughEnabled() {
		if a.IsOpenAIOAuthLike() && !isOpenAIOAuthServableModel(requestedModel) {
			return false
		}
		if !a.IsOpenAIPassthroughModelFilterEnabled() {
			return true
		}
		mapping := a.GetModelMapping()
		return len(mapping) == 0 || mappingSupportsRequestedModel(mapping, strings.TrimSpace(requestedModel))
	}
	mapping := a.GetModelMapping()
	if len(mapping) == 0 {
		if a.IsOpenAIOAuth() {
			return isOpenAIOAuthServableModel(requestedModel)
		}
		if a.Platform == PlatformDeepseek {
			return isDeepseekServableModel(requestedModel)
		}
		if a.IsOllamaCloud() {
			for _, model := range ollamaCloudOutboundModelNames(a) {
				if model == strings.TrimSpace(requestedModel) {
					return true
				}
			}
			return false
		}
		// API-key accounts claim Luna only after its mapping is confirmed.
		if a.IsOpenAI() && normalizeKnownOpenAICodexModel(requestedModel) == "gpt-5.6-luna" {
			return false
		}
		return true
	}
	if a.IsOllamaCloud() {
		mapped, matched := a.ResolveMappedModel(requestedModel)
		return matched && strings.TrimSpace(mapped) != ""
	}
	if mappingSupportsRequestedModel(mapping, requestedModel) {
		return true
	}
	normalized := normalizeRequestedModelForLookup(a.Platform, requestedModel)
	return normalized != requestedModel && mappingSupportsRequestedModel(mapping, normalized)
}
