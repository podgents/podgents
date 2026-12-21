package httpapi

import (
	"net/http"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/skill"
)

// handleListSkills returns the workspace skill catalog.
func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Skills != nil, "")
	if !ok {
		return
	}
	items, err := s.Skills.List(r.Context(), wsID)
	respondPaged(s, w, r, items, err)
}

// handleGetSkill returns a single skill with its current version content.
func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Skills != nil, "")
	if !ok {
		return
	}
	item, err := s.Skills.Get(r.Context(), wsID, pathParam(r, "skill_id"))
	s.respondOK(w, r, item, err)
}

// handleCreateSkill creates a skill in the workspace catalog.
func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[skill.Write](s, w, r)
	if !ok {
		return
	}
	item, err := s.Skills.Create(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	s.respondCreated(w, r, item, err)
}

// handleUpdateSkill saves a skill as a new version while keeping bound versions intact.
func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[skill.Update](s, w, r)
	if !ok {
		return
	}
	item, err := s.Skills.Update(r.Context(), wsID, principal.UserID, pathParam(r, "skill_id"), body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleDeleteSkill soft-deletes a skill from the catalog.
func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	s.respondNoContent(w, r, s.Skills.Delete(r.Context(), wsID, principal.UserID, pathParam(r, "skill_id"), ifMatch, requestMeta(r)))
}

// handleImportSkill imports skills from a repository or machine runtime into the workspace catalog.
func (s *Server) handleImportSkill(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	body, ok := decodeJSON[skill.ImportRequest](s, w, r)
	if !ok {
		return
	}
	if body.Source == skill.SourceRuntime && len(body.Paths) > 0 {
		batch, err := s.Skills.ImportMany(r.Context(), wsID, principal.UserID, body.MachineID, body, body.Paths, requestMeta(r))
		s.respondOK(w, r, batch, err)
		return
	}
	result, err := s.Skills.Import(r.Context(), wsID, principal.UserID, body, requestMeta(r))
	if err != nil {
		s.failErr(w, r, err)
		return
	}
	status := http.StatusCreated
	if result.Status != skill.ImportCreated {
		status = http.StatusOK
	}
	s.respondJSON(w, r, status, result)
}

// handleCheckSkillUpdates checks all source-backed skills in the workspace for upstream updates.
func (s *Server) handleCheckSkillUpdates(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	items, err := s.Skills.CheckAllUpdates(r.Context(), wsID)
	s.respondOK(w, r, items, err)
}

// handleCheckSkillUpdate checks one skill against its upstream source for updates.
func (s *Server) handleCheckSkillUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	item, err := s.Skills.CheckUpdate(r.Context(), wsID, pathParam(r, "skill_id"))
	s.respondOK(w, r, item, err)
}

// handleApplySkillUpdate pulls the latest upstream content for a skill and creates a new version when changed.
func (s *Server) handleApplySkillUpdate(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	item, err := s.Skills.ApplyUpdate(r.Context(), wsID, principal.UserID, pathParam(r, "skill_id"), ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleLinkSkillSource sets or clears the upstream source URL linked to a skill.
func (s *Server) handleLinkSkillSource(w http.ResponseWriter, r *http.Request) {
	wsID, principal, ok := s.guard(w, r, s.Skills != nil, v1.PermSkillManage)
	if !ok {
		return
	}
	ifMatch, ok := s.parseIfMatch(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[skill.LinkSourceInput](s, w, r)
	if !ok {
		return
	}
	item, err := s.Skills.LinkSource(r.Context(), wsID, principal.UserID, pathParam(r, "skill_id"), body, ifMatch, requestMeta(r))
	s.respondOK(w, r, item, err)
}

// handleListRuntimeMCPServers returns runtime MCP servers discovered on a machine.
func (s *Server) handleListRuntimeMCPServers(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Machines != nil, "")
	if !ok {
		return
	}
	items, err := s.Machines.RuntimeMCPServers(r.Context(), wsID, pathParam(r, "machine_id"))
	s.respondOK(w, r, items, err)
}

// handleListRuntimeSkills returns runtime skill metadata reported by a machine.
func (s *Server) handleListRuntimeSkills(w http.ResponseWriter, r *http.Request) {
	wsID, _, ok := s.guard(w, r, s.Machines != nil, "")
	if !ok {
		return
	}
	items, err := s.Machines.RuntimeSkills(r.Context(), wsID, pathParam(r, "machine_id"))
	s.respondOK(w, r, items, err)
}
