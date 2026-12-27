package agent

import (
	"context"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type fakeModelService struct {
	view modelcfg.View
	err  error
}

func (f fakeModelService) Get(context.Context, string) (modelcfg.View, error) {
	return f.view, f.err
}

func (f fakeModelService) Resolve(context.Context, sqlkit.Querier, string) (modelcfg.Resolved, error) {
	return modelcfg.Resolved{}, f.err
}

func configuredService() modelcfg.View {
	return modelcfg.View{
		BaseURL: "https://api.example.com/v1", API: modelcfg.APIOpenAICompletions,
		Models: []modelcfg.Model{
			{ID: "fast", Name: "Fast"},
			{ID: "reasoner", Reasoning: true},
		},
		DefaultModel: "fast", APIKeyConfigured: true,
	}
}

// The official runtime must save a model the workspace endpoint actually offers; otherwise the
// run would fail only after the user left the form.
func TestAdoptOfficialModelRequiresOfferedModel(t *testing.T) {
	service := &Service{models: fakeModelService{view: configuredService()}}

	cfg := storedConfig{Model: "reasoner", ThinkingLevel: "high"}
	if err := service.adoptOfficialModel(context.Background(), "ws", &cfg, false); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if cfg.Model != "reasoner" || cfg.ThinkingLevel != "high" {
		t.Fatalf("cfg = %+v, want the selected model kept", cfg)
	}

	cfg = storedConfig{Model: "unknown"}
	err := service.adoptOfficialModel(context.Background(), "ws", &cfg, false)
	if err == nil {
		t.Fatal("a model outside the workspace service must be rejected")
	}
	assertReason(t, err, v1.ErrUnsupported, "model_not_in_service")
}

func TestAdoptOfficialModelUsesServiceDefault(t *testing.T) {
	service := &Service{models: fakeModelService{view: configuredService()}}
	cfg := storedConfig{}
	if err := service.adoptOfficialModel(context.Background(), "ws", &cfg, false); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if cfg.Model != "fast" {
		t.Fatalf("model = %q, want the service default", cfg.Model)
	}
}

// Thinking levels are only meaningful for a model that declares reasoning support.
func TestAdoptOfficialModelRejectsThinkingWithoutReasoning(t *testing.T) {
	service := &Service{models: fakeModelService{view: configuredService()}}
	cfg := storedConfig{Model: "fast", ThinkingLevel: "high"}
	err := service.adoptOfficialModel(context.Background(), "ws", &cfg, false)
	if err == nil {
		t.Fatal("thinking level on a non-reasoning model must be rejected")
	}
	if details := errorDetails(t, err); details["reason"] != "model_not_reasoning" {
		t.Fatalf("details = %v, want model_not_reasoning", details)
	}
}

func TestAdoptOfficialModelRejectsFastMode(t *testing.T) {
	service := &Service{models: fakeModelService{view: configuredService()}}
	cfg := storedConfig{Model: "reasoner"}
	err := service.adoptOfficialModel(context.Background(), "ws", &cfg, true)
	if err == nil {
		t.Fatal("the official runtime has no fast-mode tier; it must not accept the switch")
	}
	if details := errorDetails(t, err); details["reason"] != "official_runtime_no_fast_mode" {
		t.Fatalf("details = %v", details)
	}
}

func TestAdoptOfficialModelRequiresConfiguredService(t *testing.T) {
	service := &Service{models: fakeModelService{view: modelcfg.View{Models: []modelcfg.Model{}}}}
	cfg := storedConfig{}
	err := service.adoptOfficialModel(context.Background(), "ws", &cfg, false)
	if err == nil {
		t.Fatal("an empty model service must block saving")
	}
	if details := errorDetails(t, err); details["reason"] != "model_service_unconfigured" {
		t.Fatalf("details = %v, want model_service_unconfigured", details)
	}
}
