package release

import (
	"context"
	"strconv"
	"strings"

	"github.com/podgents/podgents/server/internal/app"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type linkedAppService struct {
	serviceName  string
	workloadKind string
	servicePort  int
	topology     storedEnvTopology
}

// resolveServiceLinkEnv batch-resolves environment-scoped service discovery variables for declared service links.
func (s *Service) resolveServiceLinkEnv(ctx context.Context, workspaceID, environmentID, namespace string,
	links []app.ServiceLink) map[string]string {
	out := map[string]string{}
	if len(links) == 0 {
		return out
	}
	rawIDs := make([]string, 0, len(links))
	for _, link := range links {
		rawIDs = append(rawIDs, link.AppID)
	}
	appIDs := uniqueUUIDs(rawIDs)
	if len(appIDs) == 0 {
		return out
	}
	resolved, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT a.id::text, a.name, a.service_name, a.workload_kind, a.service_port,
		       coalesce(cfg.service_port, 0), coalesce(cfg.workload_kind, ''), coalesce(cfg.topology, '{}'::jsonb)
		FROM apps a
		LEFT JOIN LATERAL (
			SELECT c.service_port, c.workload_kind, c.topology
			FROM deployment_targets dt
			JOIN app_env_configs c
			  ON c.workspace_id = dt.workspace_id
			 AND c.app_id = dt.app_id
			 AND c.environment_id = dt.environment_id
			 AND c.config_version = dt.config_version
			WHERE dt.workspace_id = a.workspace_id
			  AND dt.app_id = a.id
			  AND dt.environment_id = $3
			  AND dt.state <> 'exited'
			  AND dt.config_version IS NOT NULL
			ORDER BY dt.updated_at DESC
			LIMIT 1
		) cfg ON true
		WHERE a.workspace_id = $1 AND a.id = ANY($2::uuid[]) AND a.deleted_at IS NULL`,
		func(row sqlkit.Scanner) (string, linkedAppService, error) {
			var appID, appName, serviceName, workloadKind, cfgKind string
			var servicePort, cfgPort int
			var topoRaw []byte
			if err := row.Scan(&appID, &appName, &serviceName, &workloadKind, &servicePort, &cfgPort, &cfgKind, &topoRaw); err != nil {
				return "", linkedAppService{}, err
			}
			if serviceName == "" {
				serviceName = app.DeriveServiceName(appName, appID)
			}
			if cfgPort > 0 {
				servicePort = cfgPort
			}
			if cfgKind != "" {
				workloadKind = cfgKind
			}
			return appID, linkedAppService{
				serviceName:  serviceName,
				workloadKind: workloadKind,
				servicePort:  servicePort,
				topology:     sqlkit.UnmarshalJSONOr(topoRaw, storedEnvTopology{}),
			}, nil
		}, workspaceID, appIDs, environmentID)
	if err != nil {
		return out
	}

	for _, link := range links {
		meta, ok := resolved[link.AppID]
		if !ok {
			continue
		}
		targetSvc := meta.serviceName
		targetPort := meta.servicePort
		headless := meta.topology.Cluster.HeadlessService || meta.workloadKind == app.WorkloadKindStatefulSet
		if link.ComponentName != "" {
			targetSvc = componentServiceName(meta.serviceName, link.ComponentName)
			for _, comp := range meta.topology.Components {
				if comp.Name == link.ComponentName {
					if comp.ServicePort > 0 {
						targetPort = comp.ServicePort
					}
					headless = comp.Cluster.HeadlessService || comp.WorkloadKind == app.WorkloadKindStatefulSet
					break
				}
			}
		}
		prefix := sanitizeEnvPrefix(targetSvc)
		if link.Alias != "" {
			prefix = sanitizeEnvPrefix(link.Alias)
		}
		if prefix == "" {
			continue
		}
		base := "PODGENTS_SERVICE_" + prefix
		out[base+"_HOST"] = targetSvc
		if namespace != "" {
			out[base+"_FQDN"] = targetSvc + "." + namespace + ".svc.cluster.local"
		}
		out[base+"_PORT"] = strconv.Itoa(targetPort)
		out[base+"_URL"] = "http://" + targetSvc + ":" + strconv.Itoa(targetPort)
		if headless {
			out[base+"_HEADLESS_HOST"] = headlessServiceName(targetSvc, targetSvc)
		}
	}
	return out
}

func sanitizeEnvPrefix(raw string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastUnderscore = false
		case !lastUnderscore && b.Len() > 0:
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}
