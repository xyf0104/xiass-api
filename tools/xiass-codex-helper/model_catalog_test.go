package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestXIASSModelCatalogAddsGPT6WithoutCredentials(t *testing.T) {
	data, err := buildModelCatalogJSON(
		"gpt-6-astra",
		[]string{"gpt-5.6-sol", "gpt-5.6-luna"},
		syntheticNativeDescriptors(t),
	)
	if err != nil {
		t.Fatal(err)
	}
	var catalog modelCatalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, model := range catalog.Models {
		if model.Slug == "gpt-6-astra" {
			found = model.Visibility == "list" && model.SupportedInAPI
		}
	}
	if !found {
		t.Fatal("XIASS GPT-6 model is not visible and API-enabled in the generated catalog")
	}
	for _, secret := range []string{"api." + strings.Join([]string{"xiass", "com"}, "."), "Bearer ", "experimental_bearer_token", "api_key"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("generated model catalog contains forbidden connection data %q", secret)
		}
	}
}

func TestGenericModelCatalogDoesNotAddXIASSGPT6(t *testing.T) {
	data, err := buildModelCatalogJSON(
		"relay-model",
		[]string{"relay-model", "relay-fast"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "gpt-6-astra") {
		t.Fatal("generic compatible API catalog was augmented with the XIASS-only GPT-6 model")
	}
}

func TestGenericModelCatalogKeepsReturnedGPT6(t *testing.T) {
	data, err := buildModelCatalogJSON(
		"gpt-6-astra",
		[]string{"gpt-6-astra", "relay-fast"},
		syntheticNativeDescriptors(t),
	)
	if err != nil {
		t.Fatal(err)
	}
	var catalog modelCatalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, model := range catalog.Models {
		if model.Slug == "gpt-6-astra" {
			if !model.SupportedInAPI || !modelCatalogContains(model.InputModalities, "image") || !model.SupportsSearchTool {
				t.Fatalf("returned generic GPT-6 lost capabilities: %+v", model)
			}
			return
		}
	}
	t.Fatal("a generic API's returned GPT-6 model was removed from the local catalog")
}

func TestGPT63ImageInputCatalog(t *testing.T) {
	const slug = "gpt-6.3-astra"
	if got := strings.Join(newCatalogModel(slug).InputModalities, ","); got != "text,image" {
		t.Fatal(got)
	}
	const legacy = `{"slug":"gpt-6.3-astra","description":"OpenAI GPT coding model routed through Sub2API.","default_reasoning_level":"none","input_modalities":["text"],"custom":true}`
	catalog := discoveredModelCatalog{Descriptors: map[string]json.RawMessage{slug: json.RawMessage(legacy)}}
	repairLegacyXIASSCatalog("relay.example", catalog)
	if string(catalog.Descriptors[slug]) != legacy {
		t.Fatal("third-party modalities changed")
	}
	site, err := parseSiteURL(defaultXIASSAPIURL)
	if err != nil {
		t.Fatal(err)
	}
	repairLegacyXIASSCatalog(site.Hostname(), catalog)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(catalog.Descriptors[slug], &fields); err != nil || string(fields["input_modalities"]) != `["text","image"]` || string(fields["custom"]) != "true" {
		t.Fatalf("legacy repair failed: %v, %s", err, catalog.Descriptors[slug])
	}
}

func TestGPT63CatalogRestoresConfigurableReasoningWhenNativeDescriptorIsStale(t *testing.T) {
	stale := map[string]json.RawMessage{
		"gpt-6.3-astra": json.RawMessage(`{"slug":"gpt-6.3-astra","supported_reasoning_levels":[{"effort":"none","description":"default"}],"default_reasoning_level":"none"}`),
		"gpt-6.3-sol":   json.RawMessage(`{"slug":"gpt-6.3-sol","supported_reasoning_levels":[{"effort":"none","description":"default"}],"default_reasoning_level":"none"}`),
	}
	data, err := buildModelCatalogJSON("gpt-6.3-astra", []string{"gpt-6.3-astra", "gpt-6.3-sol"}, stale)
	if err != nil {
		t.Fatal(err)
	}
	var catalog modelCatalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for _, model := range catalog.Models {
		if model.Slug != "gpt-6.3-astra" && model.Slug != "gpt-6.3-sol" {
			continue
		}
		if model.DefaultReasoningLevel == "none" || len(model.SupportedReasoningLevels) != len(catalogReasoningLevels) {
			t.Fatalf("%s retained stale reasoning metadata: default=%q levels=%v", model.Slug, model.DefaultReasoningLevel, model.SupportedReasoningLevels)
		}
		if !modelCatalogHasReasoningLevel(model.SupportedReasoningLevels, "ultra") {
			t.Fatalf("%s is missing ultra reasoning", model.Slug)
		}
		for _, level := range catalogReasoningLevels {
			if !modelCatalogHasReasoningLevel(model.SupportedReasoningLevels, level.Effort) {
				t.Fatalf("%s is missing reasoning level %q", model.Slug, level.Effort)
			}
		}
	}
}

func TestGPT63CatalogPreservesRealProviderReasoningMetadata(t *testing.T) {
	levels := []modelCatalogReasoningLevel{{Effort: "high", Description: "provider-defined"}}
	provider := map[string]json.RawMessage{
		"gpt-6.3-astra": json.RawMessage(`{"slug":"gpt-6.3-astra","supported_reasoning_levels":[{"effort":"high","description":"provider-defined"}],"default_reasoning_level":"high"}`),
	}
	data, err := buildModelCatalogJSON("gpt-6.3-astra", []string{"gpt-6.3-astra"}, provider)
	if err != nil {
		t.Fatal(err)
	}
	var catalog modelCatalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].DefaultReasoningLevel != levels[0].Effort || len(catalog.Models[0].SupportedReasoningLevels) != 1 {
		t.Fatalf("provider reasoning metadata was unexpectedly replaced: %+v", catalog.Models)
	}
}

func modelCatalogHasReasoningLevel(levels []modelCatalogReasoningLevel, effort string) bool {
	for _, level := range levels {
		if level.Effort == effort {
			return true
		}
	}
	return false
}

func TestGeneratedModelCatalogLoadsInInstalledCodex(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("installed Codex catalog parser check is available on the macOS development host")
	}
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("installed Codex binary is unavailable")
	}
	home := t.TempDir()
	catalogPath := filepath.Join(home, "model-catalog.json")
	models := []string{"gpt-5.6-sol", "gpt-6-astra", "gpt-6.3-astra", "gpt-6.3-sol", "future-codex-model"}
	data, err := buildModelCatalogJSON(
		"gpt-6-astra",
		models,
		syntheticNativeDescriptors(t),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	configValue := `model_catalog_json="` + escapeTOML(catalogPath) + `"`
	command := exec.Command(binary, "debug", "-c", configValue, "models")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "CODEX_HOME=" + home, "TMPDIR=" + home,
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1"}
	// Startup warnings belong to stderr, not the JSON parser input.
	output, err := command.Output()
	if err != nil {
		t.Fatal("installed Codex rejected generated catalog; output withheld")
	}
	var parsed modelCatalogFile
	if err := json.Unmarshal(output, &parsed); err != nil {
		t.Fatalf("decode Codex catalog output: %v", err)
	}
	for _, id := range models {
		found := false
		for _, model := range parsed.Models {
			if model.Slug == id {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("installed Codex did not expose model %s", id)
		}
	}
}
