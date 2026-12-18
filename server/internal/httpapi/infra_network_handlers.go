package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/infra"
)

// --- Ingresses ---

func (s *Server) handleListIngresses(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListIngresses(r.Context(), wsID, r.URL.Query().Get("app_id"), r.URL.Query().Get("environment_id"))
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetIngress(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	route, err := s.Infra.GetIngress(r.Context(), wsID, pathParam(r, "ingress_id"))
	s.respondOK(w, r, route, err)
}

func (s *Server) handleCreateIngress(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermIngressManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.IngressInput](s, w, r)
	if !ok {
		return
	}
	route, err := s.Infra.CreateIngress(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, route, err)
}

func (s *Server) handleUpdateIngress(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermIngressManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.IngressInput](s, w, r)
	if !ok {
		return
	}
	route, err := s.Infra.UpdateIngress(r.Context(), wsID, pathParam(r, "ingress_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, route, err)
}

func (s *Server) handleDeleteIngress(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermIngressManage)
	if !ok {
		return
	}
	err := s.Infra.DeleteIngress(r.Context(), wsID, pathParam(r, "ingress_id"), principal.UserID, requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleVerifyIngress(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermIngressManage)
	if !ok {
		return
	}
	route, err := s.Infra.VerifyIngress(r.Context(), wsID, pathParam(r, "ingress_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, route, err)
}

func (s *Server) handleApplyIngress(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermIngressManage)
	if !ok {
		return
	}
	route, operation, err := s.Infra.ApplyIngress(r.Context(), wsID, pathParam(r, "ingress_id"), principal.UserID, requestMeta(r))
	s.respondAccepted(w, r, map[string]any{"ingress": route, "operation": operation}, err)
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
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[ingressObservationRequest](s, w, r)
	if !ok {
		return
	}
	route, err := s.Infra.ReportIngressObservation(r.Context(), cred.WorkspaceID, body.IngressID,
		infra.IngressObservationInput{GatewayState: body.GatewayState, Detail: body.Detail})
	s.respondOK(w, r, route, err)
}

// --- DNS Providers, Credentials, and Certificates ---

func (s *Server) handleListDNSProviders(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead); !ok {
		return
	}
	s.respondJSON(w, r, http.StatusOK, infra.SupportedDNSProviders())
}

func (s *Server) handleListDNSCredentials(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListDNSCredentials(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetDNSCredential(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	item, err := s.Infra.GetDNSCredential(r.Context(), wsID, pathParam(r, "credential_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleCreateDNSCredential(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.DNSCredentialInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Infra.CreateDNSCredential(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleUpdateDNSCredential(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.DNSCredentialUpdateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Infra.UpdateDNSCredential(r.Context(), wsID, pathParam(r, "credential_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteDNSCredential(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	err := s.Infra.DeleteDNSCredential(r.Context(), wsID, pathParam(r, "credential_id"), principal.UserID, requestMeta(r))
	s.respondNoContent(w, r, err)
}

func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	items, err := s.Infra.ListCertificates(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

func (s *Server) handleGetCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Infra != nil, v1.PermInfraRead)
	if !ok {
		return
	}
	item, err := s.Infra.GetCertificate(r.Context(), wsID, pathParam(r, "certificate_id"))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleImportCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.CertificateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Infra.ImportCertificate(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

func (s *Server) handleIssueCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.CertificateIssueInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Infra.IssueCertificate(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondAccepted(w, r, item, err)
}

func (s *Server) handleUpdateCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[infra.CertificateUpdateInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Infra.UpdateCertificate(r.Context(), wsID, pathParam(r, "certificate_id"), principal.UserID, body, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleRenewCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	item, err := s.Infra.RenewCertificate(r.Context(), wsID, pathParam(r, "certificate_id"), principal.UserID, requestMeta(r))
	s.respondAccepted(w, r, item, err)
}

func (s *Server) handleSyncCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	item, err := s.Infra.SyncCertificate(r.Context(), wsID, pathParam(r, "certificate_id"), principal.UserID, requestMeta(r))
	s.respondOK(w, r, item, err)
}

func (s *Server) handleDeleteCertificate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Infra != nil, v1.PermCertManage)
	if !ok {
		return
	}
	err := s.Infra.DeleteCertificate(r.Context(), wsID, pathParam(r, "certificate_id"), principal.UserID, requestMeta(r))
	s.respondNoContent(w, r, err)
}
