package service

import "testing"

func TestResolveBillableImageCount(t *testing.T) {
	tests := []struct {
		name          string
		reported      int
		requested     int
		fallbackToOne bool
		want          int
	}{
		{name: "actual count overrides request", reported: 3, requested: 5, want: 3},
		{name: "actual count overrides fallback", reported: 3, requested: 5, fallbackToOne: true, want: 3},
		{name: "count billing falls back to one", requested: 3, fallbackToOne: true, want: 1},
		{name: "token billing preserves request count", requested: 3, want: 3},
		{name: "token billing stream preserves zero", want: 0},
		{name: "negative actual count preserves request", reported: -1, requested: 2, want: 2},
		{name: "negative counts fall back to one", reported: -1, requested: -1, fallbackToOne: true, want: 1},
		{name: "negative counts do not produce negative billing", reported: -1, requested: -1, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveBillableImageCount(tt.reported, tt.requested, tt.fallbackToOne); got != tt.want {
				t.Fatalf("resolveBillableImageCount(%d, %d, %v) = %d, want %d", tt.reported, tt.requested, tt.fallbackToOne, got, tt.want)
			}
		})
	}
}

func TestCountOpenAIImageOutputs_OfficialMultiImageResponse(t *testing.T) {
	body := []byte(`{
		"created": 1792815229,
		"data": [
			{"generation_id": "first", "url": "https://images.example/a.png"},
			{"generation_id": "second", "url": "https://images.example/b.png"},
			{"generation_id": "third", "url": "https://images.example/c.png"}
		],
		"usage": {"input_tokens": 54, "output_tokens": 586, "total_tokens": 640},
		"size": "1024x1024",
		"quality": "low"
	}`)

	count := countOpenAIResponseImageOutputsFromJSONBytes(body)
	if count != 3 {
		t.Fatalf("countOpenAIResponseImageOutputsFromJSONBytes() = %d, want 3", count)
	}
	if got := resolveBillableImageCount(count, 1, false); got != 3 {
		t.Fatalf("resolveBillableImageCount() = %d, want 3", got)
	}
}

func TestImageCountBillingApplies(t *testing.T) {
	tests := []struct {
		name          string
		apiKey        *APIKey
		imageEndpoint bool
		want          bool
	}{
		{name: "missing key", imageEndpoint: true},
		{name: "missing group", apiKey: &APIKey{}, imageEndpoint: true},
		{name: "count billing disabled", apiKey: &APIKey{Group: &Group{}}, imageEndpoint: true},
		{name: "images endpoint", apiKey: &APIKey{Group: &Group{ImageCountBilling: true}}, imageEndpoint: true, want: true},
		{name: "mixed responses keep token billing", apiKey: &APIKey{Group: &Group{ImageCountBilling: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := imageCountBillingApplies(tt.apiKey, tt.imageEndpoint); got != tt.want {
				t.Fatalf("imageCountBillingApplies() = %v, want %v", got, tt.want)
			}
		})
	}
}
