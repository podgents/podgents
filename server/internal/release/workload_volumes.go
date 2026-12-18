package release

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

// statefulSetRequiresRecreate reports whether desired changes an immutable StatefulSet spec field.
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

func storageQuantitiesEqual(left, right string) bool {
	leftBytes, leftOK := app.ParseStorageBytes(left)
	rightBytes, rightOK := app.ParseStorageBytes(right)
	if leftOK && rightOK {
		return leftBytes == rightBytes
	}
	return left == right
}

// expandUnitVolumes grows already-bound StatefulSet PVCs to match configured volume sizes.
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

func claimForPVCName(pvcName, workloadName string, volumes []app.VolumeClaim) (app.VolumeClaim, bool) {
	for _, volume := range volumes {
		if strings.HasPrefix(pvcName, volume.Name+"-"+workloadName+"-") {
			return volume, true
		}
	}
	return app.VolumeClaim{}, false
}
