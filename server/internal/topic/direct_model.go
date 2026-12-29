package topic

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DirectModelCatalog reads workspace direct-model defaults and selectable model presets.
type DirectModelCatalog interface {
	GetDirectModels(ctx context.Context, workspaceID string) (modelcfg.DirectModelConfig, error)
}

// DirectModelManager manages hidden topic-scoped direct-model entities without creating an import cycle.
type DirectModelManager interface {
	PrepareDirectModel(ctx context.Context, workspaceID string, spec modelcfg.ResolvedDirectModel) error
	CreateDirectModelTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, visibility string, spec modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error)
	UpdateDirectModelTx(ctx context.Context, tx pgx.Tx, workspaceID, actorID, agentID, visibility string, spec modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error)
	SyncDirectModelVisibilityTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, visibility string) error
	LoadDirectModels(ctx context.Context, q sqlkit.Querier, workspaceID string, agentIDs []string) (map[string]modelcfg.DirectModelInfo, error)
}

// SetDirectModels wires workspace direct-model config lookup and lifecycle management.
func (s *Service) SetDirectModels(catalog DirectModelCatalog, manager DirectModelManager) {
	s.directModelCatalog = catalog
	s.directModels = manager
}

func (s *Service) loadDirectModelConfig(ctx context.Context, workspaceID string) (modelcfg.DirectModelConfig, error) {
	if s.directModels == nil {
		return modelcfg.DirectModelConfig{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "direct_model_unavailable"})
	}
	cfg := modelcfg.DirectModelConfig{DefaultRuntimeKind: "machine", Models: []modelcfg.DirectModelPreset{}}
	if s.directModelCatalog != nil {
		loaded, err := s.directModelCatalog.GetDirectModels(ctx, workspaceID)
		if err != nil {
			return modelcfg.DirectModelConfig{}, err
		}
		cfg = loaded
	}
	return cfg, nil
}

func (s *Service) resolveDirectModel(ctx context.Context, workspaceID string, in DirectModelInput) (modelcfg.ResolvedDirectModel, error) {
	cfg, err := s.loadDirectModelConfig(ctx, workspaceID)
	if err != nil {
		return modelcfg.ResolvedDirectModel{}, err
	}
	return modelcfg.ResolveDirectModel(cfg, in)
}

func (s *Service) resolveDirectModelUpdate(ctx context.Context, q sqlkit.Querier, workspaceID string,
	item topicRow, cfg modelcfg.DirectModelConfig, in DirectModelInput) (modelcfg.ResolvedDirectModel, error) {

	if item.DirectModelAgentID != "" && strings.TrimSpace(in.PresetID) == "" {
		loaded, err := s.directModels.LoadDirectModels(ctx, q, workspaceID, []string{item.DirectModelAgentID})
		if err != nil {
			return modelcfg.ResolvedDirectModel{}, err
		}
		if current, ok := loaded[item.DirectModelAgentID]; ok {
			current.PresetID = item.DirectModelPresetID
			return modelcfg.ResolveDirectModelUpdate(cfg, current, in)
		}
	}
	return modelcfg.ResolveDirectModel(cfg, in)
}

func (s *Service) hydrateDirectModel(ctx context.Context, q sqlkit.Querier, workspaceID string, item topicRow, out *Topic) error {
	if item.DirectModelAgentID == "" || s.directModels == nil {
		return nil
	}
	loaded, err := s.directModels.LoadDirectModels(ctx, q, workspaceID, []string{item.DirectModelAgentID})
	if err != nil {
		return err
	}
	if info, ok := loaded[item.DirectModelAgentID]; ok {
		info.PresetID = item.DirectModelPresetID
		out.DirectModel = &info
	}
	return nil
}

func (s *Service) hydrateDirectModels(ctx context.Context, workspaceID string, rows []topicRow, topics []Topic) error {
	if s.directModels == nil || len(rows) == 0 {
		return nil
	}
	agentIDs := make([]string, 0)
	for _, row := range rows {
		if row.DirectModelAgentID != "" {
			agentIDs = append(agentIDs, row.DirectModelAgentID)
		}
	}
	if len(agentIDs) == 0 {
		return nil
	}
	loaded, err := s.directModels.LoadDirectModels(ctx, s.pool, workspaceID, agentIDs)
	if err != nil {
		return err
	}
	for i, row := range rows {
		if row.DirectModelAgentID == "" {
			continue
		}
		if info, ok := loaded[row.DirectModelAgentID]; ok {
			info.PresetID = row.DirectModelPresetID
			copyInfo := info
			topics[i].DirectModel = &copyInfo
		}
	}
	return nil
}
