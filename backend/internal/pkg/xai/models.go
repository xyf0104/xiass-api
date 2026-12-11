package xai

import (
	"strings"
	"sync/atomic"
)

var runtimeMappingOpts atomic.Value // ModelMappingOptions
var runtimeMappingVersion atomic.Uint64

func init() {
	runtimeMappingOpts.Store(ModelMappingOptions{})
	runtimeMappingVersion.Store(1)
}

func SetRuntimeModelMappingOptions(opts ModelMappingOptions) {
	runtimeMappingOpts.Store(opts)
	runtimeMappingVersion.Add(1)
}

func RuntimeModelMappingOptions() ModelMappingOptions {
	opts, _ := runtimeMappingOpts.Load().(ModelMappingOptions)
	return opts
}

// RuntimeModelMappingVersion returns the current process-wide mapping version.
func RuntimeModelMappingVersion() uint64 {
	return runtimeMappingVersion.Load()
}

// Model describes an xAI model in OpenAI-compatible /models shape.
type Model struct {
	ID          string `json:"id"`
	Object      string `json:"object"`
	Type        string `json:"type,omitempty"`
	Created     int64  `json:"created,omitempty"`
	OwnedBy     string `json:"owned_by"`
	DisplayName string `json:"display_name,omitempty"`
}

// DefaultTextModel is the built-in fallback for empty model fields and Grok
// text aliases (for example, "grok" and "grok-latest").
const DefaultTextModel = "grok-4.5"

const (
	DefaultImagineImageQualityModel  = "grok-imagine-image-quality"
	DefaultImagineImageFastModel     = "grok-imagine-image"
	DefaultImagineImage20Model       = "grok-imagine-image-2.0"
	DefaultImagineVideoModel         = "grok-imagine-video"
	DefaultImagineVideo15Model       = "grok-imagine-video-1.5"
	DefaultImagineVideo15LegacyModel = "grok-imagine-video-1.5-preview"
)

type ModelMappingOptions struct {
	DefaultText          string
	EnableCrossClientMap bool
}

func (o ModelMappingOptions) defaultText() string {
	if model := strings.TrimSpace(o.DefaultText); model != "" {
		return model
	}
	return DefaultTextModel
}

