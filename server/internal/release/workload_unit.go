package release

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
)

// workloadUnit represents one deployable Kubernetes workload (the primary app or a named component).
type workloadUnit struct {
	WorkspaceID          string
	AppID                string
	EnvironmentID        string
	ClusterID            string
	Namespace            string
	ReleaseID            string
	ConfigVersion        int
	ComponentName        string
	WorkloadName         string
	ServiceName          string
	HeadlessName         string
	SecretName           string
	PullSecretName       string
	RegistryConnectionID string
	WorkloadKind         string
	Image                string
	ServicePort          int
	Ports                []app.ServicePort
	Replicas             int
	Command              []string
	Args                 []string
	Resources            app.Resources
	HealthCheck          app.HealthCheck
	Env                  map[string]string
	ExtraEnv             map[string]string
	SecretKeys           []string
	Cluster              app.ClusterTopology
	Volumes              []app.VolumeClaim
}

func componentWorkloadName(appID, componentName string) string {
	base := namesForApp(appID).Deployment
	if componentName == "" {
		return base
	}
	return app.FitDNSLabel(base + "-" + componentName)
}

func componentSecretName(appID, componentName string) string {
	base := namesForApp(appID).Secret
	if componentName == "" {
		return base
	}
	return app.FitDNSLabel(base + "-" + componentName)
}

func pullSecretName(workloadName string) string {
	return app.FitDNSLabel(strings.Replace(workloadName, "podgents-app-", "podgents-pull-", 1))
}

func componentServiceName(baseServiceName, componentName string) string {
	return app.ComponentServiceName(baseServiceName, componentName)
}

func headlessServiceName(serviceName, workloadName string) string {
	return app.HeadlessServiceName(serviceName, workloadName)
}

