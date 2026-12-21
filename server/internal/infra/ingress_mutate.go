package infra

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func decodeGatewayTargetStates(rawTargets []any) []gatewayTargetState {
	out := make([]gatewayTargetState, 0, len(rawTargets))
	for _, raw := range rawTargets {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		item := gatewayTargetState{
			ClusterID: stringParam(entry, "cluster_id"),
			Cluster:   stringParam(entry, "cluster"),
			Namespace: stringParam(entry, "namespace"),
			Name:      stringParam(entry, "ingress_name"),
			State:     stringParam(entry, "state"),
			Detail:    stringParam(entry, "detail"),
			Backend:   stringParam(entry, "backend_state"),
		}
		if addrs, ok := entry["addresses"].([]any); ok {
			for _, addr := range addrs {
				if s, ok := addr.(string); ok && s != "" {
					item.Addresses = append(item.Addresses, s)
				}
			}
		}
		if checkedAt, ok := entry["checked_at"].(string); ok {
			if parsed, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
				utc := parsed.UTC()
				item.CheckedAt = &utc
			}
		}
		out = append(out, item)
	}
	return out
}

func decodeStatusCheck(value map[string]any) StatusCheck {
	check := StatusCheck{State: "unknown"}
	if state, ok := value["state"].(string); ok && state != "" {
		check.State = state
	}
	check.Detail, _ = value["detail"].(string)
	if addresses, ok := value["addresses"].([]any); ok {
		for _, item := range addresses {
			if address, ok := item.(string); ok {
				check.Addresses = append(check.Addresses, address)
			}
		}
	}
	if status, ok := value["http_status"].(float64); ok {
		check.HTTPStatus = int(status)
	}
	if checkedAt, ok := value["checked_at"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
			utc := parsed.UTC()
			check.CheckedAt = &utc
		}
	}
	return check
}