var defaultModels = []Model{
	{ID: "grok-4.7", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.7"},
	{ID: "grok-4.5", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.5"},
	{ID: "grok-4.3", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.3"},
	{ID: "grok-build-0.1", Object: "model", OwnedBy: "xai", DisplayName: "Grok Build 0.1"},
	{ID: "grok-composer-2.5-fast", Object: "model", OwnedBy: "xai", DisplayName: "Grok Composer 2.5 Fast"},
	{ID: "grok-4.20-0309-reasoning", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.20 Reasoning"},
	{ID: "grok-4.20-0309-non-reasoning", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.20 Non Reasoning"},
	{ID: "grok-4.20-multi-agent-0309", Object: "model", OwnedBy: "xai", DisplayName: "Grok 4.20 Multi Agent"},
	{ID: "grok-imagine", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine"},
	{ID: "grok-imagine-image", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Image"},
	{ID: DefaultImagineImage20Model, Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Image 2.0"},
	{ID: "grok-imagine-image-quality", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Image Quality"},
	{ID: "grok-imagine-edit", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Edit"},
	{ID: "grok-imagine-video", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Video"},
	{ID: "grok-imagine-video-1.5", Object: "model", OwnedBy: "xai", DisplayName: "Grok Imagine Video 1.5"},
}

// grokTextResponsesModelAliases contains Grok text aliases accepted by the
// Responses path. Keep this separate from DefaultModelMapping so XIASS's
// existing catalog and administrator-managed mappings remain unchanged.
var grokTextResponsesModelAliases = map[string]string{
	"grok":                         DefaultTextModel,
	"grok-latest":                  DefaultTextModel,
	"grok-4.7":                     "grok-4.7",
	"grok-4.7-latest":              "grok-4.7",
	"grok-4.6":                     "grok-4.6",
	"grok-4.6-latest":              "grok-4.6",
	"grok-4.5":                     DefaultTextModel,
	"grok-4.5-latest":              DefaultTextModel,
	"grok-4.3":                     "grok-4.3",
	"grok-4.3-latest":              "grok-4.3",
	"grok-3-mini":                  "grok-3-mini",
	"grok-3-mini-fast":             "grok-3-mini-fast",
	"grok-build":                   "grok-build-0.1",
	"grok-build-latest":            DefaultTextModel,
	"grok-build-0.1":               "grok-build-0.1",
	"grok-composer-2.5-fast":       "grok-composer-2.5-fast",
	"grok-composer":                "grok-composer-2.5-fast",
	"composer-2.5":                 "grok-composer-2.5-fast",
	"grok-4.20-reasoning":          "grok-4.20-0309-reasoning",
	"grok-4.20-0309-reasoning":     "grok-4.20-0309-reasoning",
	"grok-4.20-non-reasoning":      "grok-4.20-0309-non-reasoning",
	"grok-4.20-0309-non-reasoning": "grok-4.20-0309-non-reasoning",
	"grok-4.20-multi-agent":        "grok-4.20-multi-agent-0309",
	"grok-4.20-multi-agent-latest": "grok-4.20-multi-agent-0309",
	"grok-4.20-multi-agent-0309":   "grok-4.20-multi-agent-0309",
}

func DefaultModels() []Model {
	out := make([]Model, len(defaultModels))
	copy(out, defaultModels)
	return out
}

func DefaultModelIDs() []string {
	models := DefaultModels()
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	return ids
}

func DefaultModelMapping() map[string]string {
	return ModelMappingWithOptions(RuntimeModelMappingOptions())
}

func ModelMappingWithOptions(opts ModelMappingOptions) map[string]string {
	mapping := make(map[string]string, len(defaultModels)+5)
	for _, model := range defaultModels {
		mapping[model.ID] = model.ID
	}
	mapping["grok"] = "grok-4.5"
	mapping["grok-latest"] = "grok-4.5"
	mapping["grok-4.7-latest"] = "grok-4.7"
	mapping["grok-4.5-latest"] = "grok-4.5"
	mapping["grok-build"] = "grok-build-0.1"
	mapping["grok-build-latest"] = "grok-4.5"
	mapping["grok-composer"] = "grok-composer-2.5-fast"
	mapping["composer-2.5"] = "grok-composer-2.5-fast"
	mapping["grok-4.20-reasoning"] = "grok-4.20-0309-reasoning"
	mapping["grok-4.20-non-reasoning"] = "grok-4.20-0309-non-reasoning"
	for alias, canonical := range grokTextResponsesModelAliases {
		mapping[alias] = canonical
	}
	defaultText := opts.defaultText()
	mapping["grok"] = defaultText
	mapping["grok-latest"] = defaultText
	if opts.EnableCrossClientMap {
		for _, pattern := range []string{"gpt-*", "codex-*", "o1*", "o3*", "o4*", "claude-*"} {
			mapping[pattern] = defaultText
		}
	}
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	for _, key := range keys {
		if strings.Contains(key, "*") {
			continue
		}
		for _, prefix := range []string{"xai/", "x-ai/", "grok/"} {
			mapping[prefix+key] = mapping[key]
		}
	}
	return mapping
}

// StripGrokProviderPrefix removes common provider prefixes accepted for
// xAI/Grok models, returning the native model ID.
func StripGrokProviderPrefix(model string) string {
	trimmed := strings.TrimSpace(model)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"xai/", "x-ai/", "grok/"} {
		if strings.HasPrefix(lower, prefix) {
			return strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func IsGrokModelID(model string) bool {
	normalized := strings.ToLower(StripGrokProviderPrefix(model))
	return strings.HasPrefix(normalized, "grok") || strings.HasPrefix(normalized, "imagine")
}

func IsGrokImagineModel(model string) bool {
	normalized := strings.ToLower(StripGrokProviderPrefix(model))
	if strings.HasPrefix(normalized, "imagine") {
		return true
	}
	switch {
	case normalized == "grok-imagine",
		normalized == "grok-imagine-1",
		normalized == "grok-imagine-edit",
		normalized == "grok-video-1.5":
		return true
	case strings.HasPrefix(normalized, "grok-imagine-image"),
		strings.HasPrefix(normalized, "grok-imagine-video"):
		return true
	default:
		return false
	}
}

func IsGrokTextResponsesModelID(model string) bool {
	_, ok := grokTextResponsesModelAliases[strings.ToLower(StripGrokProviderPrefix(model))]
	return ok
}

func ResolveDefaultTextModel(model string, defaultText ...string) string {
	if trimmed := strings.TrimSpace(model); trimmed != "" {
		return trimmed
	}
	if len(defaultText) > 0 && strings.TrimSpace(defaultText[0]) != "" {
		return strings.TrimSpace(defaultText[0])
	}
	return DefaultTextModel
}

// ResolveGrokTextResponsesModelID canonicalizes a Grok text alias before it is
// sent upstream. Empty values and aliases that resolve to DefaultTextModel use
// the optional caller-provided default when present.
func ResolveGrokTextResponsesModelID(model string, defaultText ...string) string {
	fallback := DefaultTextModel
	if len(defaultText) > 0 && strings.TrimSpace(defaultText[0]) != "" {
		fallback = strings.TrimSpace(defaultText[0])
	}
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return fallback
	}
	normalized := strings.ToLower(StripGrokProviderPrefix(trimmed))
	if canonical, ok := grokTextResponsesModelAliases[normalized]; ok {
		if canonical == DefaultTextModel {
			return fallback
		}
		return canonical
	}
	return StripGrokProviderPrefix(trimmed)
}

// CanonicalImagineVideoModel normalizes video aliases into stable pricing keys.
func CanonicalImagineVideoModel(model string) string {
	m := strings.ToLower(StripGrokProviderPrefix(model))
	switch {
	case m == "" || m == DefaultImagineVideoModel || m == "grok-imagine-video-preview":
		return DefaultImagineVideoModel
	case strings.HasPrefix(m, "grok-imagine-video-1.5") || m == "grok-video-1.5":
		return DefaultImagineVideo15Model
	default:
		return m
	}
}
