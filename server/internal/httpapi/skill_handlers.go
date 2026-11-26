package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/skill"
)

// handleListSkills returns the workspace skill catalog (readable by members, for selection and binding).
func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Skills.List(r.Context(), pathParam(r, "workspace_id"))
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

// handleGetSkill returns a single skill with its current version content.
func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	item, err := s.Skills.Get(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "skill_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleCreateSkill creates a skill; super admins and admins only (`workspace.skill.manage`).
func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body skill.Write
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Skills.Create(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusCreated, item)
}

// handleUpdateSkill saves a skill as a new version; bound agents keep the old version.
func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body skill.Update
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Skills.Update(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "skill_id"), body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleDeleteSkill soft-deletes a skill: it leaves the catalog, but bound versions still resolve.
func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	if err := s.Skills.Delete(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "skill_id"), ifMatch, requestMeta(r)); err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleImportSkill imports skills from a repository or machine runtime into the workspace skill catalog (`workspace.skill.manage`).
//
// Name conflicts follow `on_conflict` and fail by default; conflicts and skips are not errors,
// so they return 200 with a structured result. This lets the UI show "already exists" or
// "skipped" directly instead of making users guess whether the write succeeded.
func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	var body skill.ImportRequest
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	// Batch runtime skill import: several paths per request, bodies fetched from the machine in batches (not all at once).
	if body.Source == skill.SourceRuntime && len(body.Paths) > 0 {
		batch, err := s.Skills.ImportMany(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
			body.MachineID, body, body.Paths, requestMeta(r))
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		setCorrelationHeaders(w, r)
		writeJSON(w, http.StatusOK, batch)
		return
	}
	result, err := s.Skills.Import(r.Context(), pathParam(r, "workspace_id"), principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	status := http.StatusCreated
	if result.Status != skill.ImportCreated {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

// handleCheckSkillUpdates checks all source-backed skills in the workspace for upstream updates.
func (s *Server) handleCheckSkillUpdates(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	items, err := s.Skills.CheckAllUpdates(r.Context(), pathParam(r, "workspace_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleCheckSkillUpdate checks one skill against its upstream source for updates.
func (s *Server) handleCheckSkillUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	item, err := s.Skills.CheckUpdate(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "skill_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleApplySkillUpdate pulls the latest upstream content for a skill and creates a new version when changed.
func (s *Server) handleApplySkillUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Skills.ApplyUpdate(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "skill_id"), ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleLinkSkillSource sets or clears the upstream source URL linked to a skill.
func (s *Server) handleLinkSkillSource(w http.ResponseWriter, r *http.Request) {
	if s.Skills == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	if err := s.authorize(r, v1.PermSkillManage, ""); err != nil {
		s.failErr(w, r, err)
		return
	}
	ifMatch, err := ifMatchVersion(r)
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	var body skill.LinkSourceInput
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	principal, _ := principalFrom(r.Context())
	item, err := s.Skills.LinkSource(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		pathParam(r, "skill_id"), body, ifMatch, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, item)
}

// handleListRuntimeMCPServers returns runtime MCP servers discovered on a machine (readable by members, non-secret info only).
func (s *Server) handleListRuntimeMCPServers(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Machines.RuntimeMCPServers(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "machine_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}

// handleListRuntimeSkills returns runtime skill metadata reported by a machine (readable by members, used for import and agent toggles).
func (s *Server) handleListRuntimeSkills(w http.ResponseWriter, r *http.Request) {
	if s.Machines == nil {
		s.failErr(w, r, s.serviceUnavailable())
		return
	}
	items, err := s.Machines.RuntimeSkills(r.Context(), pathParam(r, "workspace_id"), pathParam(r, "machine_id"))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, items)
}
