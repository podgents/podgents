package release

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

const (
	envIsolationPolicyName = "podgents-env-isolation"
	environmentIDLabel     = "podgents.io/environment-id"
)

// workloadUnit represents one deployable Kubernetes workload unit (either the primary app or a named component).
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
	primaryKind := w.Spec.WorkloadKind
	if primaryKind == "" {
		primaryKind = app.WorkloadKindDeployment
	}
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
		compSvc := componentServiceName(primaryService, comp.Name)
		if compSvc == "" {
			compSvc = componentWorkloadName(w.AppID, comp.Name)
		}
		prefix := "PODGENTS_COMPONENT_" + sanitizeEnvPrefix(comp.Name)
		componentEnv[prefix+"_HOST"] = compSvc
		componentEnv[prefix+"_PORT"] = strconv.Itoa(comp.ServicePort)
		componentEnv[prefix+"_URL"] = fmt.Sprintf("http://%s:%d", compSvc, comp.ServicePort)
	}

	units := make([]workloadUnit, 0, 1+len(w.Spec.Components))
	for _, comp := range w.Spec.Components {
		compWorkload := componentWorkloadName(w.AppID, comp.Name)
		compSvc := componentServiceName(primaryService, comp.Name)
		if compSvc == "" {
			compSvc = compWorkload
		}
		compKind := comp.WorkloadKind
		if compKind == "" {
			compKind = app.WorkloadKindDeployment
		}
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

	primaryHeadless := headlessServiceName(primaryService, names.Deployment)
	units = append(units, workloadUnit{
		WorkspaceID: w.WorkspaceID, AppID: w.AppID, EnvironmentID: w.EnvironmentID,
		ClusterID: w.ClusterID, Namespace: w.Namespace, ReleaseID: w.ReleaseID,
		ConfigVersion: w.ConfigVersion, ComponentName: "",
		WorkloadName: names.Deployment, ServiceName: primaryService,
		HeadlessName:         primaryHeadless,
		SecretName:           names.Secret,
		RegistryConnectionID: strings.TrimSpace(w.Spec.RegistryConnectionID),
		WorkloadKind:         primaryKind, Image: w.Image, ServicePort: w.Spec.ServicePort,
		Ports: w.Spec.Ports, Replicas: w.Replicas, Command: w.Spec.Command, Args: w.Spec.Args,
		Resources: w.Spec.Resources, HealthCheck: w.Spec.HealthCheck,
		Env: w.Spec.Env, ExtraEnv: componentEnv, SecretKeys: w.SecretKeys,
		Cluster: w.Spec.Cluster, Volumes: w.Spec.Volumes,
	})

	// Order StatefulSets (databases/registries) before Deployments.
	sort.SliceStable(units, func(i, j int) bool {
		iStateful := units[i].WorkloadKind == app.WorkloadKindStatefulSet
		jStateful := units[j].WorkloadKind == app.WorkloadKindStatefulSet
		if iStateful != jStateful {
			return iStateful
		}
		return false
	})
	return units
}

func (u workloadUnit) labels() map[string]string {
	comp := u.ComponentName
	if comp == "" {
		comp = "app"
	}
	return map[string]string{
		managedByLabel: managedByValue,
		appNameLabel:   u.WorkloadName,
		componentLabel: comp,
		workspaceLabel: u.WorkspaceID,
		appIDLabel:     u.AppID,
	}
}

func (u workloadUnit) selector() map[string]string {
	return map[string]string{managedByLabel: managedByValue, appNameLabel: u.WorkloadName}
}

func (u workloadUnit) servicePorts() []app.ServicePort {
	out := []app.ServicePort{{
		Name: "http", Port: u.ServicePort, TargetPort: u.ServicePort, Protocol: "TCP",
	}}
	seen := map[string]bool{fmt.Sprintf("TCP:%d", u.ServicePort): true}
	for _, p := range u.Ports {
		proto := p.Protocol
		if proto == "" {
			proto = "TCP"
		}
		key := fmt.Sprintf("%s:%d", proto, p.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		target := p.TargetPort
		if target == 0 {
			target = p.Port
		}
		out = append(out, app.ServicePort{
			Name: p.Name, Port: p.Port, TargetPort: target, Protocol: proto,
		})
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
		out = append(out, map[string]any{
			"name": p.Name, "containerPort": p.TargetPort, "protocol": p.Protocol,
		})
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
	secretSet := map[string]bool{}
	for _, key := range u.SecretKeys {
		secretSet[key] = true
		delete(merged, key)
	}
	env := make([]any, 0, len(merged)+len(u.SecretKeys)+4)
	if u.Cluster.HeadlessService || u.WorkloadKind == app.WorkloadKindStatefulSet {
		merged["PODGENTS_HEADLESS_SERVICE"] = u.HeadlessName + "." + u.Namespace + ".svc.cluster.local"
		env = append(env,
			map[string]any{
				"name":      "POD_NAME",
				"valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}},
			},
			map[string]any{
				"name":      "POD_NAMESPACE",
				"valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.namespace"}},
			},
			map[string]any{
				"name":      "POD_IP",
				"valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "status.podIP"}},
			},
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
			"name": key,
			"valueFrom": map[string]any{
				"secretKeyRef": map[string]any{"name": u.SecretName, "key": key},
			},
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
				map[string]any{
					"key":      appNameLabel,
					"operator": "In",
					"values":   []any{u.WorkloadName},
				},
			},
		},
		"topologyKey": "kubernetes.io/hostname",
	}
	if mode == app.AntiAffinityRequired {
		return map[string]any{
			"podAntiAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution": []any{term},
			},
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
	container := map[string]any{
		"name":  "app",
		"image": u.Image,
		"ports": u.containerPorts(),
	}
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
			mounts = append(mounts, map[string]any{
				"name": vol.Name, "mountPath": vol.MountPath,
			})
		}
		container["volumeMounts"] = mounts
	}
	return container
}

func (u workloadUnit) podSpec() map[string]any {
	spec := map[string]any{
		"containers": []any{u.container()},
	}
	if u.PullSecretName != "" {
		spec["imagePullSecrets"] = []any{map[string]any{"name": u.PullSecretName}}
	}
	if aff := u.affinity(); aff != nil {
		spec["affinity"] = aff
	}
	return spec
}

