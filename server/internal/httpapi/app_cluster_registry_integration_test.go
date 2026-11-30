package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
)

func TestAppClusterStatefulSetAndServiceRegistry(t *testing.T) {
	env := newT14Env(t)
	token, workspaceID, _ := env.bootstrap("cluster-reg")
	fake := newFakeKube(t)
	fake.allowAllRequired()
	clusterID := env.adoptCluster(token, workspaceID, "c1", fake)
	devEnvID := env.createEnvironment(token, workspaceID, "dev", clusterID)
	prodEnvID := env.createEnvironment(token, workspaceID, "prod", clusterID)
	devNS := env.namespaceOf(token, workspaceID, devEnvID)
	prodNS := env.namespaceOf(token, workspaceID, prodEnvID)

	// Create a StatefulSet database app with explicit service_name.
	dbCreated := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name":          "Primary Database",
		"service_name":  "pg-db",
		"workload_kind": "statefulset",
		"source":        "image",
		"service_port":  5432,
		"image":         map[string]any{"reference": "postgres:16"},
	})
	expectStatus(t, dbCreated, http.StatusCreated, "create statefulset db app")
	dbAppID := str(dbCreated.body, "id")
	if str(dbCreated.body, "service_name") != "pg-db" || str(dbCreated.body, "workload_kind") != "statefulset" {
		t.Fatalf("unexpected db app metadata: %s", dbCreated.raw)
	}
	dbVer := env.seedVersion(workspaceID, dbAppID, t14Digest1)

	// Configure and deploy pg-db in dev and prod environments.
	for _, envID := range []string{devEnvID, prodEnvID} {
		expectStatus(t, env.saveConfig(token, workspaceID, dbAppID, envID, map[string]any{
			"origin":         map[string]any{"config_version": 0},
			"app_version_id": dbVer,
			"service_port":   5432,
			"replicas":       2,
			"workload_kind":  "statefulset",
			"cluster": map[string]any{
				"pod_anti_affinity":     "preferred",
				"pod_management_policy": "OrderedReady",
				"min_available":         "1",
			},
			"volumes": []map[string]any{
				{"name": "pgdata", "mount_path": "/var/lib/postgresql/data", "size": "20Gi"},
			},
		}), http.StatusOK, "save db config")
		rel := env.publish(token, workspaceID, dbAppID, map[string]any{
			"environment_id": envID,
			"app_version_id": dbVer,
		})
		expectStatus(t, rel, http.StatusCreated, "publish db app")
		if str(rel.body, "state") != "succeeded" {
			t.Fatalf("db release failed: %s", rel.raw)
		}
	}

	// Verify StatefulSet, headless service, readable alias service, PDB, and NetworkPolicy isolation.
	dbWorkloadName := "podgents-app-" + shortAppID(dbAppID)
	fake.mu.Lock()
	devSts := fake.statefulsets[devNS+"/"+dbWorkloadName]
	prodSts := fake.statefulsets[prodNS+"/"+dbWorkloadName]
	_, hasAlias := fake.services[devNS+"/pg-db"]
	_, hasHeadless := fake.services[devNS+"/pg-db-headless"]
	devNP := fake.networkPolicies[devNS+"/podgents-env-isolation"]
	prodNP := fake.networkPolicies[prodNS+"/podgents-env-isolation"]
	devPDB := fake.pdbs[devNS+"/podgents-pdb-"+dbWorkloadName]
	fake.mu.Unlock()
	if devSts == nil || prodSts == nil {
		t.Fatalf("expected StatefulSets in both dev and prod namespaces")
	}
	if devSts.ServiceName != "pg-db-headless" || len(devSts.VolumeClaimTemplates) != 1 || devSts.Affinity == nil {
		t.Fatalf("unexpected StatefulSet spec: %+v", devSts)
	}
	if !hasAlias || !hasHeadless {
		t.Fatalf("expected readable alias service and headless service (alias=%v headless=%v)", hasAlias, hasHeadless)
	}
	if devNP == nil || prodNP == nil || devPDB == nil {
		t.Fatalf("expected NetworkPolicy in both environments and PDB on dev StatefulSet")
	}

	// Verify StatefulSet Instances, Restart, and Scale work end-to-end.
	instResp := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/apps/"+dbAppID+
		"/environments/"+devEnvID+"/instances", token, nil)
	expectStatus(t, instResp, http.StatusOK, "list statefulset instances")
	if !containsSubstr(string(instResp.raw), dbWorkloadName+"-0") || !containsSubstr(string(instResp.raw), dbWorkloadName+"-1") {
		t.Fatalf("expected statefulset pod names in instances: %s", instResp.raw)
	}
	restartResp := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps/"+dbAppID+
		"/environments/"+devEnvID+"/restart", token, map[string]any{})
	expectStatus(t, restartResp, http.StatusOK, "restart statefulset")
	if str(restartResp.body, "state") != "succeeded" {
		t.Fatalf("statefulset restart failed: %s", restartResp.raw)
	}
	scaleResp := env.request(http.MethodPut, "/api/v1/workspaces/"+workspaceID+"/apps/"+dbAppID+
		"/environments/"+devEnvID+"/replicas", token, map[string]any{"replicas": 3})
	expectStatus(t, scaleResp, http.StatusOK, "scale statefulset")
	if str(scaleResp.body, "state") != "succeeded" {
		t.Fatalf("statefulset scale failed: %s", scaleResp.raw)
	}

	// Create a multi-component cluster app linking to pg-db in dev.
	apiCreated := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name":         "Order Service",
		"service_name": "order-api",
		"source":       "image",
		"service_port": 8080,
		"image":        map[string]any{"reference": "registry.example.dev/pay/order:stable"},
	})
	expectStatus(t, apiCreated, http.StatusCreated, "create order-api app")
	apiAppID := str(apiCreated.body, "id")
	apiVer := env.seedVersion(workspaceID, apiAppID, t14Digest2)

	expectStatus(t, env.saveConfig(token, workspaceID, apiAppID, devEnvID, map[string]any{
		"origin":         map[string]any{"config_version": 0},
		"app_version_id": apiVer,
		"service_port":   8080,
		"replicas":       2,
		"workload_kind":  "deployment",
		"cluster": map[string]any{
			"pod_anti_affinity": "required",
			"headless_service":  true,
			"min_available":     "1",
			"autoscaling": map[string]any{
				"enabled":                true,
				"min_replicas":           2,
				"max_replicas":           5,
				"target_cpu_utilization": 70,
			},
		},
		"components": []map[string]any{
			{
				"name":          "cache",
				"workload_kind": "statefulset",
				"image_ref":     "redis:7",
				"service_port":  6379,
				"replicas":      1,
				"volumes": []map[string]any{
					{"name": "data", "mount_path": "/data", "size": "5Gi"},
				},
			},
			{
				"name":          "worker",
				"workload_kind": "deployment",
				"service_port":  9090,
				"replicas":      1,
			},
		},
		"service_links": []map[string]any{
			{"app_id": dbAppID, "alias": "PRIMARY_DB"},
		},
	}), http.StatusOK, "save multi-component config")

	// Component volumes follow the same immutability rules as the primary workload.
	shrunk := env.saveConfig(token, workspaceID, apiAppID, devEnvID, map[string]any{
		"origin":         map[string]any{"config_version": 1},
		"app_version_id": apiVer,
		"service_port":   8080,
		"replicas":       2,
		"workload_kind":  "deployment",
		"components": []map[string]any{
			{
				"name":          "cache",
				"workload_kind": "statefulset",
				"image_ref":     "redis:7",
				"service_port":  6379,
				"replicas":      1,
				"volumes": []map[string]any{
					{"name": "data", "mount_path": "/data", "size": "1Gi"},
				},
			},
			{"name": "worker", "workload_kind": "deployment", "service_port": 9090, "replicas": 1},
		},
	})
	expectStatus(t, shrunk, http.StatusBadRequest, "reject shrinking component volume")
	if !containsSubstr(string(shrunk.raw), "shrink_not_allowed") {
		t.Fatalf("expected a shrink_not_allowed reason: %s", shrunk.raw)
	}

	apiRel := env.publish(token, workspaceID, apiAppID, map[string]any{
		"environment_id": devEnvID,
		"app_version_id": apiVer,
	})
	expectStatus(t, apiRel, http.StatusCreated, "publish multi-component app")
	if str(apiRel.body, "state") != "succeeded" {
		t.Fatalf("multi-component release failed: %s", apiRel.raw)
	}

	apiWorkloadName := "podgents-app-" + shortAppID(apiAppID)
	fake.mu.Lock()
	apiDep := fake.deployments[devNS+"/"+apiWorkloadName]
	workerDep := fake.deployments[devNS+"/"+apiWorkloadName+"-worker"]
	cacheSts := fake.statefulsets[devNS+"/"+apiWorkloadName+"-cache"]
	apiHPA := fake.hpas[devNS+"/podgents-hpa-"+apiWorkloadName]
	_, hasCacheSvc := fake.services[devNS+"/order-api-cache"]
	_, hasWorkerSvc := fake.services[devNS+"/order-api-worker"]
	fake.mu.Unlock()
	if apiDep == nil || workerDep == nil || cacheSts == nil || apiHPA == nil {
		t.Fatalf("expected primary deployment, worker deployment, cache statefulset, and HPA")
	}
	if !hasCacheSvc || !hasWorkerSvc {
		t.Fatalf("expected readable component services order-api-cache and order-api-worker")
	}
	envText := fmt.Sprintf("%v", apiDep.Env)
	if !containsSubstr(envText, "PODGENTS_SERVICE_PRIMARY_DB_HOST") ||
		!containsSubstr(envText, "pg-db") ||
		!containsSubstr(envText, "PODGENTS_COMPONENT_CACHE_HOST") ||
		!containsSubstr(envText, "order-api-cache") {
		t.Fatalf("expected service link and component discovery env vars, got %s", envText)
	}

	// Verify environment-isolated Native Service Registry endpoints.
	devReg := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/environments/"+devEnvID+"/services", token, nil)
	expectStatus(t, devReg, http.StatusOK, "list dev service registry")
	for _, want := range []string{"pg-db", "order-api", "order-api-cache", "order-api-worker", "namespace_network_policy"} {
		if !containsSubstr(string(devReg.raw), want) {
			t.Fatalf("dev service registry missing %q: %s", want, devReg.raw)
		}
	}

	// A second app must not claim a service name another app already publishes in the same environment.
	collide := env.request(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/apps", token, map[string]any{
		"name":         "Cache Alias",
		"service_name": "order-api-cache",
		"source":       "image",
		"service_port": 8080,
		"image":        map[string]any{"reference": "registry.example.dev/pay/cache-alias:stable"},
	})
	expectStatus(t, collide, http.StatusCreated, "create colliding app")
	collideVer := env.seedVersion(workspaceID, str(collide.body, "id"), t14Digest1)
	conflict := env.saveConfig(token, workspaceID, str(collide.body, "id"), devEnvID, map[string]any{
		"origin":         map[string]any{"config_version": 0},
		"app_version_id": collideVer,
		"service_port":   8080,
		"replicas":       1,
	})
	expectStatus(t, conflict, http.StatusBadRequest, "reject duplicate service name")
	if !containsSubstr(string(conflict.raw), "service_name_conflict") {
		t.Fatalf("expected a service_name_conflict reason: %s", conflict.raw)
	}

	// Renaming an app must not claim a name another app already publishes (for example a headless name).
	rename := env.request(http.MethodPatch, "/api/v1/workspaces/"+workspaceID+"/apps/"+apiAppID, token,
		map[string]any{"service_name": "pg-db-headless"})
	expectStatus(t, rename, http.StatusBadRequest, "reject renamed service name collision")
	if !containsSubstr(string(rename.raw), "service_name_conflict") {
		t.Fatalf("expected a service_name_conflict reason: %s", rename.raw)
	}

	prodReg := env.request(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/environments/"+prodEnvID+"/services", token, nil)
	expectStatus(t, prodReg, http.StatusOK, "list prod service registry")
	if !containsSubstr(string(prodReg.raw), "pg-db") || containsSubstr(string(prodReg.raw), "order-api") {
		t.Fatalf("prod registry must stay isolated to prod services only: %s", prodReg.raw)
	}
}

func containsSubstr(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && findSubstr(haystack, needle))
}

func findSubstr(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
