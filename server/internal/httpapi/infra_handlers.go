package httpapi

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/infra"
)

// infraReady returns unavailable when the service is not injected instead of empty data.
func (s *Server) infraReady(w http.ResponseWriter, r *http.Request) bool {
	if s.Infra == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return false
	}
	return true
}

func (s *Server) handleInfraSupportMatrix(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, s.Infra.SupportMatrix())
}

// --- Clusters ---

func (s *Server) handleListClusters(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListClusters(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	cluster, err := s.Infra.GetCluster(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "cluster_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, cluster)
}

type clusterCreateRequest struct {
	Source       string `json:"source"`
	Name         string `json:"name"`
	APIServer    string `json:"api_server"`
	CACertPEM    string `json:"ca_cert_pem"`
	Credential   string `json:"credential"`
	PrecheckID   string `json:"precheck_id"`
	IngressClass string `json:"ingress_class"`
}

// handleCreateCluster either adopts an existing cluster or creates one from a
// machine that passed precheck, depending on source.
func (s *Server) handleCreateCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	var body clusterCreateRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	workspaceID := pathParam(r, "workspace_id")
	switch body.Source {
	case "adopted", "":
		if err := s.authorize(r, v1.PermClusterAdopt, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		result, err := s.Infra.AdoptCluster(r.Context(), workspaceID, principal.UserID, infra.AdoptInput{
			Name: body.Name, APIServer: body.APIServer, CACertPEM: body.CACertPEM, Credential: body.Credential,
			IngressClass: body.IngressClass,
		}, requestMeta(r))
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusCreated, result)
	case "created":
		if err := s.authorize(r, v1.PermClusterCreate, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		cluster, operation, err := s.Infra.CreateCluster(r.Context(), workspaceID, principal.UserID, infra.CreateClusterInput{
			Name: body.Name, PrecheckID: body.PrecheckID, APIServer: body.APIServer,
		}, requestMeta(r))
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusCreated, map[string]any{"cluster": cluster, "operation": operation})
	default:
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "source", "reason": "must_be_adopted_or_created",
		}))
	}
}

func (s *Server) handlePrecheckCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermClusterCreate, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.PrecheckInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Infra.PrecheckClusterCreation(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, result)
}

func (s *Server) handleReconnectCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermClusterAdopt, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	cluster, err := s.Infra.ReconnectCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, cluster)
}

// handleReconcileCluster reapplies minimum control-plane privileges for
// platform-created clusters and verifies capabilities and nodes.
// It is available only for created clusters; adopted clusters keep user-managed identities.
func (s *Server) handleReconcileCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermClusterCreate, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	operation, err := s.Infra.ReconcileCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, operation)
}

type clusterCredentialRequest struct {
	Credential string `json:"credential"`
	// CACertPEM is an optional cluster CA certificate (PEM). It is updated only when
	// explicitly submitted, letting an authorized user supply new trust material after
	// a cluster reinstall; the platform never trusts new certificates automatically.
	CACertPEM string `json:"ca_cert_pem"`
}

func (s *Server) handleRotateClusterCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	clusterID := pathParam(r, "cluster_id")
	if err := s.authorize(r, v1.PermClusterAdopt, ""); err != nil {
		cluster, getErr := s.Infra.GetCluster(r.Context(), workspaceID, clusterID)
		if getErr != nil || cluster.Origin != "created" || s.authorize(r, v1.PermClusterCreate, "") != nil {
			s.failErr(w, r, err)
			return
		}
	}
	var body clusterCredentialRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	cluster, err := s.Infra.RotateClusterCredential(r.Context(), workspaceID,
		clusterID, principal.UserID,
		infra.RotateCredentialInput{Credential: body.Credential, CACertPEM: body.CACertPEM}, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, cluster)
}

func (s *Server) handleDetachCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermClusterDetach, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	cluster, operation, err := s.Infra.DetachCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"cluster": cluster, "operation": operation})
}

func (s *Server) handleDestroyCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermClusterDestroy, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.DestroyInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	cluster, operation, err := s.Infra.DestroyCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"cluster": cluster, "operation": operation})
}

