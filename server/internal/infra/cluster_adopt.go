package infra

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// validateAPIServer validates the cluster endpoint: must be https, or loopback http for local dev/tests.
func (s *Service) validateAPIServer(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errInvalid("api_server", "required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errInvalid("api_server", "invalid_url")
	}
	if parsed.User != nil {
		return "", errInvalid("api_server", "must_not_embed_credentials")
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		host := parsed.Hostname()
		if host != "127.0.0.1" && host != "::1" && host != "localhost" {
			return "", errInvalid("api_server", "plaintext_not_allowed")
		}
	default:
		return "", errInvalid("api_server", "scheme_not_supported")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// AdoptCluster adopts an existing cluster by storing encrypted credentials and running read-only verification checks.
func (s *Service) AdoptCluster(ctx context.Context, workspaceID, actorID string, in AdoptInput, meta RequestMeta) (AdoptionResult, error) {
	name, err := normalizeClusterName(in.Name)
	if err != nil {
		return AdoptionResult{}, err
	}
	apiServer, err := s.validateAPIServer(in.APIServer)
	if err != nil {
		return AdoptionResult{}, err
	}
	credential := strings.TrimSpace(in.Credential)
	if credential == "" {
		return AdoptionResult{}, errInvalid("credential", "required")
	}
	if len(credential) > 8192 {
		return AdoptionResult{}, errInvalid("credential", "too_long")
	}
	caPEM := strings.TrimSpace(in.CACertPEM)
	if len(caPEM) > 1<<20 {
		return AdoptionResult{}, errInvalid("ca_cert_pem", "too_long")
	}
	ingressClass := strings.TrimSpace(in.IngressClass)
	if ingressClass != "" && (len(ingressClass) > 63 || !dnsLabelPattern.MatchString(ingressClass)) {
		return AdoptionResult{}, errInvalid("ingress_class", "must_be_dns1123_label")
	}
	if s.vault == nil {
		return AdoptionResult{}, errSecretUnavailable()
	}

	type adoptIDs struct {
		clusterID   string
		operationID string
	}
	ids, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (adoptIDs, error) {
		now := s.now()
		secretID, err := s.storeSecretTx(ctx, tx, workspaceID, "infra.cluster_credential", name, credential)
		if err != nil {
			return adoptIDs{}, err
		}
		credExpiresAt := parseJWTCredentialExpiry(credential)
		clusterID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO clusters (workspace_id, name, origin, state, api_server, ca_cert_pem,
			                      credential_secret_id, credential_expires_at, ingress_class, created_by, updated_at)
			VALUES ($1,$2,'adopted','pending',$3,NULLIF($4,''),$5,$6,$7,$8,$9)
			RETURNING id`,
			workspaceID, name, apiServer, caPEM, secretID, credExpiresAt, ingressClass, actorID, now)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return adoptIDs{}, errConflict("cluster_name_taken", map[string]any{"name": name})
			}
			return adoptIDs{}, errUnavailable("")
		}
		steps := []stepSpec{
			{Name: "connect"},
			{Name: "identity"},
			{Name: "version"},
			{Name: "capabilities"},
			{Name: "nodes"},
		}
		operationID, err := s.createOperation(ctx, tx, workspaceID, actorID, operationSpec{
			Kind:      "cluster.adopt",
			State:     v1.InfraOpRunning,
			ClusterID: clusterID,
			Target:    map[string]any{"api_server": apiServer, "origin": "adopted", "note": "只读核验；不重装节点，不覆盖已有工作负载"},
			Steps:     steps,
		}, meta)
		if err != nil {
			return adoptIDs{}, errUnavailable("")
		}
		return adoptIDs{clusterID: clusterID, operationID: operationID}, nil
	})
	if err != nil {
		return AdoptionResult{}, mapTxError(err)
	}
	if s.alertProvisioner != nil {
		_ = s.alertProvisioner(ctx, workspaceID, "cluster", ids.clusterID, name, actorID)
	}

	s.recordAdoption(ctx, workspaceID, ids.clusterID, actorID, ids.operationID, apiServer, caPEM, credential)

	cluster, err := s.GetCluster(ctx, workspaceID, ids.clusterID)
	if err != nil {
		return AdoptionResult{}, err
	}
	operation, err := s.GetOperation(ctx, workspaceID, ids.operationID)
	if err != nil {
		return AdoptionResult{}, err
	}
	return AdoptionResult{Cluster: cluster, Operation: operation}, nil
}

// recordAdoption runs read-only checks and writes the results to the cluster, operation steps, and logs.
func (s *Service) recordAdoption(ctx context.Context, workspaceID, clusterID, actorID, operationID, apiServer, caPEM, credential string) {
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.VerifyTimeout*2)
	defer cancel()
	result := s.probe.probe(probeCtx, probeInput{
		APIServer: apiServer,
		CACertPEM: caPEM,
		Token:     credential,
		MinMinor:  s.opts.KubernetesMinMinor,
		MaxMinor:  s.opts.KubernetesMaxMinor,
	}, s.now())

	now := s.now()
	state := v1.ClusterReady
	switch {
	case result.Failure != nil:
		if result.Failure.Category == "connect_failed" {
			state = v1.ClusterUnreachable
		} else {
			state = v1.ClusterFailed
		}
	case result.Connectivity.Category == "cluster_fault" || result.Degraded:
		state = v1.ClusterDegraded
	}

	_ = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		stageOrder := []string{"connect", "identity", "version", "capabilities", "nodes"}
		failedStage := ""
		if result.Failure != nil {
			failedStage = result.Failure.Stage
		}
		for index, name := range stageOrder {
			stepState := "succeeded"
			switch {
			case failedStage == "":
				stepState = "succeeded"
			case name == failedStage:
				stepState = "failed"
			case index > indexOf(stageOrder, failedStage):
				stepState = "skipped"
			}
			detail := adoptionStepDetail(name, result)
			stepResult := map[string]any{}
			switch name {
			case "nodes":
				stepResult["nodes"] = result.Nodes
			case "version":
				stepResult["version"] = result.Version
				stepResult["distribution"] = result.Distribution
			case "capabilities":
				stepResult["capabilities"] = result.Capabilities
			}
			var failurePayload []byte
			if stepState == "failed" && result.Failure != nil {
				failurePayload = marshaled(*result.Failure)
				if result.Failure.Category == "connect_failed" {
					failurePayload = marshaled(Failure{Stage: name, Code: "connect_failed", Message: result.Failure.Message, Category: "connect_failed", At: now})
				}
			}
			if _, err := tx.Exec(ctx, `
				UPDATE infra_operation_steps
				SET state = $3, result = $4, error = $5, finished_at = $6, updated_at = $6
				WHERE operation_id = $1 AND name = $2`,
				operationID, name, stepState, marshaled(stepResult), nullableJSON(failurePayload), now); err != nil {
				return err
			}
			level := "info"
			if stepState == "failed" {
				level = "error"
			}
			if err := s.appendLogTx(ctx, tx, operationID, level, name, detail, map[string]any{"state": stepState}); err != nil {
				return err
			}
		}
		if result.Failure != nil {
			if _, err := tx.Exec(ctx, `UPDATE infra_operations SET error = $2 WHERE id = $1`,
				operationID, marshaled(*result.Failure)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET kubernetes_version = $2, distribution = $3, capabilities = $4,
			       connectivity = $5, last_error = $6, updated_at = $7, version = version + 1
			WHERE workspace_id = $1 AND id = $8`,
			workspaceID, result.Version, result.Distribution, marshaled(result.Capabilities),
			marshaled(connectivityPayload(result.Connectivity)), nullableJSON(failurePayloadOf(result.Failure)),
			now, clusterID); err != nil {
			return err
		}
		if _, err := s.refreshOperation(ctx, tx, operationID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET state = $2, updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND id = $4 AND state IN ('pending', 'failed', 'ready', 'degraded', 'unreachable')`,
			workspaceID, string(state), now, clusterID); err != nil {
			return err
		}
		if err := s.upsertObservedNodes(ctx, tx, workspaceID, clusterID, result.Nodes, now); err != nil {
			return err
		}
		summaryLevel := "info"
		if result.Failure != nil {
			summaryLevel = "error"
		}
		if err := s.appendLogTx(ctx, tx, operationID, summaryLevel,
			"summary", adoptionSummary(state, result), map[string]any{"state": string(state)}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.cluster.adopt", TargetKind: "cluster", TargetID: clusterID,
			Details: map[string]any{"state": string(state), "category": connectivityCategory(result)},
		})
	})
}

func adoptionStepDetail(name string, result probeResult) string {
	switch name {
	case "connect":
		if result.Connectivity.State == "reachable" {
			return "集群 API 连接成功"
		}
		return "集群 API 连接失败：" + result.Connectivity.Detail
	case "identity":
		if result.Failure != nil && result.Failure.Category == "auth_failed" {
			return "集群身份校验失败"
		}
		return "集群身份校验通过"
	case "version":
		if result.Version == "" {
			return "未能读取集群版本"
		}
		return "集群版本 " + result.Version + "（" + result.Distribution + "）"
	case "capabilities":
		missing := 0
		for _, check := range result.Capabilities {
			if check.Required && check.State != "granted" {
				missing++
			}
		}
		if missing > 0 {
			return "缺少或无法确认必需能力"
		}
		return "必需能力检查通过"
	case "nodes":
		ready := 0
		for _, node := range result.Nodes {
			if node.Ready {
				ready++
			}
		}
		return "已观测节点：就绪 " + itoa(ready) + "/" + itoa(len(result.Nodes))
	}
	return ""
}

func adoptionSummary(state v1.ClusterState, result probeResult) string {
	switch state {
	case v1.ClusterUnreachable:
		return "纳管失败：无法连接集群 API，已保留记录可重试"
	case v1.ClusterFailed:
		if result.Failure != nil && result.Failure.Category == "auth_failed" {
			return "纳管失败：集群身份校验未通过，已保留记录可重试"
		}
		if result.Failure != nil {
			return "纳管失败：" + result.Failure.Message
		}
		return "纳管失败"
	case v1.ClusterDegraded:
		return "已纳管，但集群存在故障：" + result.Connectivity.Detail
	default:
		return "纳管完成"
	}
}

// upsertObservedNodes updates observed nodes in a batch and reconciles nodes that disappeared from the cluster API.
func (s *Service) upsertObservedNodes(ctx context.Context, tx pgx.Tx, workspaceID, clusterID string, nodes []NodeObservation, now time.Time) error {
	observedNames := make([]string, 0, len(nodes))
	var batch pgx.Batch
	for _, node := range nodes {
		name := strings.TrimSpace(node.Name)
		if name == "" {
			continue
		}
		observedNames = append(observedNames, name)
		nodeState := "not_ready"
		if node.Ready {
			nodeState = "ready"
		}
		batch.Queue(`
			INSERT INTO cluster_nodes (
				workspace_id, cluster_id, name, role, state, ready, schedulable,
				kubelet_version, cpu_millicores, memory_bytes, pods, last_observed_at, observation, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$12)
			ON CONFLICT (cluster_id, name) DO UPDATE SET
				role = EXCLUDED.role,
				ready = EXCLUDED.ready,
				schedulable = EXCLUDED.schedulable,
				kubelet_version = EXCLUDED.kubelet_version,
				cpu_millicores = EXCLUDED.cpu_millicores,
				memory_bytes = EXCLUDED.memory_bytes,
				pods = COALESCE(EXCLUDED.pods, cluster_nodes.pods),
				last_observed_at = EXCLUDED.last_observed_at,
				observation = EXCLUDED.observation,
				state = CASE
					WHEN cluster_nodes.state IN ('draining', 'drained', 'drain_failed', 'removing', 'removed')
					THEN cluster_nodes.state
					WHEN EXCLUDED.ready THEN 'ready'
					ELSE 'not_ready'
				END,
				updated_at = EXCLUDED.updated_at,
				version = cluster_nodes.version + 1`,
			workspaceID, clusterID, name, node.Role, nodeState,
			node.Ready, node.Schedulable, node.KubeletVersion, node.CPUMillicores, node.MemoryBytes, node.PodCount,
			now, marshaled(map[string]any{"source": "cluster_api", "role": node.Role}))
	}
	if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
		return errUnavailable("")
	}
	if len(observedNames) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes
			SET state = 'removed', ready = false, machine_id = NULL,
			    removed_at = coalesce(removed_at, $3), updated_at = $3, version = version + 1
			WHERE workspace_id = $1 AND cluster_id = $2
			  AND state NOT IN ('joining', 'removing', 'removed')
			  AND last_observed_at IS NOT NULL
			  AND NOT (name = ANY($4))`,
			workspaceID, clusterID, now, observedNames); err != nil {
			return errUnavailable("")
		}
	}
	return nil
}
