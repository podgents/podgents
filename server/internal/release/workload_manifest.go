package release

import (
	"math"
	"strconv"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
)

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

func (u workloadUnit) podAnnotations(restartedAt string) map[string]any {
	annotations := map[string]any{
		configAnno:  strconv.Itoa(u.ConfigVersion),
		releaseAnno: u.ReleaseID,
	}
	if restartedAt != "" {
		annotations[restartedAnno] = restartedAt
	}
	return annotations
}

func (u workloadUnit) deploymentObject(restartedAt string) map[string]any {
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
				"metadata": map[string]any{"labels": anyMap(u.labels()), "annotations": u.podAnnotations(restartedAt)},
				"spec":     u.podSpec(),
			},
		},
	}
}

func (u workloadUnit) statefulsetObject(restartedAt string) map[string]any {
	policy := firstNonEmpty(u.Cluster.PodManagementPolicy, app.PodManagementOrderedReady)
	spec := map[string]any{
		"serviceName":          u.HeadlessName,
		"replicas":             u.Replicas,
		"podManagementPolicy":  policy,
		"revisionHistoryLimit": 5,
		"selector":             map[string]any{"matchLabels": anyMap(u.selector())},
		"updateStrategy":       map[string]any{"type": "RollingUpdate"},
		"template": map[string]any{
			"metadata": map[string]any{"labels": anyMap(u.labels()), "annotations": u.podAnnotations(restartedAt)},
			"spec":     u.podSpec(),
		},
	}
	if len(u.Volumes) > 0 {
		claims := make([]any, 0, len(u.Volumes))
		for _, vol := range u.Volumes {
			accessMode := firstNonEmpty(vol.AccessMode, "ReadWriteOnce")
			claimSpec := map[string]any{
				"accessModes": []any{accessMode},
				"resources":   map[string]any{"requests": map[string]any{"storage": vol.Size}},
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

func (u workloadUnit) pdbName() string { return workloadPDBName(u.WorkloadName) }
func (u workloadUnit) hpaName() string { return workloadHPAName(u.WorkloadName) }

// effectivePDBMinAvailable computes a safe PDB minAvailable strictly less than replicas to prevent eviction deadlocks.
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
		if ns := strings.TrimSpace(raw); ns != "" && !seen[ns] {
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
				map[string]any{"from": []any{map[string]any{"podSelector": map[string]any{}}}},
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
								"matchLabels": map[string]any{"podgents.io/ingress-controller": "true"},
							},
						},
					},
				},
			},
		},
	}
}