func (w workloadTarget) units(linkEnv map[string]string) []workloadUnit {
	names := namesForApp(w.AppID)
	primaryKind := firstNonEmpty(w.Spec.WorkloadKind, app.WorkloadKindDeployment)
	primaryService := w.Spec.ServiceName

	componentEnv := map[string]string{}
	for k, v := range linkEnv {
		componentEnv[k] = v
	}
	if primaryService != "" {
		componentEnv["PODGENTS_PRIMARY_HOST"] = primaryService
		componentEnv["PODGENTS_PRIMARY_PORT"] = strconv.Itoa(w.Spec.ServicePort)
		componentEnv["PODGENTS_PRIMARY_URL"] = fmt.Sprintf("http://%s:%d", primaryService, w.Spec.ServicePort)
	}
	for _, comp := range w.Spec.Components {
		compSvc := firstNonEmpty(componentServiceName(primaryService, comp.Name), componentWorkloadName(w.AppID, comp.Name))
		prefix := "PODGENTS_COMPONENT_" + sanitizeEnvPrefix(comp.Name)
		componentEnv[prefix+"_HOST"] = compSvc
		componentEnv[prefix+"_PORT"] = strconv.Itoa(comp.ServicePort)
		componentEnv[prefix+"_URL"] = fmt.Sprintf("http://%s:%d", compSvc, comp.ServicePort)
	}

	units := make([]workloadUnit, 0, 1+len(w.Spec.Components))
	for _, comp := range w.Spec.Components {
		compWorkload := componentWorkloadName(w.AppID, comp.Name)
		compSvc := firstNonEmpty(componentServiceName(primaryService, comp.Name), compWorkload)
		compKind := firstNonEmpty(comp.WorkloadKind, app.WorkloadKindDeployment)
		img := comp.ImageRef
		regConnID := strings.TrimSpace(comp.RegistryConnectionID)
		if img == "" {
			img = w.Image
			if regConnID == "" {
				regConnID = strings.TrimSpace(w.Spec.RegistryConnectionID)
			}
		}
		compSecretKeys := make([]string, 0, len(comp.Secrets))
		for _, ref := range comp.Secrets {
			compSecretKeys = append(compSecretKeys, ref.Key)
		}
		sort.Strings(compSecretKeys)
		units = append(units, workloadUnit{
			WorkspaceID: w.WorkspaceID, AppID: w.AppID, EnvironmentID: w.EnvironmentID,
			ClusterID: w.ClusterID, Namespace: w.Namespace, ReleaseID: w.ReleaseID,
			ConfigVersion: w.ConfigVersion, ComponentName: comp.Name,
			WorkloadName: compWorkload, ServiceName: compSvc,
			HeadlessName:         headlessServiceName(compSvc, compWorkload),
			SecretName:           componentSecretName(w.AppID, comp.Name),
			RegistryConnectionID: regConnID,
			WorkloadKind:         compKind, Image: img, ServicePort: comp.ServicePort,
			Ports: comp.Ports, Replicas: comp.Replicas, Command: comp.Command, Args: comp.Args,
			Resources: comp.Resources, HealthCheck: comp.HealthCheck,
			Env: comp.Env, ExtraEnv: componentEnv, SecretKeys: compSecretKeys,
			Cluster: comp.Cluster, Volumes: comp.Volumes,
		})
	}

	units = append(units, workloadUnit{
		WorkspaceID: w.WorkspaceID, AppID: w.AppID, EnvironmentID: w.EnvironmentID,
		ClusterID: w.ClusterID, Namespace: w.Namespace, ReleaseID: w.ReleaseID,
		ConfigVersion: w.ConfigVersion, ComponentName: "",
		WorkloadName: names.Deployment, ServiceName: primaryService,
		HeadlessName:         headlessServiceName(primaryService, names.Deployment),
		SecretName:           names.Secret,
		RegistryConnectionID: strings.TrimSpace(w.Spec.RegistryConnectionID),
		WorkloadKind:         primaryKind, Image: w.Image, ServicePort: w.Spec.ServicePort,
		Ports: w.Spec.Ports, Replicas: w.Replicas, Command: w.Spec.Command, Args: w.Spec.Args,
		Resources: w.Spec.Resources, HealthCheck: w.Spec.HealthCheck,
		Env: w.Spec.Env, ExtraEnv: componentEnv, SecretKeys: w.SecretKeys,
		Cluster: w.Spec.Cluster, Volumes: w.Spec.Volumes,
	})

	// Order StatefulSets before Deployments so stateful dependencies start first.
	sort.SliceStable(units, func(i, j int) bool {
		iStateful := units[i].WorkloadKind == app.WorkloadKindStatefulSet
		jStateful := units[j].WorkloadKind == app.WorkloadKindStatefulSet
		return iStateful && !jStateful
	})
	return units
}

func (u workloadUnit) labels() map[string]string {
	return map[string]string{
		managedByLabel: managedByValue,
		appNameLabel:   u.WorkloadName,
		componentLabel: firstNonEmpty(u.ComponentName, "app"),
		workspaceLabel: u.WorkspaceID,
		appIDLabel:     u.AppID,
	}
}

func (u workloadUnit) selector() map[string]string {
	return map[string]string{managedByLabel: managedByValue, appNameLabel: u.WorkloadName}
}

func (u workloadUnit) servicePorts() []app.ServicePort {
	out := []app.ServicePort{{Name: "http", Port: u.ServicePort, TargetPort: u.ServicePort, Protocol: "TCP"}}
	seen := map[string]bool{fmt.Sprintf("TCP:%d", u.ServicePort): true}
	for _, p := range u.Ports {
		proto := firstNonEmpty(p.Protocol, "TCP")
		key := fmt.Sprintf("%s:%d", proto, p.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		target := p.TargetPort
		if target == 0 {
			target = p.Port
		}
		out = append(out, app.ServicePort{Name: p.Name, Port: p.Port, TargetPort: target, Protocol: proto})
	}
	return out
}

func (u workloadUnit) containerPorts() []any {
	ports := u.servicePorts()
	out := make([]any, 0, len(ports))
	seen := map[string]bool{}
	for _, p := range ports {
		key := fmt.Sprintf("%s:%d", p.Protocol, p.TargetPort)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, map[string]any{"name": p.Name, "containerPort": p.TargetPort, "protocol": p.Protocol})
	}
	return out
}

