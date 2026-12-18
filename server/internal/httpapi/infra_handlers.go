package httpapi

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/infra"
)

func (s *Server) infraReady(w http.ResponseWriter, r *http.Request) bool {
	return s.ready(w, r, s.Infra != nil)
}

func (s *Server) handleInfraSupportMatrix(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead); !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, s.Infra.SupportMatrix())
}

// --- Clusters ---

func (s *Server) handleListClusters(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListClusters(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetCluster(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	cluster, err := s.Infra.GetCluster(r.Context(), wsID, pathParam(r, "cluster_id"))
	s.respondOK(w, r, cluster, err)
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

func (s *Server) handleCreateCluster(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	body, ok := decodeJSON[clusterCreateRequest](s, w, r)
	if !ok {
		return
	}
	principal, _ := principalFrom(r.Context())
	wsID := pathParam(r, "workspace_id")
	switch body.Source {
	case "adopted", "":
		if err := s.authorize(r, v1.PermClusterAdopt, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		result, err := s.Infra.AdoptCluster(r.Context(), wsID, principal.UserID, infra.AdoptInput{
			Name: body.Name, APIServer: body.APIServer, CACertPEM: body.CACertPEM,
			Credential: body.Credential, IngressClass: body.IngressClass,
		}, requestMeta(r))
		s.respondCreated(w, r, result, err)
	case "created":
		if err := s.authorize(r, v1.PermClusterCreate, ""); err != nil {
			s.failErr(w, r, err)
			return
		}
		cluster, operation, err := s.Infra.CreateCluster(r.Context(), wsID, principal.UserID, infra.CreateClusterInput{
			Name: body.Name, PrecheckID: body.PrecheckID, APIServer: body.APIServer,
		}, requestMeta(r))
		s.respondCreated(w, r, map[string]any{"cluster": cluster, "operation": operation}, err)
	default:
		s.failErr(w, r, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "source", "reason": "must_be_adopted_or_created",
		}))
	}
}

func (s *Server) handlePrecheckCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermClusterCreate)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.PrecheckInput](s, w, r)
	if !ok {
		return
	}
	result, err := s.Infra.PrecheckClusterCreation(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, result, err)
}

func (s *Server) handleReconnectCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermClusterAdopt)
	if !ok {
		return
	}
	cluster, err := s.Infra.ReconnectCluster(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, cluster, err)
}

func (s *Server) handleReconcileCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermClusterCreate)
	if !ok {
		return
	}
	operation, err := s.Infra.ReconcileCluster(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	s.respondAccepted(w, r, operation, err)
}

type clusterCredentialRequest struct {
	Credential string `json:"credential"`
	CACertPEM  string `json:"ca_cert_pem"`
}

func (s *Server) handleRotateClusterCredential(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	wsID, clusterID := pathParam(r, "workspace_id"), pathParam(r, "cluster_id")
	if err := s.authorize(r, v1.PermClusterAdopt, ""); err != nil {
		cluster, getErr := s.Infra.GetCluster(r.Context(), wsID, clusterID)
		if getErr != nil || cluster.Origin != "created" || s.authorize(r, v1.PermClusterCreate, "") != nil {
			s.failErr(w, r, err)
			return
		}
	}
	body, ok := decodeJSON[clusterCredentialRequest](s, w, r)
	if !ok {
		return
	}
	principal, _ := principalFrom(r.Context())
	cluster, err := s.Infra.RotateClusterCredential(r.Context(), wsID, clusterID, principal.UserID,
		infra.RotateCredentialInput{Credential: body.Credential, CACertPEM: body.CACertPEM}, requestMeta(r))
	s.respondOK(w, r, cluster, err)
}

func (s *Server) handleDetachCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermClusterDetach)
	if !ok {
		return
	}
	cluster, operation, err := s.Infra.DetachCluster(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, map[string]any{"cluster": cluster, "operation": operation}, err)
}