func (u workloadUnit) serviceObjectNamed(name string, headless bool) map[string]any {
	ports := u.servicePorts()
	portObjs := make([]any, 0, len(ports))
	for _, p := range ports {
		portObjs = append(portObjs, map[string]any{
			"name": p.Name, "port": p.Port, "targetPort": p.TargetPort, "protocol": p.Protocol,
		})
	}
	spec := map[string]any{
		"type":     "ClusterIP",
		"selector": anyMap(u.selector()),
		"ports":    portObjs,
	}
	if headless {
		spec["clusterIP"] = "None"
		spec["publishNotReadyAddresses"] = true
	}
	return map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name": name, "namespace": u.Namespace, "labels": anyMap(u.labels()),
		},
		"spec": spec,
	}
}

func (u workloadUnit) deploymentObject(restartedAt string) map[string]any {
	podAnnotations := map[string]any{
		configAnno:  strconv.Itoa(u.ConfigVersion),
		releaseAnno: u.ReleaseID,
	}
	if restartedAt != "" {
		podAnnotations[restartedAnno] = restartedAt
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": map[string]any{
			"name": u.WorkloadName, "namespace": u.Namespace, "labels": anyMap(u.labels()),
		},
		"spec": map[string]any{
			"replicas": u.Replicas,
			"selector": map[string]any{"matchLabels": anyMap(u.selector())},
			"strategy": map[string]any{
				"type":          "RollingUpdate",
				"rollingUpdate": map[string]any{"maxUnavailable": 0, "maxSurge": 1},
			},
			"revisionHistoryLimit": 5,
			"template": map[string]any{
				"metadata": map[string]any{"labels": anyMap(u.labels()), "annotations": podAnnotations},
				"spec":     u.podSpec(),
			},
		},
	}
}

func (u workloadUnit) statefulsetObject(restartedAt string) map[string]any {
	podAnnotations := map[string]any{
		configAnno:  strconv.Itoa(u.ConfigVersion),
		releaseAnno: u.ReleaseID,
	}
	if restartedAt != "" {
		podAnnotations[restartedAnno] = restartedAt
	}
	policy := u.Cluster.PodManagementPolicy
	if policy == "" {
		policy = app.PodManagementOrderedReady
	}
	spec := map[string]any{
		"serviceName":          u.HeadlessName,
		"replicas":             u.Replicas,
		"podManagementPolicy":  policy,
		"revisionHistoryLimit": 5,
		"selector":             map[string]any{"matchLabels": anyMap(u.selector())},
		"updateStrategy":       map[string]any{"type": "RollingUpdate"},
		"template": map[string]any{
			"metadata": map[string]any{"labels": anyMap(u.labels()), "annotations": podAnnotations},
			"spec":     u.podSpec(),
		},
	}
	if len(u.Volumes) > 0 {
		claims := make([]any, 0, len(u.Volumes))
		for _, vol := range u.Volumes {
			accessMode := vol.AccessMode
			if accessMode == "" {
				accessMode = "ReadWriteOnce"
			}
			claimSpec := map[string]any{
				"accessModes": []any{accessMode},
				"resources": map[string]any{
					"requests": map[string]any{"storage": vol.Size},
				},
			}
			if vol.StorageClass != "" {
				claimSpec["storageClassName"] = vol.StorageClass
			}
			claims = append(claims, map[string]any{
				"metadata": map[string]any{"name": vol.Name, "labels": anyMap(u.labels())},
				"spec":     claimSpec,
			})
		}
		spec["volumeClaimTemplates"] = claims
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "StatefulSet",
		"metadata": map[string]any{
			"name": u.WorkloadName, "namespace": u.Namespace, "labels": anyMap(u.labels()),
		},
		"spec": spec,
	}
}

func workloadPDBName(workloadName string) string {
	return app.FitDNSLabel("podgents-pdb-" + workloadName)
}

func workloadHPAName(workloadName string) string {
	return app.FitDNSLabel("podgents-hpa-" + workloadName)
}

func (u workloadUnit) pdbName() string {
	return workloadPDBName(u.WorkloadName)
}

func (u workloadUnit) hpaName() string {
	return workloadHPAName(u.WorkloadName)
}

// effectivePDBMinAvailable computes a safe PDB minAvailable that never equals or exceeds replicas
// (which would deadlock pod evictions and node drains).
func effectivePDBMinAvailable(raw string, replicas int) (any, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || replicas <= 1 {
		return nil, false
	}
	if strings.HasSuffix(raw, "%") {
		pct, err := strconv.Atoi(strings.TrimSuffix(raw, "%"))
		if err != nil || pct < 1 || pct >= 100 {
			return nil, false
		}
		if int(math.Ceil(float64(pct)*float64(replicas)/100.0)) >= replicas {
			return replicas - 1, true
		}
		return raw, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return nil, false
	}
	if n >= replicas {
		return replicas - 1, true
	}
	return n, true
}

func (u workloadUnit) pdbObject() map[string]any {
	minAvail, ok := effectivePDBMinAvailable(u.Cluster.MinAvailable, u.Replicas)
	if !ok {
		minAvail = 1
	}
	return map[string]any{
		"apiVersion": "policy/v1",
		"kind":       "PodDisruptionBudget",
		"metadata": map[string]any{
			"name": u.pdbName(), "namespace": u.Namespace, "labels": anyMap(u.labels()),
		},
		"spec": map[string]any{
			"minAvailable": minAvail,
			"selector":     map[string]any{"matchLabels": anyMap(u.selector())},
		},
	}
}

func (u workloadUnit) hpaObject() map[string]any {
	cfg := u.Cluster.Autoscaling
	return map[string]any{
		"apiVersion": "autoscaling/v2",
		"kind":       "HorizontalPodAutoscaler",
		"metadata": map[string]any{
			"name": u.hpaName(), "namespace": u.Namespace, "labels": anyMap(u.labels()),
		},
		"spec": map[string]any{
			"scaleTargetRef": map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"name":       u.WorkloadName,
			},
			"minReplicas": cfg.MinReplicas,
			"maxReplicas": cfg.MaxReplicas,
			"metrics": []any{
				map[string]any{
					"type": "Resource",
					"resource": map[string]any{
						"name": "cpu",
						"target": map[string]any{
							"type":               "Utilization",
							"averageUtilization": cfg.TargetCPUUtilization,
						},
					},
				},
			},
		},
	}
}