// CreateIngress binds a host, path, and service port to an app environment and validates conflicts.
func (s *Service) CreateIngress(ctx context.Context, workspaceID, actorID string, in IngressInput, meta RequestMeta) (IngressRoute, error) {
	if !isUUID(in.AppID) {
		return IngressRoute{}, errInvalid("app_id", "")
	}
	if !isUUID(in.EnvironmentID) {
		return IngressRoute{}, errInvalid("environment_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, in.AppID); err != nil {
		return IngressRoute{}, err
	}
	host, err := normalizeHost(in.Host)
	if err != nil {
		return IngressRoute{}, err
	}
	path, pathType, err := normalizePath(in.Path, in.PathType)
	if err != nil {
		return IngressRoute{}, err
	}
	if in.ServicePort < 1 || in.ServicePort > 65535 {
		return IngressRoute{}, errInvalid("service_port", "out_of_range")
	}
	priority := 100
	if in.Priority != nil {
		priority = *in.Priority
	}
	if priority < 0 || priority > 1000 {
		return IngressRoute{}, errInvalid("priority", "out_of_range")
	}
	environment, err := s.GetEnvironment(ctx, workspaceID, in.EnvironmentID)
	if err != nil {
		return IngressRoute{}, err
	}
	if len(environment.ClusterIDs) == 0 {
		return IngressRoute{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "environment_has_no_cluster",
			"detail": "环境尚未映射集群，无法确定入口后端位置",
		})
	}
	certificateID, err := s.resolveRouteCertificate(ctx, workspaceID, in.TLS, host, in.CertificateID)
	if err != nil {
		return IngressRoute{}, err
	}
	backend, err := normalizeBackend(in.Backend)
	if err != nil {
		return IngressRoute{}, err
	}
	ingressID, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		if err := s.validateRouteConflicts(ctx, tx, workspaceID, host, path, pathType, priority, ""); err != nil {
			return "", err
		}
		now := s.now()
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO ingress_routes (
				workspace_id, app_id, environment_id, host, path, path_type, service_port, priority,
				tls, certificate_id, backend, created_by, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'')::uuid,$11,$12,$13) RETURNING id`,
			workspaceID, in.AppID, in.EnvironmentID, host, path, pathType, in.ServicePort, priority,
			in.TLS, certificateID, marshaled(backend), actorID, now)
		if err != nil {
			return "", errUnavailable("")
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.ingress.create", TargetKind: "ingress_route", TargetID: id,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"app_id": in.AppID, "environment_id": in.EnvironmentID, "host": host,
				"path": path, "service_port": in.ServicePort, "priority": priority, "tls": in.TLS,
			},
		}); err != nil {
			return "", errUnavailable("")
		}
		return id, nil
	})
	if err != nil {
		return IngressRoute{}, mapTxError(err)
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}

func (s *Service) resolveRouteCertificate(ctx context.Context, workspaceID string, tlsEnabled bool, host, certificateID string) (string, error) {
	if !tlsEnabled {
		if strings.TrimSpace(certificateID) != "" {
			return "", errInvalid("certificate_id", "certificate_requires_tls")
		}
		return "", nil
	}
	if strings.TrimSpace(certificateID) == "" {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_required_for_tls",
			"detail": "启用 HTTPS 需要绑定已签发或导入的证书",
		})
	}
	if !isUUID(certificateID) {
		return "", errInvalid("certificate_id", "")
	}
	certificate, err := s.GetCertificate(ctx, workspaceID, certificateID)
	if err != nil {
		return "", err
	}
	if certificate.NotAfter == nil {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_not_issued",
			"detail": "证书尚未签发完成，暂不可绑定到入口",
		})
	}
	if !certificateCoversHost(certificate.Domains, host) {
		return "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason": "certificate_domain_mismatch", "host": host, "domains": certificate.Domains,
			"detail": "证书域名不覆盖该入口主机",
		})
	}
	return certificate.ID, nil
}

// validateRouteConflicts checks path conflicts on the same host while holding a per-host advisory lock.
func (s *Service) validateRouteConflicts(ctx context.Context, tx pgx.Tx, workspaceID, host, path, pathType string, priority int, excludeID string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, workspaceID+"|"+host); err != nil {
		return errUnavailable("")
	}
	rows, err := tx.Query(ctx, `
		SELECT id, path, path_type, priority, app_id, environment_id
		FROM ingress_routes
		WHERE workspace_id = $1 AND host = $2 AND ($3 = '' OR id <> NULLIF($3,'')::uuid)`,
		workspaceID, host, excludeID)
	if err != nil {
		return errUnavailable("")
	}
	defer rows.Close()
	conflicts := make([]map[string]any, 0)
	for rows.Next() {
		var id, otherPath, otherType, appID, environmentID string
		var otherPriority int
		if err := rows.Scan(&id, &otherPath, &otherType, &otherPriority, &appID, &environmentID); err != nil {
			return errUnavailable("")
		}
		conflict := false
		reason := ""
		if otherPath == path && otherType == pathType {
			conflict, reason = true, "same_path"
		} else if otherType == "prefix" && pathType == "prefix" &&
			(isPathPrefix(otherPath, path) || isPathPrefix(path, otherPath)) && otherPriority == priority {
			conflict, reason = true, "overlapping_prefix_same_priority"
		}
		if conflict {
			conflicts = append(conflicts, map[string]any{
				"ingress_id": id, "app_id": appID, "environment_id": environmentID,
				"path": otherPath, "path_type": otherType, "priority": otherPriority, "reason": reason,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return errUnavailable("")
	}
	if len(conflicts) > 0 {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"reason": "ingress_conflict", "host": host, "conflicts": conflicts,
			"detail": "同一主机上存在冲突的域名路径；可调整路径或提高优先级",
		})
	}
	return nil
}

// UpdateIngress updates an ingress and resets observations so stale state cannot pass for the new config.
func (s *Service) UpdateIngress(ctx context.Context, workspaceID, ingressID, actorID string, in IngressInput, meta RequestMeta) (IngressRoute, error) {
	if !isUUID(ingressID) {
		return IngressRoute{}, errInvalid("ingress_id", "")
	}
	current, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return IngressRoute{}, err
	}
	appID := strings.TrimSpace(in.AppID)
	if appID == "" {
		appID = current.AppID
	}
	environmentID := strings.TrimSpace(in.EnvironmentID)
	if environmentID == "" {
		environmentID = current.EnvironmentID
	}
	if !isUUID(appID) || !isUUID(environmentID) {
		return IngressRoute{}, errInvalid("app_id", "")
	}
	if err := s.requireApp(ctx, workspaceID, appID); err != nil {
		return IngressRoute{}, err
	}
	host, err := normalizeHost(in.Host)
	if err != nil {
		return IngressRoute{}, err
	}
	path, pathType, err := normalizePath(in.Path, in.PathType)
	if err != nil {
		return IngressRoute{}, err
	}
	if in.ServicePort < 1 || in.ServicePort > 65535 {
		return IngressRoute{}, errInvalid("service_port", "out_of_range")
	}
	priority := current.Priority
	if in.Priority != nil {
		priority = *in.Priority
	}
	if priority < 0 || priority > 1000 {
		return IngressRoute{}, errInvalid("priority", "out_of_range")
	}
	if _, err := s.GetEnvironment(ctx, workspaceID, environmentID); err != nil {
		return IngressRoute{}, err
	}
	certificateID, err := s.resolveRouteCertificate(ctx, workspaceID, in.TLS, host, in.CertificateID)
	if err != nil {
		return IngressRoute{}, err
	}
	backend := current.Backend
	if len(in.Backend) > 0 {
		backend, err = normalizeBackend(in.Backend)
		if err != nil {
			return IngressRoute{}, err
		}
	}
	clearDeployedTargets := false
	if current.EnvironmentID != environmentID {
		if err := s.gatewayCleanup(ctx, workspaceID, current); err != nil {
			return IngressRoute{}, err
		}
		clearDeployedTargets = true
	} else if current.TLS && !in.TLS {
		targets, loadErr := s.loadDeployedTargets(ctx, workspaceID, current.ID)
		if loadErr != nil {
			return IngressRoute{}, loadErr
		}
		if err := s.gatewayCleanupTLSSecrets(ctx, workspaceID, targets); err != nil {
			return IngressRoute{}, err
		}
	}
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.validateRouteConflicts(ctx, tx, workspaceID, host, path, pathType, priority, ingressID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE ingress_routes
			SET app_id = $3, environment_id = $4, host = $5, path = $6, path_type = $7,
			    service_port = $8, priority = $9, tls = $10, certificate_id = NULLIF($11,'')::uuid,
			    backend = $12, observations = '{}'::jsonb,
			    deployed_targets = CASE WHEN $14 THEN '[]'::jsonb ELSE deployed_targets END,
			    updated_at = $13, version = version + 1
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, ingressID, appID, environmentID, host, path, pathType,
			in.ServicePort, priority, in.TLS, certificateID, marshaled(backend), s.now(), clearDeployedTargets)
		if err != nil {
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errNotFound()
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.ingress.update", TargetKind: "ingress_route", TargetID: ingressID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"host": host, "path": path, "service_port": in.ServicePort, "tls": in.TLS},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}); err != nil {
		return IngressRoute{}, mapTxError(err)
	}
	return s.GetIngress(ctx, workspaceID, ingressID)
}

// DeleteIngress removes cluster gateway resources first, then deletes the platform ingress record.
func (s *Service) DeleteIngress(ctx context.Context, workspaceID, ingressID, actorID string, meta RequestMeta) error {
	if !isUUID(ingressID) {
		return errInvalid("ingress_id", "")
	}
	route, err := s.GetIngress(ctx, workspaceID, ingressID)
	if err != nil {
		return err
	}
	if err := s.gatewayCleanup(ctx, workspaceID, route); err != nil {
		return err
	}
	return mapTxError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM ingress_routes WHERE workspace_id = $1 AND id = $2`, workspaceID, ingressID)
		if err != nil {
			return errUnavailable("")
		}
		if tag.RowsAffected() == 0 {
			return errNotFound()
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: "infra.ingress.delete", TargetKind: "ingress_route", TargetID: ingressID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"detail": "已移除平台下发的入口对象并解除平台侧绑定"},
		}); err != nil {
			return errUnavailable("")
		}
		return nil
	}))
}
