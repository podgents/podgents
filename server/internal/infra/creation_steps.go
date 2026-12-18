package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// reportedNodeName returns the node name self-reported by the cluster's control plane machine in init_cluster.
func (s *Service) reportedNodeName(ctx context.Context, tx pgx.Tx, clusterID, operationID string) (string, string) {
	var machineID, nodeName string
	err := tx.QueryRow(ctx, `
		SELECT coalesce(st.machine_id::text, ''), coalesce(st.result->>'node_name', '')
		FROM infra_operation_steps st JOIN infra_operations op ON op.id = st.operation_id
		WHERE op.cluster_id = $1 AND st.name = 'init_cluster' AND st.state = 'succeeded'
		  AND coalesce(st.result->>'node_name', '') <> ''
		ORDER BY (st.operation_id = NULLIF($2, '')::uuid) DESC,
		         coalesce(st.finished_at, st.updated_at) DESC
		LIMIT 1`, clusterID, operationID).Scan(&machineID, &nodeName)
	if err != nil && !sqlkit.IsNotFound(err) {
		return "", ""
	}
	return strings.TrimSpace(machineID), strings.TrimSpace(nodeName)
}

func renamePlaceholderNodeTx(ctx context.Context, tx pgx.Tx, workspaceID, clusterID, machineID, nodeName string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		UPDATE cluster_nodes SET name = $3, updated_at = $4, version = version + 1
		WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $5
		  AND state IN ('joining','ready','not_ready')
		  AND NOT EXISTS (
			SELECT 1 FROM cluster_nodes other
			WHERE other.cluster_id = $2 AND other.name = $3 AND other.id <> cluster_nodes.id)`,
		workspaceID, clusterID, nodeName, now, machineID); err != nil {
		return errUnavailable("")
	}
	return nil
}

func parseRFC3339UTC(result map[string]any, key string) *time.Time {
	raw, ok := result[key].(string)
	if !ok || raw == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	utc := parsed.UTC()
	return &utc
}

// applyStepExtras persists the parts of executor results that affect nodes and clusters.
func (s *Service) applyStepExtras(ctx context.Context, tx pgx.Tx, workspaceID, operationID, stepID, stepName string, result map[string]any) error {
	clusterID, err := sqlkit.QueryScalar[*string](ctx, tx, `SELECT cluster_id FROM infra_operations WHERE id = $1`, operationID)
	if err != nil {
		return errUnavailable("")
	}
	now := s.now()
	switch stepName {
	case "init_cluster":
		if clusterID == nil {
			return nil
		}
		if secretID, ok := result["join_token_secret_id"].(string); ok && secretID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET join_token_secret_id = $3, updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND id = $2`, workspaceID, *clusterID, secretID, now); err != nil {
				return errUnavailable("")
			}
		}
		apiServer, _ := result["api_server"].(string)
		caPEM, _ := result["ca_cert_pem"].(string)
		kubeSecretID, _ := result["kube_token_secret_id"].(string)
		credExpiresAt := parseRFC3339UTC(result, "kube_token_expires_at")
		if apiServer != "" || kubeSecretID != "" || credExpiresAt != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET api_server = coalesce(NULLIF($3,''), api_server),
				       ca_cert_pem = coalesce(NULLIF($4,''), ca_cert_pem),
				       credential_secret_id = coalesce(NULLIF($5,'')::uuid, credential_secret_id),
				       credential_expires_at = coalesce($6, credential_expires_at),
				       updated_at = $7, version = version + 1
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, *clusterID, apiServer, caPEM, kubeSecretID, credExpiresAt, now); err != nil {
				return errUnavailable("")
			}
		}
		if nodeName, ok := result["node_name"].(string); ok && strings.TrimSpace(nodeName) != "" {
			if machineID, _ := s.reportedNodeName(ctx, tx, *clusterID, operationID); machineID != "" {
				return renamePlaceholderNodeTx(ctx, tx, workspaceID, *clusterID, machineID, strings.TrimSpace(nodeName), now)
			}
		}
	case "install_ingress":
		if clusterID == nil {
			return nil
		}
		ingressClass, _ := result["ingress_class"].(string)
		var upstreamsJSON []byte
		if rawUpstreams, ok := result["upstream_addresses"].([]any); ok && len(rawUpstreams) > 0 {
			upstreams := make([]string, 0, len(rawUpstreams))
			for _, entry := range rawUpstreams {
				if addr, ok := entry.(string); ok && strings.TrimSpace(addr) != "" {
					upstreams = append(upstreams, strings.TrimSpace(addr))
				}
			}
			if len(upstreams) > 0 {
				upstreamsJSON = marshaled(upstreams)
			}
		}
		if strings.TrimSpace(ingressClass) != "" || len(upstreamsJSON) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET ingress_class = coalesce(NULLIF($3,''), ingress_class),
				       ingress_upstreams = coalesce($4::jsonb, ingress_upstreams),
				       updated_at = $5, version = version + 1
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, *clusterID, strings.TrimSpace(ingressClass), nullableJSON(upstreamsJSON), now); err != nil {
				return errUnavailable("")
			}
		}
	case "verify_reachability":
		if clusterID == nil {
			return nil
		}
		apiServer, _ := result["api_server"].(string)
		version, _ := result["kubernetes_version"].(string)
		distribution, _ := result["distribution"].(string)
		var connectivity, capabilities []byte
		if payload, ok := result["connectivity"].(map[string]any); ok && len(payload) > 0 {
			connectivity = marshaled(payload)
		}
		if payload, ok := result["capabilities"]; ok && payload != nil {
			capabilities = marshaled(payload)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE clusters SET api_server = coalesce(NULLIF($3,''), api_server),
			       kubernetes_version = coalesce(NULLIF($4,''), kubernetes_version),
			       distribution = coalesce(NULLIF($5,''), distribution),
			       connectivity = coalesce($6::jsonb, connectivity),
			       capabilities = coalesce($7::jsonb, capabilities),
			       last_error = NULL, updated_at = $8, version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, *clusterID, apiServer, version, distribution, connectivity, capabilities, now); err != nil {
			return errUnavailable("")
		}
	case "apply_control_plane_rbac":
		if clusterID == nil {
			return nil
		}
		kubeSecretID, _ := result["kube_token_secret_id"].(string)
		caPEM, _ := result["ca_cert_pem"].(string)
		credExpiresAt := parseRFC3339UTC(result, "kube_token_expires_at")
		if kubeSecretID != "" {
			previousSecretID, _ := sqlkit.QueryScalar[string](ctx, tx, `
				SELECT coalesce(credential_secret_id::text, '') FROM clusters
				WHERE workspace_id = $1 AND id = $2`, workspaceID, *clusterID)
			if previousSecretID != "" && previousSecretID != kubeSecretID {
				if _, err := tx.Exec(ctx, `
					UPDATE secrets SET cleared_at = $2
					WHERE workspace_id = $1 AND id = $3 AND cleared_at IS NULL`,
					workspaceID, now, previousSecretID); err != nil {
					return errUnavailable("")
				}
			}
			if _, err := tx.Exec(ctx, `
				UPDATE clusters SET credential_secret_id = $3::uuid,
				       credential_expires_at = coalesce($4, credential_expires_at),
				       ca_cert_pem = coalesce(NULLIF($5,''), ca_cert_pem),
				       updated_at = $6, version = version + 1
				WHERE workspace_id = $1 AND id = $2`,
				workspaceID, *clusterID, kubeSecretID, credExpiresAt, caPEM, now); err != nil {
				return errUnavailable("")
			}
		}
	case "verify_cluster":
		if clusterID == nil {
			return nil
		}
		nodes, _ := result["nodes"].([]any)
		observed := make([]string, 0, len(nodes))
		var batch pgx.Batch
		for _, raw := range nodes {
			entry, _ := raw.(map[string]any)
			name, _ := entry["name"].(string)
			ready, _ := entry["ready"].(bool)
			if name == "" {
				continue
			}
			observed = append(observed, name)
			batch.Queue(`
				UPDATE cluster_nodes SET ready = $4, state = CASE WHEN $4 THEN 'ready' ELSE 'not_ready' END,
				       joined_at = coalesce(joined_at, $5), last_observed_at = $5, updated_at = $5,
				       version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND name = $3 AND state IN ('joining','ready','not_ready')`,
				workspaceID, *clusterID, name, ready, now)
		}
		if err := sqlkit.ExecBatch(ctx, tx, &batch); err != nil {
			return errUnavailable("")
		}
		machineID, reportedName := s.reportedNodeName(ctx, tx, *clusterID, operationID)
		if machineID == "" || reportedName == "" {
			return nil
		}
		if indexOf(observed, reportedName) < len(observed) {
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET state = 'removed', ready = false, removed_at = $4, machine_id = NULL,
				       updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND machine_id = $3 AND name <> $5
				  AND state IN ('joining','ready','not_ready')
				  AND NOT (name = ANY($6))`,
				workspaceID, *clusterID, machineID, now, reportedName, observed); err != nil {
				return errUnavailable("")
			}
			if _, err := tx.Exec(ctx, `
				UPDATE cluster_nodes SET machine_id = $3, updated_at = $4, version = version + 1
				WHERE workspace_id = $1 AND cluster_id = $2 AND name = $5
				  AND machine_id IS NULL AND state IN ('joining','ready','not_ready')`,
				workspaceID, *clusterID, machineID, now, reportedName); err != nil {
				return errUnavailable("")
			}
			return nil
		}
		return renamePlaceholderNodeTx(ctx, tx, workspaceID, *clusterID, machineID, reportedName, now)
	case "join_node":
		nodeID, err := sqlkit.QueryScalar[*string](ctx, tx, `SELECT node_id FROM infra_operations WHERE id = $1`, operationID)
		if err != nil {
			return errUnavailable("")
		}
		nodeName, _ := result["node_name"].(string)
		nodeName = strings.TrimSpace(nodeName)
		if nodeName == "" {
			return nil
		}
		if nodeID == nil {
			machineID, err := sqlkit.QueryScalar[*string](ctx, tx, `SELECT machine_id FROM infra_operation_steps WHERE id = $1`, stepID)
			if err != nil {
				return errUnavailable("")
			}
			if machineID != nil && clusterID != nil {
				return renamePlaceholderNodeTx(ctx, tx, workspaceID, *clusterID, *machineID, nodeName, now)
			}
			return nil
		}
		ready, _ := result["ready"].(bool)
		if _, err := tx.Exec(ctx, `
			UPDATE cluster_nodes SET name = $3, ready = $4,
			       state = CASE WHEN $4 THEN 'ready' ELSE 'not_ready' END,
			       joined_at = coalesce(joined_at, $5), last_observed_at = $5, updated_at = $5,
			       version = version + 1
			WHERE workspace_id = $1 AND id = $2`, workspaceID, *nodeID, nodeName, ready, now); err != nil {
			return errUnavailable("")
		}
	}
	return nil
}