var defaultIngressNamespaces = []string{"kube-system", "traefik", "ingress-nginx", "podgents-system"}

func environmentIsolationPolicyObject(namespace, workspaceID, environmentID string, extraIngressNamespaces ...string) map[string]any {
	seen := make(map[string]bool, len(defaultIngressNamespaces)+len(extraIngressNamespaces))
	values := make([]any, 0, len(defaultIngressNamespaces)+len(extraIngressNamespaces))
	for _, ns := range defaultIngressNamespaces {
		if !seen[ns] {
			seen[ns] = true
			values = append(values, ns)
		}
	}
	for _, raw := range extraIngressNamespaces {
		ns := strings.TrimSpace(raw)
		if ns != "" && !seen[ns] {
			seen[ns] = true
			values = append(values, ns)
		}
	}
	return map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata": map[string]any{
			"name":      envIsolationPolicyName,
			"namespace": namespace,
			"labels": map[string]any{
				managedByLabel:     managedByValue,
				workspaceLabel:     workspaceID,
				environmentIDLabel: environmentID,
			},
		},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []any{"Ingress"},
			"ingress": []any{
				map[string]any{
					"from": []any{
						map[string]any{"podSelector": map[string]any{}},
					},
				},
				map[string]any{
					"from": []any{
						map[string]any{
							"namespaceSelector": map[string]any{
								"matchExpressions": []any{
									map[string]any{
										"key":      "kubernetes.io/metadata.name",
										"operator": "In",
										"values":   values,
									},
								},
							},
						},
						map[string]any{
							"namespaceSelector": map[string]any{
								"matchLabels": map[string]any{
									"podgents.io/ingress-controller": "true",
								},
							},
						},
					},
				},
			},
		},
	}
}

func statefulsetPath(namespace, name string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/statefulsets/" + name
}

func statefulsetsPath(namespace string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/statefulsets"
}

func networkPolicyPath(namespace, name string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/networkpolicies/" + name
}

func networkPoliciesPath(namespace string) string {
	return "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/networkpolicies"
}

func pdbPath(namespace, name string) string {
	return "/apis/policy/v1/namespaces/" + namespace + "/poddisruptionbudgets/" + name
}

func pdbsPath(namespace string) string {
	return "/apis/policy/v1/namespaces/" + namespace + "/poddisruptionbudgets"
}

func hpaPath(namespace, name string) string {
	return "/apis/autoscaling/v2/namespaces/" + namespace + "/horizontalpodautoscalers/" + name
}

func hpasPath(namespace string) string {
	return "/apis/autoscaling/v2/namespaces/" + namespace + "/horizontalpodautoscalers"
}

// serviceOwnedBy reports whether an existing Service belongs to this app and platform.
func serviceOwnedBy(object map[string]any, appID string) bool {
	metadata, _ := object["metadata"].(map[string]any)
	labels, _ := metadata["labels"].(map[string]any)
	managedBy, _ := labels[managedByLabel].(string)
	owner, _ := labels[appIDLabel].(string)
	return managedBy == managedByValue && owner == appID
}

// applyStatusError turns a Kubernetes write status into an error, pointing at the repair path for permission gaps.
func applyStatusError(label string, status int) error {
	if status == http.StatusForbidden {
		return fmt.Errorf("写入 %s 返回 HTTP 403：集群凭据缺少该资源的写权限；平台创建的集群请重新核验权限，自建集群请补齐对应 RBAC", label)
	}
	return fmt.Errorf("写入 %s 返回 HTTP %d", label, status)
}

// statefulSetRequiresRecreate reports whether the desired StatefulSet changes a field the
// API server treats as immutable; such updates are rejected, so the object must be replaced.
func statefulSetRequiresRecreate(existing, desired map[string]any) bool {
	existingSpec, _ := existing["spec"].(map[string]any)
	desiredSpec, _ := desired["spec"].(map[string]any)
	if existingSpec == nil || desiredSpec == nil {
		return true
	}
	for _, key := range []string{"serviceName", "podManagementPolicy"} {
		if fmt.Sprint(existingSpec[key]) != fmt.Sprint(desiredSpec[key]) {
			return true
		}
	}
	return !volumeClaimTemplatesEqual(existingSpec["volumeClaimTemplates"], desiredSpec["volumeClaimTemplates"])
}

func volumeClaimTemplatesEqual(left, right any) bool {
	leftClaims, leftOK := left.([]any)
	rightClaims, rightOK := right.([]any)
	if !leftOK || !rightOK {
		return len(leftClaims) == 0 && len(rightClaims) == 0
	}
	if len(leftClaims) != len(rightClaims) {
		return false
	}
	for index := range leftClaims {
		leftClaim, _ := leftClaims[index].(map[string]any)
		rightClaim, _ := rightClaims[index].(map[string]any)
		leftMeta, _ := leftClaim["metadata"].(map[string]any)
		rightMeta, _ := rightClaim["metadata"].(map[string]any)
		if fmt.Sprint(leftMeta["name"]) != fmt.Sprint(rightMeta["name"]) {
			return false
		}
		leftSpec, _ := leftClaim["spec"].(map[string]any)
		rightSpec, _ := rightClaim["spec"].(map[string]any)
		if fmt.Sprint(leftSpec["accessModes"]) != fmt.Sprint(rightSpec["accessModes"]) {
			return false
		}
		leftSC, _ := leftSpec["storageClassName"].(string)
		rightSC, _ := rightSpec["storageClassName"].(string)
		// An empty desired class inherits the cluster default; compare only when it is set.
		if rightSC != "" && leftSC != rightSC {
			return false
		}
		leftStorage, _ := leftSpec["resources"].(map[string]any)
		rightStorage, _ := rightSpec["resources"].(map[string]any)
		leftRequests, _ := leftStorage["requests"].(map[string]any)
		rightRequests, _ := rightStorage["requests"].(map[string]any)
		if !storageQuantitiesEqual(fmt.Sprint(leftRequests["storage"]), fmt.Sprint(rightRequests["storage"])) {
			return false
		}
	}
	return true
}

// storageQuantitiesEqual compares two quantities by value, so 1024Mi and 1Gi stay equal.
func storageQuantitiesEqual(left, right string) bool {
	leftBytes, leftOK := app.ParseStorageBytes(left)
	rightBytes, rightOK := app.ParseStorageBytes(right)
	if leftOK && rightOK {
		return leftBytes == rightBytes
	}
	return left == right
}

