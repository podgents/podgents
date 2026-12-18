package release

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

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
		if svcName, _ := comp["service_name"].(string); svcName != "" && !activeServices[svcName] {
			_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, svcName))
		}
		if hName, _ := comp["headless_service"].(string); hName != "" && !activeServices[hName] {
			_ = deleteObjectIgnoreMissing(ctx, client, servicePath(namespace, hName))
		}
		if secName, _ := comp["secret_name"].(string); secName != "" && !activeSecrets[secName] {
			_ = deleteObjectIgnoreMissing(ctx, client, secretPath(namespace, secName))
		}
		if pullName, _ := comp["pull_secret_name"].(string); pullName != "" && !activeSecrets[pullName] {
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

	type verifyItem struct {
		path  string
		label string
	}
	verifyPaths := make([]verifyItem, 0, 8)
	seenVerify := map[string]bool{}
	addVerify := func(path, label string) {
		if seenVerify[path] {
			return
		}
		seenVerify[path] = true
		verifyPaths = append(verifyPaths, verifyItem{path: path, label: label})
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
		svcName := firstNonEmpty(componentServiceName(target.Spec.ServiceName, comp.Name), wkName)
		hName := headlessServiceName(svcName, wkName)
		secName := componentSecretName(target.AppID, comp.Name)
		pullName := pullSecretName(wkName)
		removeComponent(wkName, svcName, hName, secName, pullName)
	}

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

	remaining := make([]verifyItem, len(verifyPaths))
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
