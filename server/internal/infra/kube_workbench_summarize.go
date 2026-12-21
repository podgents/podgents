package infra

import (
	"fmt"
	"sort"
)

type rawObjectList struct {
	Items []map[string]any `json:"items"`
}

func summarizeResource(kind string, obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	switch kind {
	case "namespaces":
		return summarizeNamespace(obj)
	case "nodes":
		return summarizeNode(obj, metrics)
	case "pods":
		return summarizePod(obj, metrics)
	case "deployments":
		return summarizeDeployment(obj)
	case "statefulsets":
		return summarizeStatefulSet(obj)
	case "daemonsets":
		return summarizeDaemonSet(obj)
	case "jobs":
		return summarizeJob(obj)
	case "cronjobs":
		return summarizeCronJob(obj)
	case "services":
		return summarizeService(obj)
	case "ingresses":
		return summarizeIngress(obj)
	case "configmaps":
		return summarizeConfigMap(obj)
	case "secrets":
		return summarizeSecret(obj)
	case "pvcs":
		return summarizePVC(obj)
	default:
		return map[string]any{
			"name":       nestedString(obj, "metadata", "name"),
			"namespace":  nestedString(obj, "metadata", "namespace"),
			"created_at": nestedString(obj, "metadata", "creationTimestamp"),
		}
	}
}

func summarizeNamespace(obj map[string]any) map[string]any {
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"status":     defaultString(nestedString(obj, "status", "phase"), "Active"),
		"labels":     stringMapFrom(nestedValue(obj, "metadata", "labels")),
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeNode(obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	name := nestedString(obj, "metadata", "name")
	labels := stringMapFrom(nestedValue(obj, "metadata", "labels"))
	role := "worker"
	if _, ok := labels["node-role.kubernetes.io/control-plane"]; ok {
		role = "control_plane"
	} else if _, ok := labels["node-role.kubernetes.io/master"]; ok {
		role = "control_plane"
	}
	ready := false
	conditions := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "conditions")) {
		cond, _ := raw.(map[string]any)
		condType := stringFrom(cond["type"])
		condStatus := stringFrom(cond["status"])
		if condType == "Ready" {
			ready = condStatus == "True"
		} else if condStatus == "True" {
			conditions = append(conditions, condType)
		}
	}
	internalIP := ""
	for _, raw := range sliceFrom(nestedValue(obj, "status", "addresses")) {
		addr, _ := raw.(map[string]any)
		if stringFrom(addr["type"]) == "InternalIP" {
			internalIP = stringFrom(addr["address"])
			break
		}
	}
	unschedulable, _ := nestedValue(obj, "spec", "unschedulable").(bool)
	taints := sliceFrom(nestedValue(obj, "spec", "taints"))
	capMap := stringMapFrom(nestedValue(obj, "status", "capacity"))
	allocMap := stringMapFrom(nestedValue(obj, "status", "allocatable"))
	item := map[string]any{
		"name":                       name,
		"role":                       role,
		"ready":                      ready,
		"schedulable":                !unschedulable,
		"internal_ip":                internalIP,
		"kubelet_version":            nestedString(obj, "status", "nodeInfo", "kubeletVersion"),
		"os_image":                   nestedString(obj, "status", "nodeInfo", "osImage"),
		"kernel_version":             nestedString(obj, "status", "nodeInfo", "kernelVersion"),
		"container_runtime":          nestedString(obj, "status", "nodeInfo", "containerRuntimeVersion"),
		"architecture":               nestedString(obj, "status", "nodeInfo", "architecture"),
		"capacity_cpu_millicores":    parseCPUQuantity(capMap["cpu"]),
		"capacity_memory_bytes":      parseMemory(capMap["memory"]),
		"capacity_pods":              int64FromString(capMap["pods"]),
		"allocatable_cpu_millicores": parseCPUQuantity(allocMap["cpu"]),
		"allocatable_memory_bytes":   parseMemory(allocMap["memory"]),
		"conditions":                 conditions,
		"taint_count":                len(taints),
		"labels":                     labels,
		"created_at":                 nestedString(obj, "metadata", "creationTimestamp"),
	}
	if m, ok := metrics[name]; ok {
		item["usage_cpu_millicores"] = m.CPUMillicores
		item["usage_memory_bytes"] = m.MemoryBytes
	}
	return item
}

func buildTopologyNode(obj map[string]any, podsByNode map[string][]KubeTopologyPod, metrics map[string]KubeResourceTotals) KubeTopologyNode {
	s := summarizeNode(obj, metrics)
	name := stringFrom(s["name"])
	pods := podsByNode[name]
	if pods == nil {
		pods = []KubeTopologyPod{}
	}
	sort.Slice(pods, func(i, j int) bool {
		if pods[i].Namespace != pods[j].Namespace {
			return pods[i].Namespace < pods[j].Namespace
		}
		return pods[i].Name < pods[j].Name
	})
	conds, _ := s["conditions"].([]string)
	topo := KubeTopologyNode{
		Name:              name,
		Role:              stringFrom(s["role"]),
		Ready:             boolFrom(s["ready"]),
		Schedulable:       boolFrom(s["schedulable"]),
		InternalIP:        stringFrom(s["internal_ip"]),
		KubeletVersion:    stringFrom(s["kubelet_version"]),
		OSImage:           stringFrom(s["os_image"]),
		ContainerRuntime:  stringFrom(s["container_runtime"]),
		CapacityCPU:       int64From(s["capacity_cpu_millicores"], 0),
		CapacityMemory:    int64From(s["capacity_memory_bytes"], 0),
		CapacityPods:      int64From(s["capacity_pods"], 0),
		AllocatableCPU:    int64From(s["allocatable_cpu_millicores"], 0),
		AllocatableMemory: int64From(s["allocatable_memory_bytes"], 0),
		PodCount:          len(pods),
		Pods:              pods,
		Conditions:        conds,
		TaintCount:        int(int64From(s["taint_count"], 0)),
		CreatedAt:         stringFrom(s["created_at"]),
	}
	if m, ok := metrics[name]; ok {
		cpu := m.CPUMillicores
		mem := m.MemoryBytes
		topo.UsageCPU = &cpu
		topo.UsageMemory = &mem
	}
	return topo
}