func pvcPath(namespace, name string) string {
	return "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims/" + name
}

func pvcsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/persistentvolumeclaims"
}

// expandUnitVolumes grows existing claims to the configured size. StatefulSet templates never
// resize already-bound claims, so growth is applied directly to each PVC.
func expandUnitVolumes(ctx context.Context, client *infra.ClusterClient, unit workloadUnit) error {
	if len(unit.Volumes) == 0 {
		return nil
	}
	query := url.Values{}
	query.Set("labelSelector", appNameLabel+"="+unit.WorkloadName+","+managedByLabel+"="+managedByValue)
	var list struct {
		Items []map[string]any `json:"items"`
	}
	status, err := client.Do(ctx, http.MethodGet, pvcsPath(unit.Namespace)+"?"+query.Encode(), nil, &list)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("读取持久卷返回 HTTP %d", status)
	}
	for _, item := range list.Items {
		name := metadataString(item, "name")
		volume, matched := claimForPVCName(name, unit.WorkloadName, unit.Volumes)
		if !matched {
			continue
		}
		desired, ok := app.ParseStorageBytes(volume.Size)
		if !ok {
			return fmt.Errorf("存储卷 %s 的容量 %q 无法解析", volume.Name, volume.Size)
		}
		spec, _ := item["spec"].(map[string]any)
		if spec == nil {
			continue
		}
		resources, _ := spec["resources"].(map[string]any)
		requests, _ := resources["requests"].(map[string]any)
		current, _ := requests["storage"].(string)
		currentBytes, currentOK := app.ParseStorageBytes(current)
		if currentOK && desired <= currentBytes {
			continue
		}
		if requests == nil {
			requests = map[string]any{}
			resources = map[string]any{"requests": requests}
			spec["resources"] = resources
		}
		requests["storage"] = volume.Size
		delete(item, "status")
		putStatus, putErr := client.Do(ctx, http.MethodPut, pvcPath(unit.Namespace, name), item, nil)
		if putErr != nil {
			return putErr
		}
		if putStatus == http.StatusUnprocessableEntity {
			return fmt.Errorf("持久卷 %s 扩容到 %s 失败：StorageClass 不支持扩容（HTTP 422）", name, volume.Size)
		}
		if putStatus < 200 || putStatus >= 300 {
			return applyStatusError("持久卷 "+name, putStatus)
		}
	}
	return nil
}

// claimForPVCName matches a claim by its exact <claim>-<workload>- prefix, so claims whose
// names are prefixes of each other never grow the wrong volume.
func claimForPVCName(pvcName, workloadName string, volumes []app.VolumeClaim) (app.VolumeClaim, bool) {
	for _, volume := range volumes {
		if strings.HasPrefix(pvcName, volume.Name+"-"+workloadName+"-") {
			return volume, true
		}
	}
	return app.VolumeClaim{}, false
}

// deleteAndWait removes one object and waits for it to disappear so a replacement can be created.
func deleteAndWait(ctx context.Context, client *infra.ClusterClient, path string) error {
	return deleteAndWaitWithPolicy(ctx, client, path, "")
}

// deleteAndWaitWithPolicy deletes an object with an optional Kubernetes propagationPolicy (e.g. Orphan) and waits until gone.
func deleteAndWaitWithPolicy(ctx context.Context, client *infra.ClusterClient, path, propagationPolicy string) error {
	deletePath := path
	if propagationPolicy != "" {
		deletePath += "?propagationPolicy=" + url.QueryEscape(propagationPolicy)
	}
	status, err := client.Do(ctx, http.MethodDelete, deletePath, nil, nil)
	if err != nil {
		return err
	}
	if status != http.StatusNotFound && (status < 200 || status >= 300) {
		return fmt.Errorf("删除对象返回 HTTP %d", status)
	}
	for attempt := 0; attempt < 30; attempt++ {
		_, found, err := getObject(ctx, client, path)
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return fmt.Errorf("等待旧对象删除超时")
}

func deleteObjectIgnoreMissing(ctx context.Context, client *infra.ClusterClient, path string) error {
	status, err := client.Do(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || (status >= 200 && status < 300) {
		return nil
	}
	return fmt.Errorf("删除对象返回 HTTP %d", status)
}

func applySimpleObject(ctx context.Context, client *infra.ClusterClient, listPath, itemPath string,
	desired map[string]any, label string) error {
	existing, found, err := getObject(ctx, client, itemPath)
	if err != nil {
		return err
	}
	var status int
	var out map[string]any
	if !found {
		status, err = client.Do(ctx, http.MethodPost, listPath, desired, &out)
		if err == nil && status == http.StatusConflict {
			refetched, ok, refErr := getObject(ctx, client, itemPath)
			if refErr != nil {
				return refErr
			}
			if ok {
				if rv := metadataString(refetched, "resourceVersion"); rv != "" {
					desired["metadata"].(map[string]any)["resourceVersion"] = rv
				}
				status, err = client.Do(ctx, http.MethodPut, itemPath, desired, &out)
			}
		}
	} else {
		if rv := metadataString(existing, "resourceVersion"); rv != "" {
			desired["metadata"].(map[string]any)["resourceVersion"] = rv
		}
		status, err = client.Do(ctx, http.MethodPut, itemPath, desired, &out)
	}
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return applyStatusError(label, status)
	}
	return nil
}

func applyEnvironmentIsolation(ctx context.Context, client *infra.ClusterClient, target workloadTarget, extraIngressNamespaces []string) error {
	desired := environmentIsolationPolicyObject(target.Namespace, target.WorkspaceID, target.EnvironmentID, extraIngressNamespaces...)
	return applySimpleObject(ctx, client, networkPoliciesPath(target.Namespace),
		networkPolicyPath(target.Namespace, envIsolationPolicyName), desired, "NetworkPolicy")
}

func applyUnitServiceNamed(ctx context.Context, client *infra.ClusterClient, unit workloadUnit, name string, headless bool) error {
	desired := unit.serviceObjectNamed(name, headless)
	existing, found, err := getObject(ctx, client, servicePath(unit.Namespace, name))
	if err != nil {
		return err
	}
	if found && !serviceOwnedBy(existing, unit.AppID) {
		return fmt.Errorf("服务名 %s 已被本应用之外的对象占用", name)
	}
	var out map[string]any
	status := 0
	if !found {
		status, err = client.Do(ctx, http.MethodPost, servicesPath(unit.Namespace), desired, &out)
	} else {
		spec, _ := existing["spec"].(map[string]any)
		if spec != nil {
			spec["ports"] = desired["spec"].(map[string]any)["ports"]
			spec["selector"] = desired["spec"].(map[string]any)["selector"]
			if headless {
				spec["publishNotReadyAddresses"] = true
			}
		}
		existing["metadata"] = mergeMetadata(existing["metadata"], desired["metadata"].(map[string]any)["labels"])
		status, err = client.Do(ctx, http.MethodPut, servicePath(unit.Namespace, name), existing, &out)
	}
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return applyStatusError("应用 Service", status)
	}
	return nil
}

