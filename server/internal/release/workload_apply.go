package release

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

func serviceOwnedBy(object map[string]any, appID string) bool {
	metadata, _ := object["metadata"].(map[string]any)
	labels, _ := metadata["labels"].(map[string]any)
	managedBy, _ := labels[managedByLabel].(string)
	owner, _ := labels[appIDLabel].(string)
	return managedBy == managedByValue && owner == appID
}

func applyStatusError(label string, status int) error {
	if status == http.StatusForbidden {
		return fmt.Errorf("写入 %s 返回 HTTP 403：集群凭据缺少该资源的写权限；平台创建的集群请重新核验权限，自建集群请补齐对应 RBAC", label)
	}
	return fmt.Errorf("写入 %s 返回 HTTP %d", label, status)
}

func deleteAndWait(ctx context.Context, client *infra.ClusterClient, path string) error {
	return deleteAndWaitWithPolicy(ctx, client, path, "")
}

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
		if spec, ok := existing["spec"].(map[string]any); ok {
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
	if _, staleFound, staleErr := getObject(ctx, client, stalePath); staleErr != nil {
		return nil, found, staleErr
	} else if staleFound {
		if err := deleteAndWait(ctx, client, stalePath); err != nil {
			return nil, found, err
		}
	}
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
		"workload_kind": unit.WorkloadKind, "namespace": unit.Namespace,
		"replicas": unit.Replicas, "image": unit.Image,
	}
	if isStateful {
		meta["statefulset"] = unit.WorkloadName
	} else {
		meta["deployment"] = unit.WorkloadName
	}
	return meta, found, nil
}
