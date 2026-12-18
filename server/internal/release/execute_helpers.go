package release

import (
	"context"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/infra"
)

func (s *Service) resolveUnitPullAuths(ctx context.Context, workspaceID string, units []workloadUnit,
	fail func(stage, code, detail string) Target) (map[string]app.RegistryPullAuth, *Target) {
	regConnIDs := make([]string, 0, len(units))
	for _, unit := range units {
		if unit.RegistryConnectionID != "" {
			regConnIDs = append(regConnIDs, unit.RegistryConnectionID)
		}
	}
	if len(regConnIDs) == 0 {
		return nil, nil
	}
	pullAuths, err := s.apps.RegistryPullAuths(ctx, workspaceID, regConnIDs)
	if err != nil {
		f := fail("preparing", apiReason(err, "registry_credential_unavailable"), "镜像仓库凭据不可用："+err.Error())
		return nil, &f
	}
	return pullAuths, nil
}

func (s *Service) applyTargetSecretsAndPolicy(ctx context.Context, client *infra.ClusterClient, workload workloadTarget,
	units []workloadUnit, compSecrets map[string]map[string]string, pullAuths map[string]app.RegistryPullAuth,
	fail func(stage, code, detail string) Target) (map[string]any, *Target) {
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	secretMeta, err := applySecret(callCtx, client, workload)
	cancel()
	if err != nil {
		f := fail("deploying", "secret_apply_failed", "写入应用 Secret 失败："+err.Error())
		return nil, &f
	}
	for index := range units {
		unit := &units[index]
		if unit.ComponentName != "" {
			callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
			compSecErr := applyComponentSecret(callCtx, client, unit.Namespace, unit.WorkspaceID, unit.SecretName,
				unit.labels(), compSecrets[unit.ComponentName])
			cancel()
			if compSecErr != nil {
				f := fail("deploying", "secret_apply_failed", "写入组件 Secret 失败："+compSecErr.Error())
				return nil, &f
			}
		}
		if unit.RegistryConnectionID != "" {
			auth := pullAuths[unit.RegistryConnectionID]
			pullName := pullSecretName(unit.WorkloadName)
			callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
			applied, pullErr := applyPullSecret(callCtx, client, unit.Namespace, unit.WorkspaceID, pullName,
				unit.labels(), dockerConfigServer(auth.Host, unit.Image), auth.Username, auth.Password)
			cancel()
			if pullErr != nil {
				f := fail("deploying", "secret_apply_failed", "写入镜像拉取凭据失败："+pullErr.Error())
				return nil, &f
			}
			if applied {
				unit.PullSecretName = pullName
			}
		}
	}
	callCtx, cancel = context.WithTimeout(ctx, client.Timeout())
	err = applyEnvironmentIsolation(callCtx, client, workload, s.opts.IngressNamespaces)
	cancel()
	if err != nil {
		f := fail("deploying", "network_policy_apply_failed", "写入环境隔离策略失败："+err.Error())
		return nil, &f
	}
	return secretMeta, nil
}

func splitWorkloadUnits(units []workloadUnit) (componentUnits, primaryUnits []workloadUnit) {
	componentUnits = make([]workloadUnit, 0, len(units))
	primaryUnits = make([]workloadUnit, 0, 1)
	for _, unit := range units {
		if unit.ComponentName == "" {
			primaryUnits = append(primaryUnits, unit)
		} else {
			componentUnits = append(componentUnits, unit)
		}
	}
	return componentUnits, primaryUnits
}

func buildTargetWorkloadRecord(namespace string, snapshot Snapshot, desired int,
	secretMeta, primaryWorkloadMeta, primaryServiceMeta map[string]any,
	primaryUnits []workloadUnit, unitSummaries []map[string]any) map[string]any {
	record := map[string]any{
		"namespace":        namespace,
		"service":          primaryServiceMeta["service"],
		"secret":           secretMeta["secret"],
		"image":            snapshot.ImageRef,
		"image_digest":     snapshot.ImageDigest,
		"config_version":   snapshot.ConfigVersion,
		"replicas":         desired,
		"workload_kind":    firstNonEmpty(snapshot.Config.WorkloadKind, app.WorkloadKindDeployment),
		"isolation_policy": "namespace_network_policy",
	}
	if len(primaryUnits) > 0 && primaryUnits[0].PullSecretName != "" {
		record["pull_secret"] = primaryUnits[0].PullSecretName
	}
	if dep, ok := primaryWorkloadMeta["deployment"]; ok {
		record["deployment"] = dep
	}
	if sts, ok := primaryWorkloadMeta["statefulset"]; ok {
		record["statefulset"] = sts
	}
	if alias, ok := primaryServiceMeta["service_alias"]; ok {
		record["service_name"] = alias
	} else if snapshot.Config.ServiceName != "" {
		record["service_name"] = snapshot.Config.ServiceName
	}
	if headless, ok := primaryServiceMeta["headless_service"]; ok {
		record["headless_service"] = headless
	}
	if len(unitSummaries) > 0 {
		record["components"] = unitSummaries
	}
	return record
}