func applyUnitServices(ctx context.Context, client *infra.ClusterClient, unit workloadUnit) (map[string]any, error) {
	primaryService := unit.WorkloadName
	if unit.ComponentName != "" && unit.ServiceName != "" {
		primaryService = unit.ServiceName
	}
	if err := applyUnitServiceNamed(ctx, client, unit, primaryService, false); err != nil {
		return nil, err
	}
	meta := map[string]any{"service": primaryService, "port": unit.ServicePort}
	if unit.ComponentName == "" && unit.ServiceName != "" && unit.ServiceName != unit.WorkloadName {
		if err := applyUnitServiceNamed(ctx, client, unit, unit.ServiceName, false); err != nil {
			return nil, err
		}
		meta["service_alias"] = unit.ServiceName
	}
	if unit.Cluster.HeadlessService || unit.WorkloadKind == app.WorkloadKindStatefulSet {
		if err := applyUnitServiceNamed(ctx, client, unit, unit.HeadlessName, true); err != nil {
			return nil, err
		}
		meta["headless_service"] = unit.HeadlessName
	}
	return meta, nil
}

func applyUnitWorkload(ctx context.Context, client *infra.ClusterClient, unit workloadUnit) (map[string]any, bool, error) {
	isStateful := unit.WorkloadKind == app.WorkloadKindStatefulSet
	listPath := deploymentsPath(unit.Namespace)
	itemPath := deploymentPath(unit.Namespace, unit.WorkloadName)
	stalePath := statefulsetPath(unit.Namespace, unit.WorkloadName)
	label := "Deployment"
	if isStateful {
		listPath = statefulsetsPath(unit.Namespace)
		itemPath = statefulsetPath(unit.Namespace, unit.WorkloadName)
		stalePath = deploymentPath(unit.Namespace, unit.WorkloadName)
		label = "StatefulSet"
	}

	existing, found, err := getObject(ctx, client, itemPath)
	if err != nil {
		return nil, false, err
	}
	restartedAt := ""
	if found {
		if spec, ok := existing["spec"].(map[string]any); ok {
			if template, ok := spec["template"].(map[string]any); ok {
				if meta, ok := template["metadata"].(map[string]any); ok {
					if ann, ok := meta["annotations"].(map[string]any); ok {
						restartedAt, _ = ann[restartedAnno].(string)
					}
				}
			}
		}
	}
	var desired map[string]any
	if isStateful {
		desired = unit.statefulsetObject(restartedAt)
	} else {
		desired = unit.deploymentObject(restartedAt)
	}
	// A workload that switched kind must disappear first, or both controllers fight over the same pods.
	if _, staleFound, staleErr := getObject(ctx, client, stalePath); staleErr != nil {
		return nil, found, staleErr
	} else if staleFound {
		if err := deleteAndWait(ctx, client, stalePath); err != nil {
			return nil, found, err
		}
	}
	// serviceName, podManagementPolicy and volumeClaimTemplates are immutable: replace instead of updating.
	// Use propagationPolicy=Orphan when recreating a StatefulSet so live Pods are adopted rather than cascade-deleted.
	if isStateful && found && statefulSetRequiresRecreate(existing, desired) {
		if err := deleteAndWaitWithPolicy(ctx, client, itemPath, "Orphan"); err != nil {
			return nil, found, err
		}
		found = false
	}
	preserveHPAReplicas := func(live map[string]any) {
		if isStateful || unit.Cluster.Autoscaling == nil || !unit.Cluster.Autoscaling.Enabled || live == nil {
			return
		}
		current := intFromAny(live, "spec", "replicas")
		if current <= 0 {
			return
		}
		if unit.Cluster.Autoscaling.MinReplicas > 0 && current < unit.Cluster.Autoscaling.MinReplicas {
			current = unit.Cluster.Autoscaling.MinReplicas
		}
		if unit.Cluster.Autoscaling.MaxReplicas > 0 && current > unit.Cluster.Autoscaling.MaxReplicas {
			current = unit.Cluster.Autoscaling.MaxReplicas
		}
		if spec, ok := desired["spec"].(map[string]any); ok {
			spec["replicas"] = current
		}
	}
	var out map[string]any
	status := 0
	if !found {
		status, err = client.Do(ctx, http.MethodPost, listPath, desired, &out)
	} else {
		preserveHPAReplicas(existing)
		if rv := metadataString(existing, "resourceVersion"); rv != "" {
			desired["metadata"].(map[string]any)["resourceVersion"] = rv
		}
		status, err = client.Do(ctx, http.MethodPut, itemPath, desired, &out)
		if err == nil && status == http.StatusConflict {
			refetched, ok, refetchErr := getObject(ctx, client, itemPath)
			if refetchErr != nil {
				return nil, false, refetchErr
			}
			if ok {
				preserveHPAReplicas(refetched)
				desired["metadata"].(map[string]any)["resourceVersion"] = metadataString(refetched, "resourceVersion")
				status, err = client.Do(ctx, http.MethodPut, itemPath, desired, &out)
			}
		}
	}
	if err != nil {
		return nil, found, err
	}
	if status < 200 || status >= 300 {
		return nil, found, applyStatusError("应用 "+label, status)
	}
	if _, ok := effectivePDBMinAvailable(unit.Cluster.MinAvailable, unit.Replicas); ok {
		if err := applySimpleObject(ctx, client, pdbsPath(unit.Namespace), pdbPath(unit.Namespace, unit.pdbName()),
			unit.pdbObject(), "PodDisruptionBudget"); err != nil {
			return nil, found, err
		}
	} else {
		_ = deleteObjectIgnoreMissing(ctx, client, pdbPath(unit.Namespace, unit.pdbName()))
	}

	if !isStateful && unit.Cluster.Autoscaling != nil && unit.Cluster.Autoscaling.Enabled {
		if err := applySimpleObject(ctx, client, hpasPath(unit.Namespace), hpaPath(unit.Namespace, unit.hpaName()),
			unit.hpaObject(), "HorizontalPodAutoscaler"); err != nil {
			return nil, found, err
		}
	} else {
		_ = deleteObjectIgnoreMissing(ctx, client, hpaPath(unit.Namespace, unit.hpaName()))
	}

	if isStateful && len(unit.Volumes) > 0 {
		if err := expandUnitVolumes(ctx, client, unit); err != nil {
			return nil, found, err
		}
	}
	meta := map[string]any{
		"workload_kind": unit.WorkloadKind,
		"namespace":     unit.Namespace,
		"replicas":      unit.Replicas,
		"image":         unit.Image,
	}
	if isStateful {
		meta["statefulset"] = unit.WorkloadName
	} else {
		meta["deployment"] = unit.WorkloadName
	}
	return meta, found, nil
}

