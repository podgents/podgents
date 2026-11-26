package modelcfg

import (
	"encoding/json"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// A saved false must survive the round trip: if the field were omitted, rediscovery would treat
// "not reported" as "detected on" and re-enable thinking the operator turned off.
func TestModelSerializesExplicitReasoningAndVisionFalse(t *testing.T) {
	data, err := json.Marshal(Model{ID: "m", Reasoning: false, Vision: false})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"reasoning":false`) || !strings.Contains(string(data), `"vision":false`) {
		t.Fatalf("json = %s, want explicit reasoning and vision flags", data)
	}
}

func TestNormalizeAcceptsCompatibleEndpoint(t *testing.T) {
	baseURL, api, models, defaultModel, err := normalize(Write{
		BaseURL: "https://gateway.example.com/v1/",
		API:     APIOpenAICompletions,
		Models: []Model{
			{ID: "zeta", ThinkingLevels: []string{"high", "low", "high", "off", "bogus"}},
			{ID: "alpha", Name: "Alpha", ContextWindow: 128000, MaxTokens: 8192},
		},
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if baseURL != "https://gateway.example.com/v1" {
		t.Fatalf("base_url = %q, want the trailing slash removed", baseURL)
	}
	if api != APIOpenAICompletions {
		t.Fatalf("api = %q", api)
	}
	// The catalog is sorted so the same input always produces the same stored form.
	if len(models) != 2 || models[0].ID != "alpha" || models[1].ID != "zeta" {
		t.Fatalf("models = %+v, want sorted ids", models)
	}
	if defaultModel != "alpha" {
		t.Fatalf("default_model = %q, want the first model", defaultModel)
	}
	// Declared levels are filtered to Pi's set, deduplicated and kept in Pi's order; declaring
	// levels also marks the model as reasoning-capable.
	if !models[1].Reasoning || !equalStrings(models[1].ThinkingLevels, []string{"low", "high"}) {
		t.Fatalf("zeta = %+v, want deduplicated levels", models[1])
	}
}

func TestNormalizeRejectsIncompleteConfiguration(t *testing.T) {
	cases := []struct {
		name string
		in   Write
		code v1.ErrorCode
	}{
		{"relative url", Write{BaseURL: "gateway.example.com", Models: []Model{{ID: "m"}}}, v1.ErrInvalidArgument},
		{"no models", Write{BaseURL: "https://api.example.com", Models: nil}, v1.ErrInvalidArgument},
		{"empty model id", Write{BaseURL: "https://api.example.com", Models: []Model{{ID: " "}}}, v1.ErrInvalidArgument},
		{"duplicate model", Write{BaseURL: "https://api.example.com", Models: []Model{{ID: "m"}, {ID: "m"}}}, v1.ErrInvalidArgument},
		{"unknown default", Write{BaseURL: "https://api.example.com", Models: []Model{{ID: "m"}}, DefaultModel: "other"}, v1.ErrInvalidArgument},
		{"unknown api", Write{BaseURL: "https://api.example.com", API: "grpc", Models: []Model{{ID: "m"}}}, v1.ErrInvalidArgument},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, _, _, _, err := normalize(test.in)
			if err == nil {
				t.Fatal("expected a validation error")
			}
			apiErr, ok := err.(v1.APIError)
			if !ok || apiErr.Code != test.code {
				t.Fatalf("error = %v, want code %s", err, test.code)
			}
		})
	}
}
