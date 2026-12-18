package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// DeriveServiceName produces a valid DNS-1123 service label from an application name, falling back to app-<shortID>.
func DeriveServiceName(name, appID string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if strings.HasPrefix(slug, "podgents-") {
		slug = strings.Trim(strings.TrimPrefix(slug, "podgents-"), "-")
	}
	if slug == "" || !dnsLabelRe.MatchString(slug) {
		trimmed := strings.ReplaceAll(appID, "-", "")
		if len(trimmed) > 8 {
			trimmed = trimmed[:8]
		}
		if trimmed == "" {
			return "app-service"
		}
		return "app-" + strings.ToLower(trimmed)
	}
	return slug
}

var storageSuffixes = map[string]int64{
	"Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40, "Pi": 1 << 50,
	"k": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "P": 1e15,
}

// ParseStorageBytes reads a storage quantity such as 10Gi or 500M into bytes.
func ParseStorageBytes(raw string) (int64, bool) {
	value := strings.TrimSpace(raw)
	multiplier := int64(1)
	for suffix, factor := range storageSuffixes {
		if strings.HasSuffix(value, suffix) {
			multiplier = factor
			value = strings.TrimSuffix(value, suffix)
			break
		}
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number <= 0 {
		return 0, false
	}
	return number * multiplier, true
}

// ComponentServiceName returns the service name of one component under the app service name.
func ComponentServiceName(baseServiceName, componentName string) string {
	if componentName == "" {
		return baseServiceName
	}
	if baseServiceName == "" {
		return FitDNSLabel(componentName)
	}
	return FitDNSLabel(baseServiceName + "-" + componentName)
}

// HeadlessServiceName returns the peer-discovery service name of a workload.
func HeadlessServiceName(serviceName, workloadName string) string {
	base := serviceName
	if base == "" {
		base = workloadName
	}
	return FitDNSLabel(base + "-headless")
}

// FitDNSLabel truncates a name to one DNS label while keeping a stable hash suffix.
func FitDNSLabel(value string) string {
	if len(value) <= 63 {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	suffix := "-" + hex.EncodeToString(sum[:3])
	trimmed := strings.TrimRight(value[:63-len(suffix)], "-")
	return trimmed + suffix
}

func workloadUsesHeadless(kind string, cluster ClusterTopology) bool {
	return kind == WorkloadKindStatefulSet || cluster.HeadlessService
}

type envTopologyCheck struct {
	environmentID string
	workloadKind  string
	cluster       ClusterTopology
	components    []ComponentConfig
}

// validateServiceNameChange re-checks service name ownership across every environment this app has configured.
func (s *Service) validateServiceNameChange(ctx context.Context, q sqlkit.Querier, workspaceID, appID, serviceName string) error {
	checks, err := sqlkit.QueryAll(ctx, q, `
		SELECT environment_id::text, coalesce(workload_kind, 'deployment'), coalesce(topology, '{}'::jsonb)
		FROM app_env_configs c
		WHERE c.workspace_id = $1 AND c.app_id = $2
		  AND c.config_version = (
			SELECT max(d.config_version) FROM app_env_configs d
			WHERE d.workspace_id = c.workspace_id AND d.app_id = c.app_id
			  AND d.environment_id = c.environment_id
		  )`, func(row sqlkit.Scanner) (envTopologyCheck, error) {
		var envID, kind string
		var topoRaw []byte
		if err := row.Scan(&envID, &kind, &topoRaw); err != nil {
			return envTopologyCheck{}, err
		}
		var topo storedTopology
		if len(topoRaw) > 0 {
			_ = json.Unmarshal(topoRaw, &topo)
		}
		return envTopologyCheck{
			environmentID: envID, workloadKind: kind,
			cluster: topo.Cluster, components: topo.Components,
		}, nil
	}, workspaceID, appID)
	if err != nil {
		return errUnavailable("")
	}
	return s.serviceNameConflictsForEnvs(ctx, q, workspaceID, appID, serviceName, checks)
}

// serviceNameConflicts rejects names this configuration would occupy that another app in the
// same environment already publishes, or that appear twice inside this app.
func (s *Service) serviceNameConflicts(ctx context.Context, q sqlkit.Querier, workspaceID, appID, environmentID,
	serviceName, workloadKind string, cluster ClusterTopology, components []ComponentConfig) error {
	return s.serviceNameConflictsForEnvs(ctx, q, workspaceID, appID, serviceName, []envTopologyCheck{{
		environmentID: environmentID,
		workloadKind:  workloadKind,
		cluster:       cluster,
		components:    components,
	}})
}

func (s *Service) serviceNameConflictsForEnvs(ctx context.Context, q sqlkit.Querier, workspaceID, appID,
	serviceName string, checks []envTopologyCheck) error {
	if len(checks) == 0 {
		return nil
	}
	ownByEnv := make(map[string]map[string]string, len(checks))
	envIDs := make([]string, 0, len(checks))
	for _, chk := range checks {
		own, err := collectOwnedServiceNames(serviceName, chk.workloadKind, chk.cluster, chk.components)
		if err != nil {
			return err
		}
		ownByEnv[chk.environmentID] = own
		envIDs = append(envIDs, chk.environmentID)
	}

	type otherRow struct {
		envID, id, name, service, kind string
		topologyRaw                    []byte
	}
	others, err := sqlkit.QueryAll(ctx, q, `
		SELECT cfg.environment_id::text, a.id::text, a.name, a.service_name,
		       coalesce(cfg.workload_kind, a.workload_kind, 'deployment'), coalesce(cfg.topology, '{}'::jsonb)
		FROM apps a
		JOIN LATERAL (
			SELECT DISTINCT ON (c.environment_id) c.environment_id, c.workload_kind, c.topology
			FROM app_env_configs c
			WHERE c.workspace_id = a.workspace_id AND c.app_id = a.id AND c.environment_id = ANY($2::uuid[])
			ORDER BY c.environment_id, c.config_version DESC
		) cfg ON true
		WHERE a.workspace_id = $1 AND a.id <> $3 AND a.deleted_at IS NULL`,
		func(row sqlkit.Scanner) (otherRow, error) {
			var r otherRow
			err := row.Scan(&r.envID, &r.id, &r.name, &r.service, &r.kind, &r.topologyRaw)
			return r, err
		}, workspaceID, envIDs, appID)
	if err != nil {
		return errUnavailable("")
	}
	for _, r := range others {
		own := ownByEnv[r.envID]
		if len(own) == 0 {
			continue
		}
		if r.service == "" {
			r.service = DeriveServiceName(r.name, r.id)
		}
		if r.kind == "" {
			r.kind = WorkloadKindDeployment
		}
		var topo storedTopology
		if len(r.topologyRaw) > 0 && json.Unmarshal(r.topologyRaw, &topo) != nil {
			continue
		}
		for _, name := range publishedServiceNames(r.service, r.kind, topo.Cluster, topo.Components) {
			if _, exists := own[name]; exists {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "service_name", "reason": "service_name_conflict", "service_name": name,
				})
			}
		}
	}
	return nil
}