func observeUnitRollout(ctx context.Context, client *infra.ClusterClient, unit workloadUnit,
	stage string, now time.Time) rolloutState {
	isStateful := unit.WorkloadKind == app.WorkloadKindStatefulSet
	path := deploymentPath(unit.Namespace, unit.WorkloadName)
	kindLabel := "Deployment"
	if isStateful {
		path = statefulsetPath(unit.Namespace, unit.WorkloadName)
		kindLabel = "StatefulSet"
	}
	object, found, err := getObject(ctx, client, path)
	if err != nil {
		return rolloutState{
			Health: "unknown", Detail: fmt.Sprintf("读取 %s 失败，结果未知：%s", kindLabel, err.Error()),
			Failure: &Failure{Stage: stage, Code: "cluster_unreachable", Message: "读取 " + kindLabel + " 失败", At: now},
		}
	}
	if !found {
		return rolloutState{
			Health: "not_ready", Detail: kindLabel + " 不存在",
			Failure: &Failure{Stage: stage, Code: "workload_not_found", Message: "目标集群上没有该应用的 " + kindLabel, At: now},
		}
	}
	desired := intFromAny(object, "spec", "replicas")
	statusMap, _ := object["status"].(map[string]any)
	ready := intFromMap(statusMap, "readyReplicas")
	available := intFromMap(statusMap, "availableReplicas")
	current := intFromMap(statusMap, "currentReplicas")
	updated := intFromMap(statusMap, "updatedReplicas")
	total := intFromMap(statusMap, "replicas")
	generation := metadataInt64(object, "generation")
	observed := int64(intFromMap(statusMap, "observedGeneration"))
	currentRevision, _ := statusMap["currentRevision"].(string)
	updateRevision, _ := statusMap["updateRevision"].(string)
	evidence := map[string]any{
		"observed_at": now.Format(time.RFC3339), "workload_kind": unit.WorkloadKind,
		"desired_replicas": desired, "ready_replicas": ready,
		"available_replicas": available, "current_replicas": current,
		"updated_replicas": updated, "replicas": total,
		"generation": generation, "observed_generation": observed,
		"current_revision": currentRevision, "update_revision": updateRevision,
	}
	if generation > 0 && observed > 0 && observed < generation {
		return rolloutState{
			Health: "not_ready", Detail: "控制器尚未处理最新配置", Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "rollout_not_observed", Message: kindLabel + " 尚未被控制器观察到最新 generation", At: now},
		}
	}
	if desired == 0 {
		if total == 0 && ready == 0 {
			evidence["stopped"] = true
			return rolloutState{
				Health: "not_ready", Detail: "副本数为 0：应用已停服，没有可接流量的实例",
				Evidence: evidence, Stopped: true,
			}
		}
		return rolloutState{
			Health: "not_ready", Detail: "期望 0 副本但集群仍有实例", Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "scale_not_converged", Message: "仍有实例在运行", At: now},
		}
	}
	if isStateful {
		if !statefulSetRevisionsConverged(statusMap) {
			return rolloutState{
				Health: "not_ready", Detail: "StatefulSet 滚动尚未收敛", Evidence: evidence,
				Failure: &Failure{Stage: "verifying_health", Code: "rollout_not_converged", Message: "StatefulSet 的 currentRevision 与 updateRevision 不一致", At: now},
			}
		}
		if ready >= desired && updated >= desired && current >= desired && total <= desired {
			return rolloutState{Health: "ready", Detail: fmt.Sprintf("全部 %d 个有状态实例就绪", desired), Evidence: evidence}
		}
	} else {
		if ready >= desired && available >= desired && updated >= desired && total <= desired {
			return rolloutState{Health: "ready", Detail: fmt.Sprintf("全部 %d 个实例就绪", desired), Evidence: evidence}
		}
	}
	return rolloutState{
		Health:   "not_ready",
		Detail:   fmt.Sprintf("实例就绪 %d/%d（已更新 %d）", ready, desired, updated),
		Evidence: evidence,
		Failure:  &Failure{Stage: "verifying_health", Code: "instances_not_ready", Message: "实例未全部就绪", At: now},
	}
}

