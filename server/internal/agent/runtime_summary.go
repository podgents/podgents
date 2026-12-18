package agent

import (
	"context"
	"time"

	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/modelcfg"
)

// machineOnlineState derives the runtime-facing state of a machine from its last heartbeat.
func machineOnlineState(lastSeen *time.Time, now time.Time, offlineAfter time.Duration) string {
	if lastSeen == nil {
		return "unknown"
	}
	if now.Sub(*lastSeen) > offlineAfter {
		return "offline"
	}
	return "online"
}

// modelServiceView reads the workspace model endpoint, degrading unreadable configs to unconfigured.
func (s *Service) modelServiceView(ctx context.Context, workspaceID string) modelcfg.View {
	if s.models == nil {
		return modelcfg.View{Models: []modelcfg.Model{}}
	}
	view, err := s.models.Get(ctx, workspaceID)
	if err != nil {
		return modelcfg.View{Models: []modelcfg.Model{}}
	}
	return view
}

// officialRuntimeSummary describes the platform host plus the workspace model endpoint.
func officialRuntimeSummary(machineID, cfgModel string, machines map[string]machineRef, service modelcfg.View) (*RuntimeSummary, *ModelServiceSummary) {
	summary := runtimeSummary(machineID, "pi", machines)
	model, blockers := modelServiceSummary(service, cfgModel)
	summary.Blockers = append(summary.Blockers, blockers...)
	if summary.MachineState != "online" && summary.MachineState != "missing" {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "runtime_kind", Reason: "official_runtime_offline", Detail: "官方运行时未在线",
		})
	}
	return summary, model
}

// localRuntimeSummary describes the desktop machine owned by the agent's creator.
func localRuntimeSummary(machineID string, found bool, cfgModel string, machines map[string]machineRef, service modelcfg.View) (*RuntimeSummary, *ModelServiceSummary) {
	model, modelBlockers := modelServiceSummary(service, cfgModel)
	if !found {
		blockers := make([]RuntimeBlocker, 0, 1+len(modelBlockers))
		blockers = append(blockers, RuntimeBlocker{
			Field: "runtime_kind", Reason: "local_runtime_unavailable",
			Detail: "本机还没有启用本地运行时",
		})
		blockers = append(blockers, modelBlockers...)
		return &RuntimeSummary{
			MachineState: "missing",
			Capabilities: []machine.Capability{},
			Blockers:     blockers,
		}, model
	}
	entry := machines[machineID]
	summary := toolRuntimeSummary(entry, "pi", bundledRuntimeTools(entry))
	if summary.MachineState == "online" {
		summary.Blockers = append(summary.Blockers, modelBlockers...)
		return summary, model
	}
	blockers := make([]RuntimeBlocker, 0, 1+len(modelBlockers))
	blockers = append(blockers, RuntimeBlocker{
		Field: "runtime_kind", Reason: "local_runtime_offline", Detail: "本机未在线",
	})
	summary.Blockers = append(blockers, modelBlockers...)
	return summary, model
}

// resolveLocalMachine resolves an explicitly bound desktop machine or the owner's active desktop machine.
func resolveLocalMachine(machines map[string]machineRef, userID, machineID string) (string, bool) {
	return resolveLocalMachineWithIndex(machines, nil, userID, machineID)
}

func resolveLocalMachineWithIndex(machines map[string]machineRef, ownerIndex map[string]string, userID, machineID string) (string, bool) {
	if machineID != "" {
		ref, ok := machines[machineID]
		if !ok || ref.OwnerID != userID || ref.State == "revoked" {
			return "", false
		}
		return machineID, true
	}
	if ownerIndex != nil {
		id, ok := ownerIndex[userID]
		return id, ok
	}
	return localMachineOf(machines, userID)
}

// localMachineOf picks the owner's active desktop machine, preferring online devices then smallest ID.
func localMachineOf(machines map[string]machineRef, userID string) (string, bool) {
	var bestID string
	bestOnline := false
	found := false
	for id, ref := range machines {
		if ref.OwnerID != userID || ref.State == "revoked" {
			continue
		}
		online := ref.State == "online"
		if !found || (online && !bestOnline) || (online == bestOnline && id < bestID) {
			bestID = id
			bestOnline = online
			found = true
		}
	}
	return bestID, found
}

