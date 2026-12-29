package topic

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type spyDirectModelCatalog struct {
	cfg modelcfg.DirectModelConfig
}

func (s spyDirectModelCatalog) GetDirectModels(context.Context, string) (modelcfg.DirectModelConfig, error) {
	return s.cfg, nil
}

type spyDirectModelManager struct {
	prepareCalls int
	loaded       map[string]modelcfg.DirectModelInfo
}

func (s *spyDirectModelManager) PrepareDirectModel(context.Context, string, modelcfg.ResolvedDirectModel) error {
	s.prepareCalls++
	return nil
}

func (s *spyDirectModelManager) CreateDirectModelTx(context.Context, pgx.Tx, string, string, string, modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error) {
	return modelcfg.DirectModelInfo{}, nil
}

func (s *spyDirectModelManager) UpdateDirectModelTx(context.Context, pgx.Tx, string, string, string, string, modelcfg.ResolvedDirectModel) (modelcfg.DirectModelInfo, error) {
	return modelcfg.DirectModelInfo{}, nil
}

func (s *spyDirectModelManager) SyncDirectModelVisibilityTx(context.Context, pgx.Tx, string, string, string) error {
	return nil
}

func (s *spyDirectModelManager) LoadDirectModels(context.Context, sqlkit.Querier, string, []string) (map[string]modelcfg.DirectModelInfo, error) {
	return s.loaded, nil
}

func TestPrepareDirectModelUpdateSkipsProvisioningOnRejectedRequests(t *testing.T) {
	cfg := modelcfg.DirectModelConfig{
		DefaultRuntimeKind: "official",
		DefaultModelID:     "r1",
		Models:             []modelcfg.DirectModelPreset{{ID: "r1", Label: "R1", Model: "deepseek-r1", RuntimeKind: "official"}},
	}
	validTopic := topicRow{ID: "t-1", WorkspaceID: "ws-1", Visibility: "public", Version: 3}
	validIn := UpdateInput{DirectModel: &DirectModelInput{PresetID: "r1"}}

	cases := []struct {
		name         string
		in           UpdateInput
		loadTopic    func() (topicRow, error)
		checkVisible func(topicRow) error
		checkManage  func(topicRow) (bool, error)
		wantErr      v1.ErrorCode
		wantPrepares int
	}{
		{
			name:         "topic not found does not prepare official runtime",
			in:           validIn,
			loadTopic:    func() (topicRow, error) { return topicRow{}, v1.NewAPIError(v1.ErrNotFound, nil) },
			checkVisible: func(topicRow) error { return nil },
			checkManage:  func(topicRow) (bool, error) { return true, nil },
			wantErr:      v1.ErrNotFound,
			wantPrepares: 0,
		},
		{
			name:         "invisible private topic does not prepare official runtime",
			in:           validIn,
			loadTopic:    func() (topicRow, error) { return validTopic, nil },
			checkVisible: func(topicRow) error { return v1.NewAPIError(v1.ErrNotFound, nil) },
			checkManage:  func(topicRow) (bool, error) { return true, nil },
			wantErr:      v1.ErrNotFound,
			wantPrepares: 0,
		},
		{
			name:         "non-participant without manage access does not prepare official runtime",
			in:           validIn,
			loadTopic:    func() (topicRow, error) { return validTopic, nil },
			checkVisible: func(topicRow) error { return nil },
			checkManage:  func(topicRow) (bool, error) { return false, nil },
			wantErr:      v1.ErrForbidden,
			wantPrepares: 0,
		},
		{
			name: "stale If-Match version does not prepare official runtime",
			in: func() UpdateInput {
				stale := 2
				return UpdateInput{IfMatch: &stale, DirectModel: &DirectModelInput{PresetID: "r1"}}
			}(),
			loadTopic:    func() (topicRow, error) { return validTopic, nil },
			checkVisible: func(topicRow) error { return nil },
			checkManage:  func(topicRow) (bool, error) { return true, nil },
			wantErr:      v1.ErrPrecondition,
			wantPrepares: 0,
		},
		{
			name: "work group conflict does not prepare official runtime",
			in:   validIn,
			loadTopic: func() (topicRow, error) {
				row := validTopic
				row.GroupID = "g-1"
				return row, nil
			},
			checkVisible: func(topicRow) error { return nil },
			checkManage:  func(topicRow) (bool, error) { return true, nil },
			wantErr:      v1.ErrInvalidArgument,
			wantPrepares: 0,
		},
		{
			name:         "authorized update prepares official runtime once",
			in:           validIn,
			loadTopic:    func() (topicRow, error) { return validTopic, nil },
			checkVisible: func(topicRow) error { return nil },
			checkManage:  func(topicRow) (bool, error) { return true, nil },
			wantPrepares: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &spyDirectModelManager{}
			svc := &Service{
				directModelCatalog: spyDirectModelCatalog{cfg: cfg},
				directModels:       mgr,
			}
			_, err := svc.prepareDirectModelUpdateWith(
				context.Background(), "ws-1", tc.in,
				tc.loadTopic,
				tc.checkVisible,
				tc.checkManage,
				func(item topicRow, loaded modelcfg.DirectModelConfig) (modelcfg.ResolvedDirectModel, error) {
					return modelcfg.ResolveDirectModel(loaded, *tc.in.DirectModel)
				},
			)
			if tc.wantErr != "" {
				var apiErr v1.APIError
				if !errors.As(err, &apiErr) || apiErr.Code != tc.wantErr {
					t.Fatalf("err = %v, want %s", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if mgr.prepareCalls != tc.wantPrepares {
				t.Fatalf("PrepareDirectModel calls = %d, want %d", mgr.prepareCalls, tc.wantPrepares)
			}
		})
	}
}