func collectOwnedServiceNames(serviceName, workloadKind string, cluster ClusterTopology, components []ComponentConfig) (map[string]string, error) {
	own := map[string]string{}
	claim := func(name, owner string) error {
		if name == "" {
			return nil
		}
		if previous, exists := own[name]; exists && previous != owner {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "service_name", "reason": "service_name_conflict", "service_name": name,
			})
		}
		own[name] = owner
		return nil
	}
	if err := claim(serviceName, "app"); err != nil {
		return nil, err
	}
	if workloadUsesHeadless(workloadKind, cluster) {
		if err := claim(HeadlessServiceName(serviceName, ""), "app_headless"); err != nil {
			return nil, err
		}
	}
	for _, comp := range components {
		compName := ComponentServiceName(serviceName, comp.Name)
		if err := claim(compName, "component:"+comp.Name); err != nil {
			return nil, err
		}
		if workloadUsesHeadless(comp.WorkloadKind, comp.Cluster) {
			if err := claim(HeadlessServiceName(compName, ""), "component_headless:"+comp.Name); err != nil {
				return nil, err
			}
		}
	}
	return own, nil
}

func publishedServiceNames(service, kind string, cluster ClusterTopology, components []ComponentConfig) []string {
	names := []string{service}
	if workloadUsesHeadless(kind, cluster) {
		names = append(names, HeadlessServiceName(service, ""))
	}
	for _, comp := range components {
		compName := ComponentServiceName(service, comp.Name)
		names = append(names, compName)
		if workloadUsesHeadless(comp.WorkloadKind, comp.Cluster) {
			names = append(names, HeadlessServiceName(compName, ""))
		}
	}
	return names
}

// validateServiceLinks validates service link syntax and verifies all target apps exist in one batched query.
func (s *Service) validateServiceLinks(ctx context.Context, q sqlkit.Querier, workspaceID, appID string,
	links []ServiceLink) ([]ServiceLink, error) {
	if len(links) == 0 {
		return []ServiceLink{}, nil
	}
	if len(links) > maxServiceLinks {
		return nil, errInvalid("service_links", "too_many_links")
	}
	out := make([]ServiceLink, 0, len(links))
	seen := make(map[string]bool, len(links))
	targetIDs := make([]string, 0, len(links))
	for _, item := range links {
		parsed, err := uuid.Parse(strings.TrimSpace(item.AppID))
		if err != nil {
			return nil, errInvalid("service_links.app_id", "invalid_uuid")
		}
		targetID := parsed.String()
		if canonAppID, ok := sqlkit.CanonicalUUID(appID); ok && targetID == canonAppID {
			return nil, errInvalid("service_links.app_id", "cannot_link_self")
		} else if targetID == appID {
			return nil, errInvalid("service_links.app_id", "cannot_link_self")
		}
		comp := strings.ToLower(strings.TrimSpace(item.ComponentName))
		if comp != "" && (len(comp) > 32 || !dnsLabelRe.MatchString(comp)) {
			return nil, errInvalid("service_links.component_name", "must_be_dns1123_label")
		}
		alias := strings.TrimSpace(item.Alias)
		if alias != "" && !serviceAliasRe.MatchString(alias) {
			return nil, errInvalid("service_links.alias", "invalid_alias")
		}
		key := targetID + ":" + comp
		if seen[key] {
			return nil, errInvalid("service_links", "duplicate_link")
		}
		seen[key] = true
		targetIDs = append(targetIDs, targetID)
		out = append(out, ServiceLink{AppID: targetID, ComponentName: comp, Alias: alias})
	}
	existingIDs, err := sqlkit.QueryScalars[string](ctx, q, `
		SELECT id::text FROM apps
		WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND deleted_at IS NULL`,
		workspaceID, sqlkit.UniqueNonEmpty(targetIDs))
	if err != nil {
		return nil, errUnavailable("")
	}
	existing := stringSet(existingIDs)
	for _, item := range out {
		if !existing[item.AppID] {
			return nil, errInvalid("service_links.app_id", "app_not_found")
		}
	}
	return out, nil
}