func (s *Server) handleDestroyCluster(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermClusterDestroy)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.DestroyInput](s, w, r)
	if !ok {
		return
	}
	cluster, operation, err := s.Infra.DestroyCluster(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, map[string]any{"cluster": cluster, "operation": operation}, err)
}

// --- Nodes ---

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListNodes(r.Context(), wsID, pathParam(r, "cluster_id"))
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleJoinNode(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.NodeJoinInput](s, w, r)
	if !ok {
		return
	}
	node, operation, err := s.Infra.JoinNode(r.Context(), wsID, pathParam(r, "cluster_id"), principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, map[string]any{"node": node, "operation": operation}, err)
}

func (s *Server) handleDrainNode(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.NodeDrainInput](s, w, r)
	if !ok {
		return
	}
	operation, err := s.Infra.DrainNode(r.Context(), wsID, pathParam(r, "cluster_id"), pathParam(r, "node_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, operation, err)
}

func (s *Server) handleRemoveNode(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermNodeManage)
	if !ok {
		return
	}
	result, err := s.Infra.RemoveNode(r.Context(), wsID, pathParam(r, "cluster_id"), pathParam(r, "node_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, result, err)
}

// --- Operations & Daemon Step Protocol ---

func (s *Server) handleListOperations(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	clusterID := strings.TrimSpace(r.URL.Query().Get("cluster_id"))
	if clusterID != "" {
		if _, err := uuid.Parse(clusterID); err != nil {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "cluster_id", "reason": "invalid"})
			return
		}
	}
	items, ok := pageCapped(s, w, r, func(fetch int) ([]infra.Operation, error) {
		return s.Infra.ListOperations(r.Context(), wsID, clusterID, fetch)
	})
	if !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, items)
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	operation, err := s.Infra.GetOperation(r.Context(), wsID, pathParam(r, "operation_id"))
	s.respondOK(w, r, operation, err)
}

func (s *Server) handleRetryOperation(w http.ResponseWriter, r *http.Request) {
	s.handleOperationAction(w, r, true)
}

func (s *Server) handleCancelOperation(w http.ResponseWriter, r *http.Request) {
	s.handleOperationAction(w, r, false)
}

func (s *Server) handleOperationAction(w http.ResponseWriter, r *http.Request, retry bool) {
	if !s.infraReady(w, r) {
		return
	}
	wsID := pathParam(r, "workspace_id")
	operation, err := s.Infra.GetOperation(r.Context(), wsID, pathParam(r, "operation_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	if err := s.authorize(r, permissionForOperation(operation.Kind), ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	var updated infra.Operation
	if retry {
		updated, err = s.Infra.RetryOperation(r.Context(), wsID, operation.ID, principal.UserID, requestMeta(r))
	} else {
		updated, err = s.Infra.CancelOperation(r.Context(), wsID, operation.ID, principal.UserID, requestMeta(r))
	}
	s.respondOK(w, r, updated, err)
}

func (s *Server) handleClaimInfraStep(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	step, err := s.Infra.ClaimStep(r.Context(), cred.WorkspaceID, cred.MachineID)
	s.respondOK(w, r, map[string]any{"step": step}, err)
}

func (s *Server) handleInfraStepProgress(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.StepProgress](s, w, r)
	if !ok {
		return
	}
	err := s.Infra.ReportStepProgress(r.Context(), cred.WorkspaceID, cred.MachineID, pathParam(r, "step_id"), body)
	s.respondNoContent(w, r, err)
}

func (s *Server) handleInfraStepResult(w http.ResponseWriter, r *http.Request) {
	if !s.infraReady(w, r) {
		return
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.StepResult](s, w, r)
	if !ok {
		return
	}
	operation, err := s.Infra.ReportStepResult(r.Context(), cred.WorkspaceID, cred.MachineID, pathParam(r, "step_id"), body)
	s.respondOK(w, r, operation, err)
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

// machineCredential authenticates a daemon with a machine credential; user sessions are rejected.
func (s *Server) machineCredential(w http.ResponseWriter, r *http.Request) (machineCredential, bool) {
	if !s.ready(w, r, s.Machines != nil) {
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
