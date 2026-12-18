package infra

import (
	"fmt"
	"sort"
	"strconv"
)

func summarizeDeployment(obj map[string]any) map[string]any {
	return map[string]any{
		"name":               nestedString(obj, "metadata", "name"),
		"namespace":          nestedString(obj, "metadata", "namespace"),
		"desired_replicas":   int64From(nestedValue(obj, "spec", "replicas"), 1),
		"ready_replicas":     int64From(nestedValue(obj, "status", "readyReplicas"), 0),
		"updated_replicas":   int64From(nestedValue(obj, "status", "updatedReplicas"), 0),
		"available_replicas": int64From(nestedValue(obj, "status", "availableReplicas"), 0),
		"strategy":           defaultString(nestedString(obj, "spec", "strategy", "type"), "RollingUpdate"),
		"images":             containerImagesFromTemplate(obj),
		"created_at":         nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeStatefulSet(obj map[string]any) map[string]any {
	return map[string]any{
		"name":             nestedString(obj, "metadata", "name"),
		"namespace":        nestedString(obj, "metadata", "namespace"),
		"desired_replicas": int64From(nestedValue(obj, "spec", "replicas"), 1),
		"ready_replicas":   int64From(nestedValue(obj, "status", "readyReplicas"), 0),
		"current_replicas": int64From(nestedValue(obj, "status", "currentReplicas"), 0),
		"service_name":     nestedString(obj, "spec", "serviceName"),
		"images":           containerImagesFromTemplate(obj),
		"created_at":       nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeDaemonSet(obj map[string]any) map[string]any {
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"namespace":  nestedString(obj, "metadata", "namespace"),
		"desired":    int64From(nestedValue(obj, "status", "desiredNumberScheduled"), 0),
		"current":    int64From(nestedValue(obj, "status", "currentNumberScheduled"), 0),
		"ready":      int64From(nestedValue(obj, "status", "numberReady"), 0),
		"available":  int64From(nestedValue(obj, "status", "numberAvailable"), 0),
		"images":     containerImagesFromTemplate(obj),
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeJob(obj map[string]any) map[string]any {
	active := int64From(nestedValue(obj, "status", "active"), 0)
	succeeded := int64From(nestedValue(obj, "status", "succeeded"), 0)
	failed := int64From(nestedValue(obj, "status", "failed"), 0)
	completions := int64From(nestedValue(obj, "spec", "completions"), 1)
	status := "Running"
	if succeeded >= completions && completions > 0 {
		status = "Complete"
	} else if failed > 0 && active == 0 {
		status = "Failed"
	}
	return map[string]any{
		"name":        nestedString(obj, "metadata", "name"),
		"namespace":   nestedString(obj, "metadata", "namespace"),
		"status":      status,
		"completions": completions,
		"succeeded":   succeeded,
		"active":      active,
		"failed":      failed,
		"started_at":  nestedString(obj, "status", "startTime"),
		"finished_at": nestedString(obj, "status", "completionTime"),
		"created_at":  nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeCronJob(obj map[string]any) map[string]any {
	suspend, _ := nestedValue(obj, "spec", "suspend").(bool)
	active := len(sliceFrom(nestedValue(obj, "status", "active")))
	return map[string]any{
		"name":               nestedString(obj, "metadata", "name"),
		"namespace":          nestedString(obj, "metadata", "namespace"),
		"schedule":           nestedString(obj, "spec", "schedule"),
		"suspend":            suspend,
		"active":             active,
		"last_schedule_time": nestedString(obj, "status", "lastScheduleTime"),
		"created_at":         nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeService(obj map[string]any) map[string]any {
	ports := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "ports")) {
		p, _ := raw.(map[string]any)
		port := int64From(p["port"], 0)
		proto := defaultString(stringFrom(p["protocol"]), "TCP")
		nodePort := int64From(p["nodePort"], 0)
		target := stringFrom(p["targetPort"])
		if target == "" {
			if n := int64From(p["targetPort"], 0); n > 0 {
				target = strconv.FormatInt(n, 10)
			}
		}
		if nodePort > 0 {
			ports = append(ports, fmt.Sprintf("%d:%d/%s", port, nodePort, proto))
		} else if target != "" && target != strconv.FormatInt(port, 10) {
			ports = append(ports, fmt.Sprintf("%d→%s/%s", port, target, proto))
		} else {
			ports = append(ports, fmt.Sprintf("%d/%s", port, proto))
		}
	}
	externalIPs := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "loadBalancer", "ingress")) {
		ing, _ := raw.(map[string]any)
		if ip := stringFrom(ing["ip"]); ip != "" {
			externalIPs = append(externalIPs, ip)
		} else if host := stringFrom(ing["hostname"]); host != "" {
			externalIPs = append(externalIPs, host)
		}
	}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "externalIPs")) {
		if ip := stringFrom(raw); ip != "" {
			externalIPs = append(externalIPs, ip)
		}
	}
	return map[string]any{
		"name":         nestedString(obj, "metadata", "name"),
		"namespace":    nestedString(obj, "metadata", "namespace"),
		"type":         defaultString(nestedString(obj, "spec", "type"), "ClusterIP"),
		"cluster_ip":   nestedString(obj, "spec", "clusterIP"),
		"external_ips": externalIPs,
		"ports":        ports,
		"selector":     stringMapFrom(nestedValue(obj, "spec", "selector")),
		"created_at":   nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeIngress(obj map[string]any) map[string]any {
	hosts := []string{}
	backends := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "rules")) {
		rule, _ := raw.(map[string]any)
		host := stringFrom(rule["host"])
		if host != "" {
			hosts = appendUnique(hosts, host)
		}
		for _, rawPath := range sliceFrom(nestedValue(rule, "http", "paths")) {
			p, _ := rawPath.(map[string]any)
			path := defaultString(stringFrom(p["path"]), "/")
			svc := nestedString(p, "backend", "service", "name")
			portNum := int64From(nestedValue(p, "backend", "service", "port", "number"), 0)
			portName := nestedString(p, "backend", "service", "port", "name")
			portStr := portName
			if portNum > 0 {
				portStr = strconv.FormatInt(portNum, 10)
			}
			if svc != "" {
				backends = append(backends, fmt.Sprintf("%s%s → %s:%s", host, path, svc, portStr))
			}
		}
	}
	addresses := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "status", "loadBalancer", "ingress")) {
		ing, _ := raw.(map[string]any)
		if ip := stringFrom(ing["ip"]); ip != "" {
			addresses = append(addresses, ip)
		} else if host := stringFrom(ing["hostname"]); host != "" {
			addresses = append(addresses, host)
		}
	}
	tlsEnabled := len(sliceFrom(nestedValue(obj, "spec", "tls"))) > 0
	return map[string]any{
		"name":          nestedString(obj, "metadata", "name"),
		"namespace":     nestedString(obj, "metadata", "namespace"),
		"ingress_class": nestedString(obj, "spec", "ingressClassName"),
		"hosts":         hosts,
		"backends":      backends,
		"addresses":     addresses,
		"tls":           tlsEnabled,
		"created_at":    nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeConfigMap(obj map[string]any) map[string]any {
	keys := []string{}
	if data, ok := obj["data"].(map[string]any); ok {
		for k := range data {
			keys = append(keys, k)
		}
	}
	if binaryData, ok := obj["binaryData"].(map[string]any); ok {
		for k := range binaryData {
			keys = appendUnique(keys, k)
		}
	}
	sort.Strings(keys)
	return map[string]any{
		"name":       nestedString(obj, "metadata", "name"),
		"namespace":  nestedString(obj, "metadata", "namespace"),
		"key_count":  len(keys),
		"keys":       keys,
		"created_at": nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizeSecret(obj map[string]any) map[string]any {
	keys := []string{}
	if data, ok := obj["data"].(map[string]any); ok {
		for k := range data {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return map[string]any{
		"name":        nestedString(obj, "metadata", "name"),
		"namespace":   nestedString(obj, "metadata", "namespace"),
		"secret_type": defaultString(stringFrom(obj["type"]), "Opaque"),
		"key_count":   len(keys),
		"keys":        keys,
		"created_at":  nestedString(obj, "metadata", "creationTimestamp"),
	}
}

func summarizePVC(obj map[string]any) map[string]any {
	accessModes := []string{}
	for _, raw := range sliceFrom(nestedValue(obj, "spec", "accessModes")) {
		if m := stringFrom(raw); m != "" {
			accessModes = append(accessModes, m)
		}
	}
	capacity := nestedString(obj, "status", "capacity", "storage")
	if capacity == "" {
		capacity = nestedString(obj, "spec", "resources", "requests", "storage")
	}
	return map[string]any{
		"name":          nestedString(obj, "metadata", "name"),
		"namespace":     nestedString(obj, "metadata", "namespace"),
		"status":        defaultString(nestedString(obj, "status", "phase"), "Pending"),
		"capacity":      capacity,
		"access_modes":  accessModes,
		"storage_class": nestedString(obj, "spec", "storageClassName"),
		"volume_name":   nestedString(obj, "spec", "volumeName"),
		"created_at":    nestedString(obj, "metadata", "creationTimestamp"),
	}
}