func summarizeContainerList(specList []any, statusByName map[string]map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(specList))
	for _, raw := range specList {
		c, _ := raw.(map[string]any)
		cname := stringFrom(c["name"])
		cs := statusByName[cname]
		state := "waiting"
		reason := ""
		if cs != nil {
			if nestedValue(cs, "state", "running") != nil {
				state = "running"
			} else if nestedValue(cs, "state", "terminated") != nil {
				state = "terminated"
				reason = nestedString(cs, "state", "terminated", "reason")
			} else {
				reason = nestedString(cs, "state", "waiting", "reason")
			}
		}
		out = append(out, map[string]any{
			"name":     cname,
			"image":    stringFrom(c["image"]),
			"ready":    boolFrom(cs["ready"]),
			"restarts": int(int64From(cs["restartCount"], 0)),
			"state":    state,
			"reason":   reason,
		})
	}
	return out
}

func summarizePod(obj map[string]any, metrics map[string]KubeResourceTotals) map[string]any {
	name := nestedString(obj, "metadata", "name")
	ns := nestedString(obj, "metadata", "namespace")
	phase := defaultString(nestedString(obj, "status", "phase"), "Unknown")
	deleting := nestedString(obj, "metadata", "deletionTimestamp") != ""
	ready := false
	for _, raw := range sliceFrom(nestedValue(obj, "status", "conditions")) {
		cond, _ := raw.(map[string]any)
		if stringFrom(cond["type"]) == "Ready" {
			ready = stringFrom(cond["status"]) == "True"
			break
		}
	}
	statuses := sliceFrom(nestedValue(obj, "status", "containerStatuses"))
	specContainers := sliceFrom(nestedValue(obj, "spec", "containers"))
	initStatuses := sliceFrom(nestedValue(obj, "status", "initContainerStatuses"))
	specInitContainers := sliceFrom(nestedValue(obj, "spec", "initContainers"))
	totalContainers := len(specContainers)
	readyContainers := 0
	restarts := 0
	waitingReason := ""
	initStatusByName := map[string]map[string]any{}
	completedInits := 0
	for _, raw := range initStatuses {
		cs, _ := raw.(map[string]any)
		cname := stringFrom(cs["name"])
		initStatusByName[cname] = cs
		restarts += int(int64From(cs["restartCount"], 0))
		terminated := nestedValue(cs, "state", "terminated")
		if terminated != nil && int64From(nestedValue(cs, "state", "terminated", "exitCode"), -1) == 0 {
			completedInits++
			continue
		}
		if waitingReason == "" {
			if reason := nestedString(cs, "state", "waiting", "reason"); reason != "" && reason != "PodInitializing" {
				waitingReason = "Init:" + reason
			} else if reason := nestedString(cs, "state", "terminated", "reason"); reason != "" {
				waitingReason = "Init:" + reason
			} else if nestedValue(cs, "state", "running") != nil {
				waitingReason = fmt.Sprintf("Init:%d/%d", completedInits, len(specInitContainers))
			}
		}
	}
	initContainers := summarizeContainerList(specInitContainers, initStatusByName)

	statusByName := map[string]map[string]any{}
	for _, raw := range statuses {
		cs, _ := raw.(map[string]any)
		cname := stringFrom(cs["name"])
		statusByName[cname] = cs
		if boolFrom(cs["ready"]) {
			readyContainers++
		}
		restarts += int(int64From(cs["restartCount"], 0))
		if waitingReason == "" {
			if reason := nestedString(cs, "state", "waiting", "reason"); reason != "" {
				waitingReason = reason
			} else if reason := nestedString(cs, "state", "terminated", "reason"); reason != "" && phase != "Succeeded" {
				waitingReason = reason
			}
		}
	}
	containers := summarizeContainerList(specContainers, statusByName)

	ownerKind := ""
	ownerName := ""
	if owners := sliceFrom(nestedValue(obj, "metadata", "ownerReferences")); len(owners) > 0 {
		if first, ok := owners[0].(map[string]any); ok {
			ownerKind = stringFrom(first["kind"])
			ownerName = stringFrom(first["name"])
		}
	}
	item := map[string]any{
		"name":             name,
		"namespace":        ns,
		"phase":            phase,
		"ready":            ready,
		"deleting":         deleting,
		"ready_containers": readyContainers,
		"total_containers": totalContainers,
		"restarts":         restarts,
		"waiting_reason":   waitingReason,
		"node":             nestedString(obj, "spec", "nodeName"),
		"pod_ip":           nestedString(obj, "status", "podIP"),
		"qos_class":        nestedString(obj, "status", "qosClass"),
		"owner_kind":       ownerKind,
		"owner_name":       ownerName,
		"containers":       containers,
		"init_containers":  initContainers,
		"created_at":       nestedString(obj, "metadata", "creationTimestamp"),
	}
	if metrics != nil {
		if m, ok := metrics[ns+"/"+name]; ok {
			item["cpu_millicores"] = m.CPUMillicores
			item["memory_bytes"] = m.MemoryBytes
		}
	}
	return item
}