// observeUnitEndpoints reports whether the unit's Service has a ready endpoint. A workload can
// report ready while the endpoints controller and kube-proxy are still converging; a pre-deploy
// job that connects to the component would otherwise get connection refused.
func observeUnitEndpoints(ctx context.Context, client *infra.ClusterClient, unit workloadUnit, now time.Time) rolloutState {
	serviceName := unit.ServiceName
	if serviceName == "" {
		serviceName = unit.WorkloadName
	}
	path := "/api/v1/namespaces/" + unit.Namespace + "/endpoints/" + serviceName
	object, found, err := getObject(ctx, client, path)
	if err != nil {
		return rolloutState{
			Health: "unknown", Detail: fmt.Sprintf("读取 Service %s 端点失败，结果未知：%s", serviceName, err.Error()),
			Failure: &Failure{Stage: "verifying_health", Code: "cluster_unreachable", Message: "读取 Service 端点失败", At: now},
		}
	}
	evidence := map[string]any{"observed_at": now.Format(time.RFC3339), "service": serviceName}
	if !found {
		evidence["ready_addresses"] = 0
		return rolloutState{
			Health: "not_ready", Detail: fmt.Sprintf("Service %s 尚未创建", serviceName), Evidence: evidence,
			Failure: &Failure{Stage: "verifying_health", Code: "service_not_ready", Message: "Service 尚未创建", At: now},
		}
	}
	ready, notReady := endpointAddressCount(object)
	evidence["ready_addresses"] = ready
	evidence["not_ready_addresses"] = notReady
	if ready > 0 {
		return rolloutState{Health: "ready", Detail: fmt.Sprintf("Service %s 已有 %d 个就绪端点", serviceName, ready), Evidence: evidence}
	}
	return rolloutState{
		Health: "not_ready", Detail: fmt.Sprintf("Service %s 还没有就绪端点（not ready %d）", serviceName, notReady), Evidence: evidence,
		Failure: &Failure{Stage: "verifying_health", Code: "service_not_ready", Message: "Service 还没有就绪端点", At: now},
	}
}

// endpointAddressCount counts ready and not-ready addresses across the Endpoints object's subsets.
func endpointAddressCount(object map[string]any) (ready, notReady int) {
	subsets, _ := object["subsets"].([]any)
	for _, raw := range subsets {
		subset, _ := raw.(map[string]any)
		if addresses, ok := subset["addresses"].([]any); ok {
			ready += len(addresses)
		}
		if addresses, ok := subset["notReadyAddresses"].([]any); ok {
			notReady += len(addresses)
		}
	}
	return ready, notReady
}

// statefulSetRevisionsConverged reports whether the controller has finished rolling the current
// template. Revisions are empty before the controller first observes a StatefulSet.
func statefulSetRevisionsConverged(status map[string]any) bool {
	current, _ := status["currentRevision"].(string)
	updated, _ := status["updateRevision"].(string)
	return current == "" || updated == "" || current == updated
}

// unitPodSelector matches the workloads of one unit and keeps one-shot pre-deploy Job pods out.
func unitPodSelector(workloadName string) string {
	return appNameLabel + "=" + workloadName + "," + managedByLabel + "=" + managedByValue +
		"," + componentLabel + "!=pre-deploy"
}

func listPodsForUnit(ctx context.Context, client *infra.ClusterClient, namespace, workloadName string) ([]podSummary, error) {
	var list struct {
		Items []map[string]any `json:"items"`
	}
	query := url.Values{}
	query.Set("labelSelector", unitPodSelector(workloadName))
	status, err := client.Do(ctx, http.MethodGet,
		"/api/v1/namespaces/"+namespace+"/pods?"+query.Encode(), nil, &list)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取实例列表返回 HTTP %d", status)
	}
	out := make([]podSummary, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, summarizePod(item))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func cleanupStaleWorkloads(ctx context.Context, client *infra.ClusterClient, namespace string,
	prevWorkload map[string]any, current []workloadUnit) {
	activeWorkloads := map[string]bool{}
	activeServices := map[string]bool{}
	activeSecrets := map[string]bool{}
	for _, unit := range current {
		activeWorkloads[unit.WorkloadName] = true
		activeServices[unit.WorkloadName] = true
		if unit.ServiceName != "" {
			activeServices[unit.ServiceName] = true
		}
		if unit.Cluster.HeadlessService || unit.WorkloadKind == app.WorkloadKindStatefulSet {
			activeServices[unit.HeadlessName] = true
		}
		if len(unit.SecretKeys) > 0 && unit.SecretName != "" {
			activeSecrets[unit.SecretName] = true
		}
		if unit.PullSecretName != "" {
			activeSecrets[unit.PullSecretName] = true
		}
	}
	if prevSvc, _ := prevWorkload["service_name"].(string); prevSvc != "" && !activeServices[prevSvc] {
		_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, prevSvc))
	}
	if prevHeadless, _ := prevWorkload["headless_service"].(string); prevHeadless != "" && !activeServices[prevHeadless] {
		_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, prevHeadless))
	}
	if prevPull, _ := prevWorkload["pull_secret"].(string); prevPull != "" && !activeSecrets[prevPull] {
		_ = deleteObjectIgnoreMissing(ctx, client, secretPath(namespace, prevPull))
	}
	rawComps, _ := prevWorkload["components"].([]any)
	for _, raw := range rawComps {
		comp, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		wkName, _ := comp["workload_name"].(string)
		if wkName != "" && !activeWorkloads[wkName] {
			_ = deleteObjectIgnoreMissing(ctx, client, deploymentPath(namespace, wkName))
			_ = deleteObjectIgnoreMissing(ctx, client, statefulsetPath(namespace, wkName))
			_ = deleteObjectIgnoreMissing(ctx, client, pdbPath(namespace, workloadPDBName(wkName)))
			_ = deleteObjectIgnoreMissing(ctx, client, hpaPath(namespace, workloadHPAName(wkName)))
		}
		svcName, _ := comp["service_name"].(string)
		if svcName != "" && !activeServices[svcName] {
			_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, svcName))
		}
		hName, _ := comp["headless_service"].(string)
		if hName != "" && !activeServices[hName] {
			_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, hName))
		}
		secName, _ := comp["secret_name"].(string)
		if secName != "" && !activeSecrets[secName] {
			_ = deleteObjectIgnoreMissing(ctx, client, secretPath(namespace, secName))
		}
		pullName, _ := comp["pull_secret_name"].(string)
		if pullName != "" && !activeSecrets[pullName] {
			_ = deleteObjectIgnoreMissing(ctx, client, secretPath(namespace, pullName))
		}
	}
}