// localMachinesByOwner precomputes each owner's preferred non-revoked desktop machine in a single pass.
func localMachinesByOwner(machines map[string]machineRef) map[string]string {
	best := make(map[string]string)
	bestOnline := make(map[string]bool)
	for id, ref := range machines {
		if ref.OwnerID == "" || ref.State == "revoked" {
			continue
		}
		online := ref.State == "online"
		prevID, ok := best[ref.OwnerID]
		prevOnline := bestOnline[ref.OwnerID]
		if !ok || (online && !prevOnline) || (online == prevOnline && id < prevID) {
			best[ref.OwnerID] = id
			bestOnline[ref.OwnerID] = online
		}
	}
	return best
}

func modelServiceSummary(service modelcfg.View, cfgModel string) (*ModelServiceSummary, []RuntimeBlocker) {
	model := &ModelServiceSummary{
		Configured:   service.APIKeyConfigured && len(service.Models) > 0,
		API:          service.API,
		Models:       len(service.Models),
		DefaultModel: service.DefaultModel,
	}
	var blockers []RuntimeBlocker
	if !model.Configured {
		blockers = append(blockers, RuntimeBlocker{
			Field: "model", Reason: "model_service_unconfigured", Detail: "工作空间还没有配置模型服务",
		})
	}
	if cfgModel != "" {
		if _, ok := findModel(service.Models, cfgModel); !ok {
			blockers = append(blockers, RuntimeBlocker{
				Field: "model", Reason: "model_unavailable", Detail: "所选模型不在工作空间模型服务中",
			})
		}
	}
	return model, blockers
}

func runtimeSummary(machineID, toolName string, machines map[string]machineRef) *RuntimeSummary {
	entry, ok := machines[machineID]
	if !ok {
		return &RuntimeSummary{
			MachineState: "missing",
			Capabilities: []machine.Capability{},
			Blockers: []RuntimeBlocker{{
				Field: "machine_id", Reason: "machine_not_registered", Detail: "机器已不在本空间登记",
			}},
		}
	}
	return toolRuntimeSummary(entry, toolName, entry.Tools)
}

// bundledRuntimeTools lists the tools shipped for local runtimes, falling back to legacy machine tools.
func bundledRuntimeTools(entry machineRef) []machine.Tool {
	if len(entry.BundledTools) == 0 {
		return entry.Tools
	}
	return entry.BundledTools
}

func toolRuntimeSummary(entry machineRef, toolName string, tools []machine.Tool) *RuntimeSummary {
	summary := &RuntimeSummary{
		MachineState: entry.State,
		Capabilities: []machine.Capability{},
		Blockers:     []RuntimeBlocker{},
	}
	if entry.State == "revoked" {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "machine_id", Reason: "machine_revoked", Detail: "机器已解绑，需重新接入后才能执行",
		})
	}
	for _, tool := range tools {
		if tool.Tool == toolName {
			copyTool := tool
			summary.Tool = &copyTool
			if len(tool.Capabilities) > 0 {
				summary.Capabilities = make([]machine.Capability, len(tool.Capabilities))
				copy(summary.Capabilities, tool.Capabilities)
			}
			if !tool.Installed {
				summary.Blockers = append(summary.Blockers, RuntimeBlocker{
					Field: "tool", Reason: "tool_not_installed",
					Detail: firstNonEmpty(tool.Reason, "机器未检测到该工具"),
				})
			} else if tool.VersionSupported != nil && !*tool.VersionSupported {
				summary.Blockers = append(summary.Blockers, RuntimeBlocker{
					Field: "tool", Reason: "tool_version_unsupported",
					Detail: firstNonEmpty(tool.Reason, "工具版本低于支持下限"),
				})
			}
			break
		}
	}
	if summary.Tool == nil {
		summary.Blockers = append(summary.Blockers, RuntimeBlocker{
			Field: "tool", Reason: "tool_not_installed", Detail: "机器未上报该工具的核验结果",
		})
	}
	return summary
}