// --- Nodes ---

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListNodes(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "cluster_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleJoinNode(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.NodeJoinInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	node, operation, err := s.Infra.JoinNode(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"node": node, "operation": operation})
}

func (s *Server) handleDrainNode(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.NodeDrainInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	operation, err := s.Infra.DrainNode(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), pathParam(r, "node_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, operation)
}

func (s *Server) handleRemoveNode(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermNodeManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	result, err := s.Infra.RemoveNode(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "cluster_id"), pathParam(r, "node_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, result)
}

// --- Operations ---

func (s *Server) handleListOperations(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	clusterID := strings.TrimSpace(r.URL.Query().Get("cluster_id"))
	if clusterID != "" {
		// Filter params are input validation too: an invalid UUID must not reach SQL casting and become a 500.
		if _, err := uuid.Parse(clusterID); err != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "cluster_id", "reason": "invalid"})
			return
		}
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]infra.Operation, error) {
		return s.Infra.ListOperations(r.Context(), pathParam(r, "workspace_id"), clusterID, fetch)
	})
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	operation, err := s.Infra.GetOperation(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "operation_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, operation)
}

func (s *Server) handleRetryOperation(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	operation, err := s.Infra.GetOperation(r.Context(), workspaceID, pathParam(r, "operation_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	point := permissionForOperation(operation.Kind)
	if err := s.authorize(r, point, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	updated, err := s.Infra.RetryOperation(r.Context(), workspaceID, operation.ID, principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCancelOperation(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	operation, err := s.Infra.GetOperation(r.Context(), workspaceID, pathParam(r, "operation_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	point := permissionForOperation(operation.Kind)
	if err := s.authorize(r, point, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	updated, err := s.Infra.CancelOperation(r.Context(), workspaceID, operation.ID, principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, updated)
}

func permissionForOperation(kind string) v1.PermissionPoint {
	switch kind {
	case "cluster.adopt":
		return v1.PermClusterAdopt
	case "cluster.precheck", "cluster.create", "cluster.reconcile":
		return v1.PermClusterCreate
	case "cluster.detach":
		return v1.PermClusterDetach
	case "cluster.destroy":
		return v1.PermClusterDestroy
	case "node.join", "node.drain", "node.remove":
		return v1.PermNodeManage
	case "ingress.apply":
		return v1.PermIngressManage
	default:
		return v1.PermClusterAdopt
	}
}

// --- Environments ---

func (s *Server) handleListEnvironments(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListEnvironments(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	environment, err := s.Infra.GetEnvironment(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, environment)
}

func (s *Server) handleCreateEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.EnvironmentInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	environment, err := s.Infra.CreateEnvironment(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, environment)
}

func (s *Server) handleUpdateEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.EnvironmentInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	environment, err := s.Infra.UpdateEnvironment(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, environment)
}

func (s *Server) handleDeleteEnvironment(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteEnvironment(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "environment_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddEnvironmentCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.EnvironmentClusterInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	environment, err := s.Infra.AddEnvironmentCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, environment)
}

func (s *Server) handleRemoveEnvironmentCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	environment, err := s.Infra.RemoveEnvironmentCluster(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "environment_id"), pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, environment)
}

func (s *Server) handleListScopes(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	environmentID := pathParam(r, "environment_id")
	rows, err := s.Infra.ListEnvironmentScopes(r.Context(), pathParam(r, "workspace_id"), environmentID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(rows))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, rows[start:end])
}

func (s *Server) handleListDeploymentTargets(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListDeploymentTargets(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetScope(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppRead, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	scope, err := s.Infra.GetScope(r.Context(), pathParam(r, "workspace_id"),
		appID, pathParam(r, "environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, scope)
}

func (s *Server) handleSaveScope(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermAppConfigSave, appID); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.ScopeInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	scope, err := s.Infra.SaveScope(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, scope)
}

func (s *Server) handleDeleteScope(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	appID := pathParam(r, "app_id")
	if err := s.authorize(r, v1.PermEnvManage, ""); err != nil {
		if s.authorize(r, v1.PermAppConfigSave, appID) != nil {
			s.failErr(w, r, err)
			return
		}
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteScope(r.Context(), pathParam(r, "workspace_id"), appID,
		pathParam(r, "environment_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// --- Ingresses and certificates ---

func (s *Server) handleListIngresses(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListIngresses(r.Context(), pathParam(r, "workspace_id"),
		r.URL.Query().Get("app_id"), r.URL.Query().Get("environment_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	route, err := s.Infra.GetIngress(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "ingress_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, route)
}

func (s *Server) handleCreateIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermIngressManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.IngressInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	route, err := s.Infra.CreateIngress(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, route)
}

func (s *Server) handleUpdateIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermIngressManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.IngressInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	route, err := s.Infra.UpdateIngress(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "ingress_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, route)
}

func (s *Server) handleDeleteIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermIngressManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteIngress(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "ingress_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleVerifyIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermIngressManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	route, err := s.Infra.VerifyIngress(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "ingress_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, route)
}

func (s *Server) handleApplyIngress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermIngressManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	route, operation, err := s.Infra.ApplyIngress(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "ingress_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, map[string]any{"ingress": route, "operation": operation})
}

func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListCertificates(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Infra.GetCertificate(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "certificate_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleImportCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.CertificateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.ImportCertificate(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListDNSProviders(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, infra.SupportedDNSProviders())
}

func (s *Server) handleListDNSCredentials(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Infra.ListDNSCredentials(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	start, end, ok := s.pageSlice(w, r, len(items))
	if !ok {
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items[start:end])
}

func (s *Server) handleGetDNSCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermInfraRead, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Infra.GetDNSCredential(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "credential_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCreateDNSCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.DNSCredentialInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.CreateDNSCredential(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateDNSCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.DNSCredentialUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.UpdateDNSCredential(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "credential_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteDNSCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteDNSCredential(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "credential_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIssueCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.CertificateIssueInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.IssueCertificate(r.Context(), pathParam(r, "workspace_id"),
		principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleUpdateCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body infra.CertificateUpdateInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.UpdateCertificate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "certificate_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleRenewCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.RenewCertificate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "certificate_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusAccepted, item)
}

func (s *Server) handleSyncCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Infra.SyncCertificate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "certificate_id"), principal.UserID, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteCertificate(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	if err := s.authorize(r, v1.PermCertManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Infra.DeleteCertificate(r.Context(), pathParam(r, "workspace_id"),
		pathParam(r, "certificate_id"), principal.UserID, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// --- Agent protocol (machine credentials) ---

func (s *Server) handleClaimInfraStep(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	step, err := s.Infra.ClaimStep(r.Context(), credential.WorkspaceID, credential.MachineID)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"step": step})
}

func (s *Server) handleInfraStepProgress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	var body infra.StepProgress
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.Infra.ReportStepProgress(r.Context(), credential.WorkspaceID, credential.MachineID,
		pathParam(r, "step_id"), body); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleInfraStepResult(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	var body infra.StepResult
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	operation, err := s.Infra.ReportStepResult(r.Context(), credential.WorkspaceID, credential.MachineID,
		pathParam(r, "step_id"), body)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, operation)
}

type ingressObservationRequest struct {
	IngressID    string `json:"ingress_id"`
	GatewayState string `json:"gateway_state"`
	Detail       string `json:"detail"`
}

func (s *Server) handleIngressObservation(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	credential, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	var body ingressObservationRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	route, err := s.Infra.ReportIngressObservation(r.Context(), credential.WorkspaceID, body.IngressID,
		infra.IngressObservationInput{GatewayState: body.GatewayState, Detail: body.Detail})
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, route)
}

// machineCredential authenticates an agent with a machine credential; a user session is not accepted.
func (s *Server) machineCredential(w http.ResponseWriter, r *http.Request) (machineCredential, bool) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return machineCredential{}, false
	}
	token, ok := auth.BearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.fail(w, r, codeUnauthorized, map[string]any{"reason": "machine_token_missing"})
		return machineCredential{}, false
	}
	credential, err := s.Machines.Authenticate(r.Context(), token)
	if err != nil {
		s.failErr(w, r, err)
		return machineCredential{}, false
	}
	return machineCredential{MachineID: credential.MachineID, WorkspaceID: credential.WorkspaceID}, true
}

type machineCredential struct {
	MachineID   string
	WorkspaceID string
}