func exitWorkloadWithRecord(ctx context.Context, client *infra.ClusterClient, target workloadTarget,
	ingressIDs []string, prevWorkload map[string]any) map[string]any {
	names := namesForApp(target.AppID)
	deleted := make([]string, 0)
	failures := make([]string, 0)
	seenPaths := map[string]bool{}
	remove := func(path, label string) {
		if seenPaths[path] {
			return
		}
		seenPaths[path] = true
		status, err := client.Do(ctx, http.MethodDelete, path, nil, nil)
		if err != nil {
			failures = append(failures, label+": "+err.Error())
			return
		}
		if status == http.StatusNotFound {
			return
		}
		if status < 200 || status >= 300 {
			failures = append(failures, fmt.Sprintf("%s: HTTP %d", label, status))
			return
		}
		deleted = append(deleted, label)
	}

	verifyPaths := make([]struct {
		path  string
		label string
	}, 0, 8)
	seenVerify := map[string]bool{}
	addVerify := func(path, label string) {
		if seenVerify[path] {
			return
		}
		seenVerify[path] = true
		verifyPaths = append(verifyPaths, struct {
			path  string
			label string
		}{path: path, label: label})
	}

	remove(deploymentPath(target.Namespace, names.Deployment), "deployment")
	addVerify(deploymentPath(target.Namespace, names.Deployment), "Deployment")
	remove(statefulsetPath(target.Namespace, names.Deployment), "statefulset")
	addVerify(statefulsetPath(target.Namespace, names.Deployment), "StatefulSet")
	remove(servicePath(target.Namespace, names.Service), "service")
	if svcName, _ := prevWorkload["service_name"].(string); svcName != "" && svcName != names.Service {
		remove(servicePath(target.Namespace, svcName), "service/"+svcName)
	}
	if target.Spec.ServiceName != "" && target.Spec.ServiceName != names.Service {
		remove(servicePath(target.Namespace, target.Spec.ServiceName), "service/"+target.Spec.ServiceName)
	}
	if hName, _ := prevWorkload["headless_service"].(string); hName != "" {
		remove(servicePath(target.Namespace, hName), "headless/"+hName)
	} else if target.Spec.ServiceName != "" {
		remove(servicePath(target.Namespace, headlessServiceName(target.Spec.ServiceName, names.Deployment)), "headless")
	}
	remove(pdbPath(target.Namespace, workloadPDBName(names.Deployment)), "pdb")
	remove(hpaPath(target.Namespace, workloadHPAName(names.Deployment)), "hpa")

	removeComponent := func(wkName, svcName, hName, secName, pullName string) {
		if wkName != "" {
			remove(deploymentPath(target.Namespace, wkName), "deployment/"+wkName)
			addVerify(deploymentPath(target.Namespace, wkName), "Deployment/"+wkName)
			remove(statefulsetPath(target.Namespace, wkName), "statefulset/"+wkName)
			addVerify(statefulsetPath(target.Namespace, wkName), "StatefulSet/"+wkName)
			remove(pdbPath(target.Namespace, workloadPDBName(wkName)), "pdb/"+wkName)
			remove(hpaPath(target.Namespace, workloadHPAName(wkName)), "hpa/"+wkName)
		}
		if svcName != "" {
			remove(servicePath(target.Namespace, svcName), "service/"+svcName)
		}
		if hName != "" {
			remove(servicePath(target.Namespace, hName), "headless/"+hName)
		}
		if secName != "" {
			remove(secretPath(target.Namespace, secName), "secret/"+secName)
		}
		if pullName != "" {
			remove(secretPath(target.Namespace, pullName), "pull-secret/"+pullName)
		}
	}

	if rawComps, ok := prevWorkload["components"].([]any); ok {
		for _, raw := range rawComps {
			comp, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			wkName, _ := comp["workload_name"].(string)
			svcName, _ := comp["service_name"].(string)
			hName, _ := comp["headless_service"].(string)
			secName, _ := comp["secret_name"].(string)
			pullName, _ := comp["pull_secret_name"].(string)
			removeComponent(wkName, svcName, hName, secName, pullName)
		}
	}
	for _, comp := range target.Spec.Components {
		wkName := componentWorkloadName(target.AppID, comp.Name)
		svcName := componentServiceName(target.Spec.ServiceName, comp.Name)
		if svcName == "" {
			svcName = wkName
		}
		hName := headlessServiceName(svcName, wkName)
		secName := componentSecretName(target.AppID, comp.Name)
		pullName := pullSecretName(wkName)
		removeComponent(wkName, svcName, hName, secName, pullName)
	}

	// Clean up pre-deploy Jobs belonging to this app in the target namespace.
	jobQuery := url.Values{}
	jobQuery.Set("labelSelector", managedByLabel+"="+managedByValue+","+appIDLabel+"="+target.AppID+","+componentLabel+"=pre-deploy")
	var jobList struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if status, err := client.Do(ctx, http.MethodGet, "/apis/batch/v1/namespaces/"+target.Namespace+"/jobs?"+jobQuery.Encode(), nil, &jobList); err == nil && status >= 200 && status < 300 {
		for _, item := range jobList.Items {
			if name := strings.TrimSpace(item.Metadata.Name); name != "" {
				remove("/apis/batch/v1/namespaces/"+target.Namespace+"/jobs/"+name+"?propagationPolicy=Background", "job/"+name)
			}
		}
	}

	remove(secretPath(target.Namespace, names.Secret), "secret")
	remove(secretPath(target.Namespace, pullSecretName(names.Deployment)), "pull-secret")
	for _, ingressID := range ingressIDs {
		suffix := shortID(ingressID)
		remove("/apis/networking.k8s.io/v1/namespaces/"+target.Namespace+"/ingresses/podgents-ingress-"+suffix, "ingress/"+suffix)
		remove(secretPath(target.Namespace, "podgents-tls-"+suffix), "tls-secret/"+suffix)
	}

	// Poll until primary and component workloads actually disappear rather than failing on a single immediate GET.
	remaining := make([]struct {
		path  string
		label string
	}, len(verifyPaths))
	copy(remaining, verifyPaths)
	for attempt := 0; attempt < 30 && len(remaining) > 0; attempt++ {
		next := remaining[:0]
		for _, item := range remaining {
			_, stillThere, getErr := getObject(ctx, client, item.path)
			if getErr != nil {
				failures = append(failures, "verify: "+item.label+": "+getErr.Error())
				continue
			}
			if stillThere {
				next = append(next, item)
			}
		}
		remaining = next
		if len(remaining) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			break
		case <-time.After(500 * time.Millisecond):
		}
	}
	for _, item := range remaining {
		failures = append(failures, "verify: "+item.label+" 仍然存在")
	}
	return map[string]any{"deleted": deleted, "failures": failures, "verified": len(failures) == 0}
}