func (u workloadUnit) containerEnv() []any {
	merged := map[string]string{}
	for k, v := range u.ExtraEnv {
		merged[k] = v
	}
	for k, v := range u.Env {
		merged[k] = v
	}
	for _, key := range u.SecretKeys {
		delete(merged, key)
	}
	env := make([]any, 0, len(merged)+len(u.SecretKeys)+4)
	if u.Cluster.HeadlessService || u.WorkloadKind == app.WorkloadKindStatefulSet {
		merged["PODGENTS_HEADLESS_SERVICE"] = u.HeadlessName + "." + u.Namespace + ".svc.cluster.local"
		env = append(env,
			map[string]any{"name": "POD_NAME", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}}},
			map[string]any{"name": "POD_NAMESPACE", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.namespace"}}},
			map[string]any{"name": "POD_IP", "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "status.podIP"}}},
		)
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		env = append(env, map[string]any{"name": key, "value": merged[key]})
	}
	for _, key := range append([]string{}, u.SecretKeys...) {
		env = append(env, map[string]any{
			"name":      key,
			"valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": u.SecretName, "key": key}},
		})
	}
	return env
}

func (u workloadUnit) resources() map[string]any {
	return (workloadTarget{Spec: SnapshotSpec{Resources: u.Resources}}).resources()
}

func (u workloadUnit) probe() map[string]any {
	return (workloadTarget{Spec: SnapshotSpec{ServicePort: u.ServicePort, HealthCheck: u.HealthCheck}}).probe()
}

func (u workloadUnit) affinity() map[string]any {
	mode := u.Cluster.PodAntiAffinity
	if mode == "" || mode == app.AntiAffinityNone {
		return nil
	}
	term := map[string]any{
		"labelSelector": map[string]any{
			"matchExpressions": []any{
				map[string]any{"key": appNameLabel, "operator": "In", "values": []any{u.WorkloadName}},
			},
		},
		"topologyKey": "kubernetes.io/hostname",
	}
	if mode == app.AntiAffinityRequired {
		return map[string]any{
			"podAntiAffinity": map[string]any{"requiredDuringSchedulingIgnoredDuringExecution": []any{term}},
		}
	}
	return map[string]any{
		"podAntiAffinity": map[string]any{
			"preferredDuringSchedulingIgnoredDuringExecution": []any{
				map[string]any{"weight": 100, "podAffinityTerm": term},
			},
		},
	}
}

func (u workloadUnit) container() map[string]any {
	container := map[string]any{"name": "app", "image": u.Image, "ports": u.containerPorts()}
	if len(u.Command) > 0 {
		container["command"] = stringSliceAny(u.Command)
	}
	if len(u.Args) > 0 {
		container["args"] = stringSliceAny(u.Args)
	}
	if env := u.containerEnv(); len(env) > 0 {
		container["env"] = env
	}
	if resources := u.resources(); len(resources) > 0 {
		container["resources"] = resources
	}
	if probe := u.probe(); probe != nil {
		container["readinessProbe"] = probe
	}
	if len(u.Volumes) > 0 {
		mounts := make([]any, 0, len(u.Volumes))
		for _, vol := range u.Volumes {
			mounts = append(mounts, map[string]any{"name": vol.Name, "mountPath": vol.MountPath})
		}
		container["volumeMounts"] = mounts
	}
	return container
}

func (u workloadUnit) podSpec() map[string]any {
	spec := map[string]any{"containers": []any{u.container()}}
	if u.PullSecretName != "" {
		spec["imagePullSecrets"] = []any{map[string]any{"name": u.PullSecretName}}
	}
	if aff := u.affinity(); aff != nil {
		spec["affinity"] = aff
	}
	return spec
}
