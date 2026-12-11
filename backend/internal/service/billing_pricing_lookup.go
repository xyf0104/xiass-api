package service

import (
	"context"
	"strings"
)

// Restore the concrete pricing platform when billing runs in an async worker.
func usagePricingContext(ctx context.Context, apiKey *APIKey, platform string) context.Context {
	if apiKey == nil || apiKey.Group == nil || apiKey.Group.Platform != PlatformComposite {
		return ctx
	}
	if _, resolved := ResolvedTargetPlatformFromContext(ctx); resolved {
		return ctx
	}
	platform = strings.TrimSpace(platform)
	if platform == "" || platform == PlatformComposite {
		return ctx
	}
	return WithResolvedTargetPlatform(ctx, platform)
}

// normalizePricingModelNameForLookup provides a fallback after an exact lookup
// misses. Literal names remain distinct in pricing and cache keys.
func normalizePricingModelNameForLookup(model string) (string, bool) {
	trimmed := strings.TrimSpace(model)
	index := strings.LastIndex(trimmed, ":")
	if index <= 0 || index == len(trimmed)-1 {
		return "", false
	}
	return trimmed[:index], true
}
