package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// This file covers the operations and delivery domain commands: support matrix, machines,
// clusters and nodes, infra operations, environments/scopes/targets, ingress and certificates,
// apps/versions/builds/config, releases and operations, and instance logs.
//
// Design constraints:
//   - Each command binds to an existing domain endpoint; no generic HTTP passthrough; the CLI makes no authorization inferences.
//   - `--output json` returns the server object verbatim; lists uniformly use {items,next_cursor,truncated}.
//   - Destructive actions confirm locally first (--yes / --confirm-name); the server still re-checks permissions and preconditions.
//   - Secrets only travel through the secret channels (--secret-stdin/--secret-file/--secret-env), never argv;
//     public trust material such as CAs and certificate chains use `--ca-file`/`--ca-stdin`; private keys still use secret channels.
//   - Long streams are not cut off by the per-request timeout; cancellation/EOF/broken stream/permission/truncation are each distinguishable.

// ---------- Common requests ----------

// record performs one request and outputs a single resource (or an empty response).
func (inv *invocation) record(method, path string, query url.Values, body any) int {
	raw, _, err := inv.call(method, path, query, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

func (inv *invocation) releaseTimeout() time.Duration {
	if inv.flags != nil && inv.flags.Changed("timeout") {
		return inv.timeout()
	}
	return 5 * time.Minute
}

func (inv *invocation) recordWithTimeout(timeout time.Duration, method, path string, query url.Values, body any) int {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	raw, _, err := inv.callWith(ctx, method, path, query, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}

// caInput reads the cluster CA certificate from either `--ca-file` or `--ca-stdin`.
// The CA is public trust material (not a private key), but is still read only from a file or stdin to keep it off the process command line.
func (inv *invocation) caInput() (string, error) {
	stdin := inv.flags.Bool("ca-stdin")
	file := strings.TrimSpace(inv.flags.String("ca-file"))
	switch {
	case stdin && file != "":
		return "", &cli.UsageError{Code: "cli.usage", Reason: "flag_conflict",
			Details: map[string]any{"flags": []string{"--ca-stdin", "--ca-file"}}}
	case stdin:
		data, err := io.ReadAll(io.LimitReader(inv.stdin, 1<<20))
		if err != nil {
			return "", &cli.LocalError{Err: err}
		}
		return string(data), nil
	case file != "":
		data, err := readLocalFile(file)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	return "", nil
}

// requireArg reads a required positional argument.
func (inv *invocation) requireArg(index int, name string) (string, error) {
	return inv.arg(index, name)
}

// terminalOperationStates are the terminal states of an infra operation.
var terminalOperationStates = map[string]bool{
	"succeeded": true, "failed": true, "cancelled": true, "unknown": true,
}

// awaitOperation polls an infra operation until it reaches a terminal state or times out.
// Used only for an explicit `--wait`; "accepted" is not treated as "done": a timeout exits
// as a local failure and keeps the last real state.
func (inv *invocation) awaitOperation(workspaceID, operationID string) (json.RawMessage, error) {
	deadline := time.Now().Add(inv.timeout() * 20)
	last := json.RawMessage(nil)
	for {
		raw, _, err := inv.call(http.MethodGet,
			"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/infra-operations/"+url.PathEscape(operationID),
			nil, nil)
		if err != nil {
			return nil, err
		}
		last = raw
		var operation struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(raw, &operation); err != nil {
			return nil, &cli.LocalError{Err: err}
		}
		if terminalOperationStates[operation.State] {
			return raw, nil
		}
		if time.Now().After(deadline) {
			return last, &cli.LocalError{Err: fmt.Errorf(
				"operation %s still %q after waiting; read it again with `podgents infra-operation get %s`",
				operationID, operation.State, operationID)}
		}
		time.Sleep(2 * time.Second)
	}
}

// operationIDOf extracts the operation ID from a create response ({operation:{id}} or a bare operation).
func operationIDOf(raw json.RawMessage) string {
	var payload struct {
		ID        string `json:"id"`
		Operation struct {
			ID string `json:"id"`
		} `json:"operation"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	if payload.Operation.ID != "" {
		return payload.Operation.ID
	}
	return payload.ID
}

// ---------- Support matrix ----------

func runInfraSupportMatrix(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/infra/support-matrix", nil, nil)
}

// ---------- Clusters ----------

func clusterListSpec(workspaceID string) listSpec {
	return listSpec{
		path:     "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/clusters",
		columns:  []string{"id", "name", "origin", "distribution", "state", "api_server", "kubernetes_version"},
		envelope: false,
	}
}

func runClusterList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(clusterListSpec(workspaceID), nil)
}

func runClusterGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID), nil, nil)
}

func runClusterAdopt(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ca, err := inv.caInput()
	if err != nil {
		return inv.out.Error(err)
	}
	credential, err := inv.readSecret("credential", "cluster credential")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"source":        "adopted",
		"name":          strings.TrimSpace(inv.flags.String("name")),
		"api_server":    strings.TrimSpace(inv.flags.String("api-server")),
		"ca_cert_pem":   ca,
		"credential":    credential,
		"ingress_class": strings.TrimSpace(inv.flags.String("ingress-class")),
	}
	if body["name"] == "" || body["api_server"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name/--api-server"}})
	}
	if ca == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--ca-file/--ca-stdin"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters", nil, body)
}

func runClusterCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"source":      "created",
		"name":        strings.TrimSpace(inv.flags.String("name")),
		"precheck_id": strings.TrimSpace(inv.flags.String("precheck")),
		"api_server":  strings.TrimSpace(inv.flags.String("api-server")),
	}
	if body["name"] == "" || body["precheck_id"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name/--precheck"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters", nil, body)
}

func runClusterPrecheck(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	machines := inv.flags.Strings("machine")
	if len(machines) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--machine"}})
	}
	entries := make([]map[string]any, 0, len(machines))
	for _, value := range machines {
		id, role, ok := strings.Cut(strings.TrimSpace(value), ":")
		if !ok {
			role = "worker"
		}
		entries = append(entries, map[string]any{"machine_id": id, "role": role})
	}
	body := map[string]any{
		"machines":           entries,
		"distribution":       strings.TrimSpace(inv.flags.String("distribution")),
		"kubernetes_version": strings.TrimSpace(inv.flags.String("kubernetes-version")),
		"pod_cidr":           strings.TrimSpace(inv.flags.String("pod-cidr")),
		"service_cidr":       strings.TrimSpace(inv.flags.String("service-cidr")),
		"ingress_class":      strings.TrimSpace(inv.flags.String("ingress-class")),
		"ingress_mode":       strings.TrimSpace(inv.flags.String("ingress-mode")),
		"mirror":             strings.TrimSpace(inv.flags.String("mirror")),
	}
	if inv.flags.Changed("ingress-http-port") {
		body["ingress_http_port"] = inv.flags.Int("ingress-http-port")
	}
	if inv.flags.Changed("ingress-https-port") {
		body["ingress_https_port"] = inv.flags.Int("ingress-https-port")
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/prechecks", nil, body)
}

func runClusterReconcile(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/reconcile",
		nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Bool("wait") {
		return inv.outputRecord(raw)
	}
	operationID := operationIDOf(raw)
	if operationID == "" {
		return inv.outputRecord(raw)
	}
	final, err := inv.awaitOperation(workspaceID, operationID)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(final)
}

func runClusterReconnect(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/connectivity-checks",
		nil, nil)
}

func runClusterRotateCredential(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	credential, err := inv.readSecret("credential", "cluster credential")
	if err != nil {
		return inv.out.Error(err)
	}
	ca, err := inv.caInput()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"credential": credential}
	if ca != "" {
		// Update the CA only when explicitly provided: the platform never trusts a new certificate automatically.
		body["ca_cert_pem"] = ca
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/credential",
		nil, body)
}

func runClusterDetach(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster detach"); err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/detach",
		nil, nil)
}

func runClusterDestroy(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster destroy"); err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	// The server requires --confirm-name to equal the cluster name; validate locally against the cluster details first to avoid a wasted destructive request after a typo.
	name := strings.TrimSpace(inv.flags.String("confirm-name"))
	if name == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.confirmation_required",
			Reason:  "confirmation_required",
			Details: map[string]any{"command": "cluster destroy", "flag": "--confirm-name"}})
	}
	detail, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID), nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	var cluster struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(detail, &cluster); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	if err := inv.requireNameConfirm("cluster destroy", cluster.Name); err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"confirm_name":         name,
		"acknowledge_downtime": inv.flags.Bool("acknowledge-downtime"),
		"target_node_ids":      inv.flags.Strings("node"),
	}
	if !inv.flags.Bool("acknowledge-downtime") {
		return inv.out.Error(&cli.UsageError{Code: "cli.confirmation_required",
			Reason:  "confirmation_required",
			Details: map[string]any{"command": "cluster destroy", "flag": "--acknowledge-downtime"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/destroy",
		nil, body)
}

// ---------- Nodes ----------

func runClusterNodeList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/clusters/" +
			url.PathEscape(clusterID) + "/nodes",
		columns: []string{"id", "name", "role", "state", "machine_id", "ready"},
	}
	return inv.runList(spec, nil)
}

func runClusterNodeJoin(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"machine_id": strings.TrimSpace(inv.flags.String("machine")),
		"role":       strings.TrimSpace(inv.flags.String("role")),
	}
	if body["machine_id"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--machine"}})
	}
	joinToken, err := inv.optionalSecret("join-token")
	if err != nil {
		return inv.out.Error(err)
	}
	if joinToken != "" {
		body["join_token"] = joinToken
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+"/nodes",
		nil, body)
}

func runClusterNodeDrain(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster node drain"); err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	nodeID, err := inv.requireArg(1, "node-id")
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Bool("acknowledge-workloads") {
		return inv.out.Error(&cli.UsageError{Code: "cli.confirmation_required",
			Reason:  "confirmation_required",
			Details: map[string]any{"command": "cluster node drain", "flag": "--acknowledge-workloads"}})
	}
	body := map[string]any{"acknowledge_workloads": true}
	if inv.flags.Changed("timeout") {
		body["timeout_seconds"] = int(inv.timeout().Seconds())
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+
			"/nodes/"+url.PathEscape(nodeID)+"/drain", nil, body)
}

func runClusterNodeRemove(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster node remove"); err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	nodeID, err := inv.requireArg(1, "node-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/clusters/"+url.PathEscape(clusterID)+
			"/nodes/"+url.PathEscape(nodeID)+"/remove", nil, nil)
}

// ---------- Infra operations ----------

func runInfraOperationList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if clusterID := strings.TrimSpace(inv.flags.String("cluster")); clusterID != "" {
		query.Set("cluster_id", clusterID)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/infra-operations",
		columns: []string{"id", "kind", "state", "cluster_id", "stage", "created_at"},
	}
	return inv.runList(spec, query)
}

func runInfraOperationGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	operationID, err := inv.requireArg(0, "operation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/infra-operations/"+url.PathEscape(operationID),
		nil, nil)
}

func runInfraOperationRetry(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	operationID, err := inv.requireArg(0, "operation-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/infra-operations/"+
			url.PathEscape(operationID)+"/retry", nil, nil)
}

// ---------- Environments, scopes, deployment targets ----------

func runEnvironmentList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/environments",
		columns: []string{"id", "name", "description", "version", "created_at"},
	}
	return inv.runList(spec, nil)
}

func runEnvironmentGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments/"+url.PathEscape(environmentID),
		nil, nil)
}

func runEnvironmentCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":        strings.TrimSpace(inv.flags.String("name")),
		"description": strings.TrimSpace(inv.flags.String("description")),
		"clusters":    environmentClusters(inv),
	}
	if body["name"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments", nil, body)
}

func runEnvironmentUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("description") {
		body["description"] = strings.TrimSpace(inv.flags.String("description"))
	}
	if inv.flags.Changed("cluster") {
		body["clusters"] = environmentClusters(inv)
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	return inv.record(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments/"+url.PathEscape(environmentID),
		nil, body)
}

// environmentClusters parses repeated `--cluster id[:namespace]` values; namespace defaults to
// the first 8 characters of the cluster id, matching the server's default when unspecified.
func environmentClusters(inv *invocation) []map[string]any {
	values := inv.flags.Strings("cluster")
	out := make([]map[string]any, 0, len(values))
	for _, value := range values {
		id, namespace, ok := strings.Cut(strings.TrimSpace(value), ":")
		if !ok || strings.TrimSpace(namespace) == "" {
			namespace = ""
		}
		out = append(out, map[string]any{"cluster_id": id, "namespace": namespace})
	}
	return out
}

func runEnvironmentDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("environment delete"); err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments/"+url.PathEscape(environmentID),
		nil, nil)
}

func runEnvironmentAddCluster(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID := strings.TrimSpace(inv.flags.String("cluster"))
	if clusterID == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--cluster"}})
	}
	body := map[string]any{
		"cluster_id": clusterID,
		"namespace":  strings.TrimSpace(inv.flags.String("namespace")),
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments/"+
			url.PathEscape(environmentID)+"/clusters", nil, body)
}

func runEnvironmentRemoveCluster(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("environment remove-cluster"); err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID := strings.TrimSpace(inv.flags.String("cluster"))
	if clusterID == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--cluster"}})
	}
	return inv.record(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/environments/"+
			url.PathEscape(environmentID)+"/clusters/"+url.PathEscape(clusterID), nil, nil)
}

func runEnvironmentScopes(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/environments/" +
			url.PathEscape(environmentID) + "/scopes",
		columns: []string{"id", "app_id", "mode", "version", "updated_at"},
	}
	return inv.runList(spec, nil)
}

func runEnvironmentTargets(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireArg(0, "environment-id")
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/environments/" +
			url.PathEscape(environmentID) + "/deployment-targets",
		columns: []string{"app_id", "cluster_id", "namespace", "state", "config_version", "release_id"},
	}
	return inv.runList(spec, nil)
}

func runAppScopeGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/scope", nil, nil)
}

// runAppScopeSave saves the deployment scope: `--all-clusters` for all clusters in the environment, or an explicit `--cluster` list.
func runAppScopeSave(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	all := inv.flags.Bool("all-clusters")
	clusters := inv.flags.Strings("cluster")
	if all && len(clusters) > 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "flag_conflict",
			Details: map[string]any{"flags": []string{"--all-clusters", "--cluster"}}})
	}
	body := map[string]any{}
	if all {
		body["mode"] = "all"
	} else {
		if len(clusters) == 0 {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
				Details: map[string]any{"flag": "--cluster/--all-clusters"}})
		}
		// The server accepts only all|selected; an explicit cluster list maps to selected, not a made-up explicit.
		body["mode"] = "selected"
		body["cluster_ids"] = clusters
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/scope", nil, body)
}

func (inv *invocation) requireApp() (string, error) {
	appID := strings.TrimSpace(inv.flags.String("app"))
	if appID == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--app"}}
	}
	return appID, nil
}

func (inv *invocation) requireEnv() (string, error) {
	envID := strings.TrimSpace(inv.flags.String("env"))
	if envID == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--env"}}
	}
	return envID, nil
}

func (inv *invocation) requireFlag(name, hint string) (string, error) {
	value := strings.TrimSpace(inv.flags.String(name))
	if value == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": hint}}
	}
	return value, nil
}

// ---------- Ingress and certificates ----------

func runIngressList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if appID := strings.TrimSpace(inv.flags.String("app")); appID != "" {
		query.Set("app_id", appID)
	}
	if envID := strings.TrimSpace(inv.flags.String("env")); envID != "" {
		query.Set("environment_id", envID)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/ingresses",
		columns: []string{"id", "host", "path", "path_type", "app_id", "environment_id", "gateway_state"},
	}
	return inv.runList(spec, query)
}

func runIngressGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ingressID, err := inv.requireArg(0, "ingress-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/ingresses/"+url.PathEscape(ingressID), nil, nil)
}

func ingressBody(inv *invocation) map[string]any {
	body := map[string]any{
		"app_id":         strings.TrimSpace(inv.flags.String("app")),
		"environment_id": strings.TrimSpace(inv.flags.String("env")),
		"host":           strings.TrimSpace(inv.flags.String("host")),
		"path":           strings.TrimSpace(inv.flags.String("path")),
		"path_type":      strings.TrimSpace(inv.flags.String("path-type")),
		"service_port":   inv.flags.Int("service-port"),
		"priority":       inv.flags.Int("priority"),
		"tls":            inv.flags.Bool("tls"),
		"certificate_id": strings.TrimSpace(inv.flags.String("certificate")),
	}
	backend := map[string]any{}
	if name := strings.TrimSpace(inv.flags.String("backend-service")); name != "" {
		backend["service_name"] = name
	}
	if port := inv.flags.Int("backend-port"); port > 0 {
		backend["service_port"] = port
	}
	if len(backend) > 0 {
		body["backend"] = backend
	}
	return body
}

func runIngressCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	body := ingressBody(inv)
	if body["app_id"] == "" || body["environment_id"] == "" || body["host"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--app/--env/--host"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/ingresses", nil, body)
}

func runIngressUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ingressID, err := inv.requireArg(0, "ingress-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := ingressBody(inv)
	for key, value := range body {
		switch typed := value.(type) {
		case string:
			if typed == "" {
				delete(body, key)
			}
		case int:
			if typed == 0 {
				delete(body, key)
			}
		case bool:
			if !inv.flags.Changed(keyFlagName(key)) {
				delete(body, key)
			}
		}
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	return inv.record(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/ingresses/"+url.PathEscape(ingressID), nil, body)
}

// keyFlagName maps a request body field name back to its flag name (only boolean fields need to distinguish unset from false).
func keyFlagName(key string) string {
	return strings.ReplaceAll(key, "_", "-")
}

func runIngressDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("ingress delete"); err != nil {
		return inv.out.Error(err)
	}
	ingressID, err := inv.requireArg(0, "ingress-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/ingresses/"+url.PathEscape(ingressID), nil, nil)
}

func runIngressVerify(inv *invocation) int {
	return inv.ingressAction("verify")
}

func runIngressApply(inv *invocation) int {
	return inv.ingressAction("apply")
}

func (inv *invocation) ingressAction(action string) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ingressID, err := inv.requireArg(0, "ingress-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/ingresses/"+
			url.PathEscape(ingressID)+"/"+action, nil, nil)
}

func runDNSProviderList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/dns-providers",
		columns: []string{"id", "name"},
	}
	return inv.runList(spec, nil)
}

func runDNSCredentialList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/dns-credentials",
		columns: []string{"id", "name", "provider", "bound_certificate_count", "updated_at"},
	}
	return inv.runList(spec, nil)
}

func runDNSCredentialGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	credentialID, err := inv.requireArg(0, "credential-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/dns-credentials/"+
			url.PathEscape(credentialID), nil, nil)
}

// parseDNSCredentialSecret parses a write-only secret payload into provider fields.
// Accepts JSON object, key=value lines, or a raw API token when provider is cloudflare.
func parseDNSCredentialSecret(provider, raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, &cli.UsageError{Code: "cli.usage", Reason: "empty_secret",
			Details: map[string]any{"field": "credentials"}}
	}
	if strings.HasPrefix(trimmed, "{") {
		out := map[string]string{}
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_secret_json",
				Details: map[string]any{"field": "credentials"}}
		}
		return out, nil
	}
	if strings.Contains(trimmed, "=") {
		out := map[string]string{}
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return nil, &cli.UsageError{Code: "cli.usage", Reason: "invalid_secret_format",
					Details: map[string]any{"field": "credentials"}}
			}
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	if strings.EqualFold(strings.TrimSpace(provider), "cloudflare") {
		return map[string]string{"api_token": trimmed}, nil
	}
	return nil, &cli.UsageError{Code: "cli.usage", Reason: "expected_json_or_kv_secret",
		Details: map[string]any{"provider": provider}}
}

func runDNSCredentialCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	provider, err := inv.requireFlag("provider", "--provider")
	if err != nil {
		return inv.out.Error(err)
	}
	rawSecret, err := inv.readSecret("dns-credentials", "DNS provider credentials (JSON or key=value lines)")
	if err != nil {
		return inv.out.Error(err)
	}
	creds, err := parseDNSCredentialSecret(provider, rawSecret)
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":        name,
		"provider":    provider,
		"credentials": creds,
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/dns-credentials", nil, body)
}

func runDNSCredentialUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	credentialID, err := inv.requireArg(0, "credential-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if name := strings.TrimSpace(inv.flags.String("name")); name != "" {
		body["name"] = name
	}
	if rawSecret, err := inv.optionalSecret("dns-credentials"); err != nil {
		return inv.out.Error(err)
	} else if rawSecret != "" {
		// Fetch current provider so raw cloudflare tokens can be accepted during rotation.
		currentRaw, _, getErr := inv.call(http.MethodGet,
			"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/dns-credentials/"+url.PathEscape(credentialID),
			nil, nil)
		if getErr != nil {
			return inv.out.Error(getErr)
		}
		var current struct {
			Provider string `json:"provider"`
		}
		_ = json.Unmarshal(currentRaw, &current)
		creds, parseErr := parseDNSCredentialSecret(current.Provider, rawSecret)
		if parseErr != nil {
			return inv.out.Error(parseErr)
		}
		body["credentials"] = creds
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	return inv.record(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/dns-credentials/"+
			url.PathEscape(credentialID), nil, body)
}

func runDNSCredentialDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("dns-credential delete"); err != nil {
		return inv.out.Error(err)
	}
	credentialID, err := inv.requireArg(0, "credential-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/dns-credentials/"+
			url.PathEscape(credentialID), nil, nil)
}

func runCertificateList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/certificates",
		columns: []string{"id", "name", "source", "state", "renewal_status", "domains", "not_after"},
	}
	return inv.runList(spec, nil)
}

func runCertificateGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	certificateID, err := inv.requireArg(0, "certificate-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+
			url.PathEscape(certificateID), nil, nil)
}

func runCertificateImport(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	certificate, err := inv.readInput("cert-file", "certificate chain")
	if err != nil {
		return inv.out.Error(err)
	}
	// The certificate chain is public material; the private key still uses the secret channel and is never echoed in any output.
	privateKey, err := inv.readSecret("private-key", "certificate private key")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"name":            name,
		"certificate_pem": certificate,
		"private_key_pem": privateKey,
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates", nil, body)
}

func (inv *invocation) awaitCertificate(workspaceID, certificateID string) (json.RawMessage, error) {
	deadline := time.Now().Add(inv.timeout() * 20)
	var last json.RawMessage
	for {
		raw, _, err := inv.call(http.MethodGet,
			"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+url.PathEscape(certificateID),
			nil, nil)
		if err != nil {
			return nil, err
		}
		last = raw
		var cert struct {
			RenewalStatus string `json:"renewal_status"`
		}
		if err := json.Unmarshal(raw, &cert); err != nil {
			return nil, &cli.LocalError{Err: err}
		}
		if cert.RenewalStatus != "issuing" && cert.RenewalStatus != "renewing" {
			return raw, nil
		}
		if time.Now().After(deadline) {
			return last, &cli.LocalError{Err: fmt.Errorf(
				"certificate %s still %q after waiting; inspect with `podgents certificate get %s`",
				certificateID, cert.RenewalStatus, certificateID)}
		}
		time.Sleep(2 * time.Second)
	}
}

func runCertificateIssue(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	dnsCredID, err := inv.requireFlag("dns-credential", "--dns-credential")
	if err != nil {
		return inv.out.Error(err)
	}
	domains := inv.flags.Strings("domain")
	if len(domains) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--domain"}})
	}
	autoRenew := !inv.flags.Bool("no-auto-renew")
	body := map[string]any{
		"name":              name,
		"domains":           domains,
		"dns_credential_id": dnsCredID,
		"auto_renew":        autoRenew,
	}
	if email := strings.TrimSpace(inv.flags.String("email")); email != "" {
		body["acme_email"] = email
	}
	if dir := strings.TrimSpace(inv.flags.String("directory")); dir != "" {
		body["acme_directory"] = dir
	}
	if days := inv.flags.Int("renew-before-days"); days > 0 {
		body["renew_before_days"] = days
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/issue", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.flags.Bool("wait") {
		var created struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &created)
		if created.ID != "" {
			waited, waitErr := inv.awaitCertificate(workspaceID, created.ID)
			if waitErr != nil {
				return inv.out.Error(waitErr)
			}
			raw = waited
		}
	}
	return inv.outputRecord(raw)
}

func runCertificateUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	certificateID, err := inv.requireArg(0, "certificate-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if cred := strings.TrimSpace(inv.flags.String("dns-credential")); cred != "" {
		body["dns_credential_id"] = cred
	}
	if inv.flags.Changed("email") {
		body["acme_email"] = strings.TrimSpace(inv.flags.String("email"))
	}
	if inv.flags.Bool("auto-renew") {
		body["auto_renew"] = true
	} else if inv.flags.Bool("no-auto-renew") {
		body["auto_renew"] = false
	}
	if days := inv.flags.Int("renew-before-days"); days > 0 {
		body["renew_before_days"] = days
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	return inv.record(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+
			url.PathEscape(certificateID), nil, body)
}

func runCertificateRenew(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	certificateID, err := inv.requireArg(0, "certificate-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+
			url.PathEscape(certificateID)+"/renew", nil, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.flags.Bool("wait") {
		waited, waitErr := inv.awaitCertificate(workspaceID, certificateID)
		if waitErr != nil {
			return inv.out.Error(waitErr)
		}
		raw = waited
	}
	return inv.outputRecord(raw)
}

func runCertificateSync(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	certificateID, err := inv.requireArg(0, "certificate-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+
			url.PathEscape(certificateID)+"/sync", nil, nil)
}

func runCertificateDelete(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("certificate delete"); err != nil {
		return inv.out.Error(err)
	}
	certificateID, err := inv.requireArg(0, "certificate-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodDelete,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/certificates/"+
			url.PathEscape(certificateID), nil, nil)
}

// ---------- Apps ----------

func runAppList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps",
		columns: []string{"id", "name", "source", "service_port", "owner_id", "updated_at"},
	}
	// The server has no app-name search: `--q` is an explicitly documented local filter (use with --all for the full set).
	needle := strings.ToLower(strings.TrimSpace(inv.flags.String("q")))
	if needle != "" {
		spec.localFilter = func(item json.RawMessage) bool {
			var record struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(item, &record); err != nil {
				return false
			}
			return strings.Contains(strings.ToLower(record.Name), needle)
		}
	}
	return inv.runList(spec, nil)
}

func runAppGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireArg(0, "app-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID), nil, nil)
}

func runAppCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	source := strings.TrimSpace(inv.flags.String("source"))
	body := map[string]any{
		"name":         strings.TrimSpace(inv.flags.String("name")),
		"description":  strings.TrimSpace(inv.flags.String("description")),
		"owner_id":     strings.TrimSpace(inv.flags.String("owner")),
		"source":       source,
		"service_port": inv.flags.Int("port"),
		"project_ids":  splitList(inv.flags.String("project")),
		"avatar":       strings.TrimSpace(inv.flags.String("avatar")),
	}
	if name := strings.TrimSpace(inv.flags.String("service-name")); name != "" {
		body["service_name"] = name
	}
	if kind := strings.TrimSpace(inv.flags.String("workload")); kind != "" {
		body["workload_kind"] = kind
	}
	if body["name"] == "" || body["source"] == "" {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--name/--source"}})
	}
	switch source {
	case "git":
		if trunk := strings.TrimSpace(inv.flags.String("trunk-branch")); trunk != "" {
			body["trunk_branch"] = trunk
		}
		git := map[string]any{
			"repository":             strings.TrimSpace(inv.flags.String("repository")),
			"branch":                 strings.TrimSpace(inv.flags.String("branch")),
			"commit":                 strings.TrimSpace(inv.flags.String("commit")),
			"dockerfile_path":        strings.TrimSpace(inv.flags.String("dockerfile")),
			"context_dir":            strings.TrimSpace(inv.flags.String("context-dir")),
			"build_command":          strings.TrimSpace(inv.flags.String("build-command")),
			"image_repository":       strings.TrimSpace(inv.flags.String("image-repository")),
			"image_tag":              strings.TrimSpace(inv.flags.String("image-tag")),
			"connection_id":          strings.TrimSpace(inv.flags.String("connection")),
			"registry_connection_id": strings.TrimSpace(inv.flags.String("registry-connection")),
		}
		if args := inv.flags.Strings("build-arg"); len(args) > 0 {
			pairs, err := inv.keyValuePairs("build-arg")
			if err != nil {
				return inv.out.Error(err)
			}
			git["build_args"] = pairs
		}
		body["git"] = git
	case "image":
		body["image"] = map[string]any{
			"reference":     strings.TrimSpace(inv.flags.String("image-ref")),
			"platform":      strings.TrimSpace(inv.flags.String("platform")),
			"connection_id": strings.TrimSpace(inv.flags.String("image-connection")),
		}
	default:
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--source", "allowed": []string{"git", "image"}}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps", nil, body)
}

func runAppUpdate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireArg(0, "app-id")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("name") {
		body["name"] = strings.TrimSpace(inv.flags.String("name"))
	}
	if inv.flags.Changed("description") {
		body["description"] = strings.TrimSpace(inv.flags.String("description"))
	}
	if inv.flags.Changed("owner") {
		body["owner_id"] = strings.TrimSpace(inv.flags.String("owner"))
	}
	if inv.flags.Changed("port") {
		body["service_port"] = inv.flags.Int("port")
	}
	if inv.flags.Changed("service-name") {
		body["service_name"] = strings.TrimSpace(inv.flags.String("service-name"))
	}
	if inv.flags.Changed("workload") {
		body["workload_kind"] = strings.TrimSpace(inv.flags.String("workload"))
	}
	if inv.flags.Changed("trunk-branch") {
		body["trunk_branch"] = strings.TrimSpace(inv.flags.String("trunk-branch"))
	}
	if inv.flags.Changed("project") {
		body["project_ids"] = splitList(inv.flags.String("project"))
	}
	if inv.flags.Changed("avatar") {
		body["avatar"] = strings.TrimSpace(inv.flags.String("avatar"))
	}
	if len(body) == 0 {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "nothing_to_update"})
	}
	return inv.record(http.MethodPatch,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID), nil, body)
}

// ---------- Build target ----------

func runBuildTargetGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/build-target", nil, nil)
}

func runBuildTargetSet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	ids := inv.flags.Strings("machine")
	if ids == nil {
		// An empty list clears the target; the server rejects a missing field.
		ids = []string{}
	}
	body := map[string]any{"machine_ids": ids}
	if strategy := strings.TrimSpace(inv.flags.String("strategy")); strategy != "" {
		body["strategy"] = strings.ReplaceAll(strategy, "-", "_")
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/build-target", nil, body)
}

// ---------- Versions ----------

func runAppVersionList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" +
			url.PathEscape(appID) + "/versions",
		columns: []string{"id", "source", "image_digest", "commit_sha", "build_id", "created_at"},
	}
	return inv.runList(spec, nil)
}

func runAppVersionGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	versionID, err := inv.requireArg(0, "version-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/versions/"+url.PathEscape(versionID), nil, nil)
}

// ---------- Builds ----------

func runAppBuildCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{}
	if inv.flags.Changed("branch") {
		body["branch"] = strings.TrimSpace(inv.flags.String("branch"))
	}
	if inv.flags.Changed("commit") {
		body["commit"] = strings.TrimSpace(inv.flags.String("commit"))
	}
	if inv.flags.Changed("image-ref") {
		body["image_ref"] = strings.TrimSpace(inv.flags.String("image-ref"))
	}
	if inv.flags.Changed("platform") {
		body["platform"] = strings.TrimSpace(inv.flags.String("platform"))
	}
	if args := inv.flags.Strings("build-arg"); len(args) > 0 {
		pairs, err := inv.keyValuePairs("build-arg")
		if err != nil {
			return inv.out.Error(err)
		}
		body["build_args"] = pairs
	}
	if inv.flags.Changed("origin-run") {
		origin := strings.TrimSpace(inv.flags.String("origin-run"))
		if origin == "" {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
				Details: map[string]any{"flag": "--origin-run"}})
		}
		// Explicitly associate the origin run; do not infer by time or inject PODGENTS_RUN_ID by default.
		body["origin_run_id"] = origin
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+"/builds",
		nil, body)
}

func runAppBuildList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" +
			url.PathEscape(appID) + "/builds",
		columns: []string{"id", "kind", "state", "stage", "commit_sha", "origin_run_id", "created_at"},
	}
	var base url.Values
	if originRun := strings.TrimSpace(inv.flags.String("origin-run")); originRun != "" {
		base = url.Values{"origin_run_id": []string{originRun}}
	}
	return inv.runList(spec, base)
}

func runAppBuildGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	buildID, err := inv.requireArg(0, "build-id")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if inv.flags.Changed("log-limit") {
		query.Set("log_limit", strconv.Itoa(inv.flags.Int("log-limit")))
	}
	if inv.flags.Changed("log-before-seq") {
		query.Set("log_before_seq", strconv.Itoa(inv.flags.Int("log-before-seq")))
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/builds/"+url.PathEscape(buildID), query, nil)
}

func runAppBuildRetry(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	buildID, err := inv.requireArg(0, "build-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/builds/"+url.PathEscape(buildID)+"/retry", nil, nil)
}

// runAppBuildLogs reads build logs backwards: the latest page by default; `--before-seq` goes further back.
// Output preserves the server's logs / logs_truncated / log_next_before_seq and never treats a window as complete history.
func runAppBuildLogs(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	buildID, err := inv.requireArg(0, "build-id")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if inv.flags.Changed("limit") {
		query.Set("log_limit", strconv.Itoa(inv.flags.Int("limit")))
	}
	if inv.flags.Changed("before-seq") {
		query.Set("log_before_seq", strconv.Itoa(inv.flags.Int("before-seq")))
	}
	raw, _, err := inv.call(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/builds/"+url.PathEscape(buildID), query, nil)
	if err != nil {
		return inv.out.Error(err)
	}
	if inv.out.Format == "json" {
		inv.out.JSON(raw)
		return inv.out.Truncated(inv.flags.Bool("fail-on-truncated") && buildLogsTruncated(raw))
	}
	var detail struct {
		Logs             []map[string]any `json:"logs"`
		LogsTruncated    bool             `json:"logs_truncated"`
		LogNextBeforeSeq *int64           `json:"log_next_before_seq"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return inv.out.Error(&cli.LocalError{Err: err})
	}
	for _, line := range detail.Logs {
		inv.out.TextLine("%v\t%-5v\t%v", line["seq"], line["level"], line["message"])
	}
	if detail.LogsTruncated {
		next := int64(0)
		if detail.LogNextBeforeSeq != nil {
			next = *detail.LogNextBeforeSeq
		}
		inv.out.TextLine("已截断：还有更早的日志，继续用 --before-seq %d。", next)
	}
	return inv.out.Truncated(inv.flags.Bool("fail-on-truncated") && detail.LogsTruncated)
}

func buildLogsTruncated(raw json.RawMessage) bool {
	var detail struct {
		LogsTruncated bool `json:"logs_truncated"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return false
	}
	return detail.LogsTruncated
}

// ---------- Config ----------

func runAppConfigGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config", nil, nil)
}

// runAppConfigSave saves config: `--file` is the full config JSON (`-` reads stdin).
// Saving only creates a pending version and does not change runtime state; "save and deploy" = save + release create.
func runAppConfigSave(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	payload, err := inv.readInput("file", "config")
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--file", "reason": "invalid_json"}})
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config", nil, body)
}

func runAppConfigSaveAndRestart(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	payload, err := inv.readInput("file", "config")
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(payload), &body); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--file", "reason": "invalid_json"}})
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config/save-and-restart", nil, body)
}

// ---------- Git refs and unified deploys ----------

func runAppGitBranches(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) + "/git/branches",
		columns: []string{"name", "sha", "is_trunk"},
	}
	return inv.runList(spec, nil)
}

func runAppGitCommits(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if branch := strings.TrimSpace(inv.flags.String("branch")); branch != "" {
		query.Set("branch", branch)
	}
	if inv.flags.Changed("limit") {
		query.Set("limit", strconv.Itoa(inv.flags.Int("limit")))
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+"/git/commits", query, nil)
}

func runAppGitCompare(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	head, err := inv.requireFlag("head", "--head")
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{"head": []string{head}}
	if base := strings.TrimSpace(inv.flags.String("base")); base != "" {
		query.Set("base", base)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+"/git/compare", query, nil)
}

func runAppDeployList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if envID := strings.TrimSpace(inv.flags.String("env")); envID != "" {
		query.Set("environment_id", envID)
	}
	spec := listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) + "/deploys",
		columns: []string{"id", "environment_id", "mode", "state", "ref", "commit_message", "created_at"},
	}
	return inv.runList(spec, query)
}

func runAppDeployGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	deployID, err := inv.requireArg(0, "deploy-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/deploys/"+url.PathEscape(deployID), nil, nil)
}

func runAppDeployCreate(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	mode, err := inv.requireFlag("mode", "--mode")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"environment_id": environmentID,
		"mode":           mode,
	}
	if ref := strings.TrimSpace(inv.flags.String("ref")); ref != "" {
		body["ref"] = ref
	}
	if commit := strings.TrimSpace(inv.flags.String("commit")); commit != "" {
		body["commit"] = commit
	}
	if branches := inv.flags.Strings("merge-branch"); len(branches) > 0 {
		body["merge_branches"] = branches
	}
	if tag := strings.TrimSpace(inv.flags.String("image-tag")); tag != "" {
		body["image_tag"] = tag
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+"/deploys", nil, body)
}

func runAppDeployResolve(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	deployID, err := inv.requireArg(0, "deploy-id")
	if err != nil {
		return inv.out.Error(err)
	}
	branch, err := inv.requireFlag("branch", "--branch")
	if err != nil {
		return inv.out.Error(err)
	}
	payload, err := inv.readInput("file", "resolutions")
	if err != nil {
		return inv.out.Error(err)
	}
	var files map[string]string
	if err := json.Unmarshal([]byte(payload), &files); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--file", "reason": "invalid_json"}})
	}
	body := map[string]any{
		"branch": branch,
		"files":  files,
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/deploys/"+url.PathEscape(deployID)+"/resolve", nil, body)
}

func runAppDeployRetry(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	deployID, err := inv.requireArg(0, "deploy-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/deploys/"+url.PathEscape(deployID)+"/retry", nil, map[string]any{})
}

func runAppDeployCancel(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	deployID, err := inv.requireArg(0, "deploy-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/deploys/"+url.PathEscape(deployID)+"/cancel", nil, map[string]any{})
}

func runAppConfigVersions(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) +
			"/environments/" + url.PathEscape(environmentID) + "/config/versions",
		columns: []string{"config_version", "app_version_id", "deploy_intent", "saved_by", "saved_at"},
	}
	return inv.runList(spec, nil)
}

func runAppConfigVersion(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	version, err := inv.requireFlag("version", "--version")
	if err != nil {
		return inv.out.Error(err)
	}
	if _, err := strconv.Atoi(version); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_value",
			Details: map[string]any{"flag": "--version", "reason": "expected_integer"}})
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config/versions/"+url.PathEscape(version),
		nil, nil)
}

func runAppEnvironments(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.runList(listSpec{
		path:    "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) + "/environments",
		columns: []string{"environment_id", "name", "config_version", "last_release_state"},
	}, nil)
}

func runAppConfigDiff(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	from := inv.flags.Int("from")
	to := inv.flags.Int("to")
	if !inv.flags.Changed("from") || !inv.flags.Changed("to") {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "missing_flag",
			Details: map[string]any{"flag": "--from/--to"},
		})
	}
	q := url.Values{
		"from": {strconv.Itoa(from)},
		"to":   {strconv.Itoa(to)},
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config/diff",
		q, nil)
}

func runAppConfigKeys(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config/keys",
		nil, nil)
}

func runAppConfigSync(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	var body map[string]any
	if inv.flags.Changed("file") {
		body, err = readJSONObjectFlag(inv, "file", "config sync JSON")
		if err != nil {
			return inv.out.Error(err)
		}
	} else {
		sourceEnv, err := inv.requireFlag("source-env", "--source-env")
		if err != nil {
			return inv.out.Error(err)
		}
		body = map[string]any{
			"source_environment_id": sourceEnv,
		}
		if inv.flags.Changed("source-version") {
			body["source_config_version"] = inv.flags.Int("source-version")
		}
		if inv.flags.Changed("expected-target-version") {
			body["expected_target_config_version"] = inv.flags.Int("expected-target-version")
		}
		if inv.flags.Changed("sections") {
			body["sections"] = splitList(inv.flags.String("sections"))
		}
		if inv.flags.Bool("dry-run") {
			body["dry_run"] = true
		}
	}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/config/sync",
		nil, body)
}

// ---------- Releases ----------

func runReleaseCreate(inv *invocation) int {
	return inv.releaseCreate(map[string]any{"intent": "deploy"})
}

func runReleaseRollback(inv *invocation) int {
	return inv.releaseCreate(map[string]any{"intent": "rollback"})
}

func (inv *invocation) releaseCreate(extra map[string]any) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"environment_id": environmentID}
	for key, value := range extra {
		body[key] = value
	}
	if releaseID := strings.TrimSpace(inv.flags.String("release")); releaseID != "" {
		body["rollback_of_release_id"] = releaseID
	}
	if versionID := strings.TrimSpace(inv.flags.String("version")); versionID != "" {
		body["app_version_id"] = versionID
	}
	if inv.flags.Changed("config-version") {
		body["app_config_version"] = inv.flags.Int("config-version")
	}
	if choice := strings.TrimSpace(inv.flags.String("replica-choice")); choice != "" {
		body["replica_choice"] = choice
	}
	if inv.flags.Bool("acknowledge-scope-change") {
		body["acknowledge_scope_change"] = true
	}
	if body["intent"] == "rollback" {
		if body["rollback_of_release_id"] == nil || body["rollback_of_release_id"] == "" {
			return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
				Details: map[string]any{"flag": "--release"}})
		}
	} else if body["intent"] == "deploy" {
		// Deploys must also confirm locally: shrinking the scope retires targets.
		if err := inv.requireYes("app release create"); err != nil {
			return inv.out.Error(err)
		}
	}
	return inv.recordWithTimeout(inv.releaseTimeout(), http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+"/releases",
		nil, body)
}

func releaseListSpec(workspaceID, appID string) listSpec {
	return listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) + "/releases",
		columns: []string{"id", "environment_id", "state", "intent", "app_version_id",
			"config_version", "targets_total", "targets_ok", "created_at"},
	}
}

func runReleaseList(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if envID := strings.TrimSpace(inv.flags.String("env")); envID != "" {
		query.Set("environment_id", envID)
	}
	return inv.runList(releaseListSpec(workspaceID, appID), query)
}

func runReleaseGet(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	releaseID, err := inv.requireArg(0, "release-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/releases/"+url.PathEscape(releaseID), nil, nil)
}

func runReleaseRetryFailed(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	releaseID, err := inv.requireArg(0, "release-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.recordWithTimeout(inv.releaseTimeout(), http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/releases/"+url.PathEscape(releaseID)+"/retry-failed", nil, nil)
}

// ---------- Operations ----------

func runAppRestart(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("app restart"); err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"cluster_ids": inv.flags.Strings("cluster")}
	return inv.record(http.MethodPost,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/restart", nil, body)
}

func runAppScale(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("app scale"); err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Changed("replicas") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--replicas"}})
	}
	body := map[string]any{
		"replicas":    inv.flags.Int("replicas"),
		"cluster_ids": inv.flags.Strings("cluster"),
	}
	return inv.record(http.MethodPut,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/replicas", nil, body)
}

func runAppChanges(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	spec := listSpec{
		path: "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) +
			"/environments/" + url.PathEscape(environmentID) + "/changes",
		columns: []string{"id", "kind", "state", "actor_kind", "actor_id", "target", "started_at"},
	}
	return inv.runList(spec, nil)
}

func runAppInstances(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	query := url.Values{}
	if clusterID := strings.TrimSpace(inv.flags.String("cluster")); clusterID != "" {
		query.Set("cluster_id", clusterID)
	}
	if state := strings.TrimSpace(inv.flags.String("state")); state != "" {
		query.Set("state", state)
	}
	if needle := strings.TrimSpace(inv.flags.String("q")); needle != "" {
		query.Set("q", needle)
	}
	return inv.record(http.MethodGet,
		"/api/v1/workspaces/"+url.PathEscape(workspaceID)+"/apps/"+url.PathEscape(appID)+
			"/environments/"+url.PathEscape(environmentID)+"/instances", query, nil)
}

// runAppLogs reads or follows application logs.
// When --pod is passed without unified PG filters (--instance/--level/--from/--to/--limit), it streams directly from the pod;
// otherwise it queries or follows the unified PG log store for the app environment.
func runAppLogs(inv *invocation) int {
	workspaceID, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	appID, err := inv.requireApp()
	if err != nil {
		return inv.out.Error(err)
	}
	environmentID, err := inv.requireEnv()
	if err != nil {
		return inv.out.Error(err)
	}
	pod := strings.TrimSpace(inv.flags.String("pod"))
	useUnified := pod == "" ||
		inv.flags.Changed("instance") ||
		inv.flags.Changed("level") ||
		inv.flags.Changed("from") ||
		inv.flags.Changed("to") ||
		inv.flags.Changed("limit")

	if useUnified {
		query := url.Values{}
		instance := strings.TrimSpace(inv.flags.String("instance"))
		if instance == "" {
			instance = pod
		}
		from := strings.TrimSpace(inv.flags.String("from"))
		if from == "" {
			from = strings.TrimSpace(inv.flags.String("since"))
		}
		for _, pair := range [][2]string{
			{"instance", instance},
			{"container", strings.TrimSpace(inv.flags.String("container"))},
			{"level", strings.TrimSpace(inv.flags.String("level"))},
			{"q", strings.TrimSpace(inv.flags.String("keyword"))},
			{"from", from},
			{"to", strings.TrimSpace(inv.flags.String("to"))},
		} {
			if pair[1] != "" {
				query.Set(pair[0], pair[1])
			}
		}
		if inv.flags.Changed("limit") {
			query.Set("limit", strconv.Itoa(inv.flags.Int("limit")))
		}
		logPath := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) +
			"/environments/" + url.PathEscape(environmentID) + "/logs"
		if !inv.flags.Bool("follow") {
			return inv.record(http.MethodGet, logPath, query, nil)
		}
		query.Set("follow", "true")
		return inv.followLogStream(logPath, query)
	}

	query := url.Values{"pod": []string{pod}}
	for _, pair := range [][2]string{
		{"cluster_id", strings.TrimSpace(inv.flags.String("cluster"))},
		{"container", strings.TrimSpace(inv.flags.String("container"))},
		{"keyword", strings.TrimSpace(inv.flags.String("keyword"))},
		{"since", strings.TrimSpace(inv.flags.String("since"))},
	} {
		if pair[1] != "" {
			query.Set(pair[0], pair[1])
		}
	}
	if inv.flags.Changed("tail") {
		query.Set("tail", strconv.Itoa(inv.flags.Int("tail")))
	}
	podPath := "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/apps/" + url.PathEscape(appID) +
		"/environments/" + url.PathEscape(environmentID) + "/instances/" + url.PathEscape(pod) + "/logs"
	if !inv.flags.Bool("follow") {
		return inv.record(http.MethodGet, podPath, query, nil)
	}
	query.Set("follow", "true")
	return inv.followLogStream(podPath, query)
}

// followLogStream follows an SSE log stream (direct pod or unified PG log store) and outputs NDJSON.
func (inv *invocation) followLogStream(logPath string, query url.Values) int {
	ctx := context.Background()
	if inv.flags.Changed("timeout") {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, inv.timeout())
		defer cancel()
	}
	request := cli.Request{
		Method: http.MethodGet,
		Path:   logPath,
		Query:  query,
		Accept: "text/event-stream",
	}
	response, err := inv.client().WithNoTimeout().DoStream(ctx, request)
	if err != nil {
		return inv.out.Error(err)
	}
	defer func() { _ = response.Body.Close() }()
	reader := bufio.NewReaderSize(response.Body, 64<<10)
	event, data := "", ""
	emit := func(kind string, payload map[string]any) {
		payload["type"] = kind
		encoded, err := json.Marshal(payload)
		if err != nil {
			return
		}
		inv.out.Text("%s\n", string(encoded))
	}
	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" {
			switch {
			case strings.HasPrefix(trimmed, "event:"):
				event = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
			case strings.HasPrefix(trimmed, "data:"):
				data = strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			}
		}
		if trimmed := strings.TrimRight(line, "\r\n"); trimmed == "" && data != "" {
			var payload map[string]any
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				payload = map[string]any{"raw": data}
			}
			switch event {
			case "line", "entry":
				emit(event, payload)
			case "error":
				// Explicit server error frame: emit the reason code and retryable flag verbatim and pick the exit
				// code by error class; do not conflate it with normal completion or swallow it as success.
				emit("error", payload)
				reason, _ := payload["reason"].(string)
				code, _ := payload["code"].(string)
				fmt.Fprintf(inv.stderr, "podgents: log stream error (reason=%s code=%s)\n", reason, code)
				return exitCodeForLogStreamError(code)
			case "eof":
				// Explicit server end: emit ended, then stop reading immediately.
				emit("ended", payload)
				return cli.ExitOK
			default:
				emit("event", payload)
			}
			event, data = "", ""
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				// Disconnected without an eof frame: emitted records are still valid but the stream is incomplete; exit as a local failure.
				fmt.Fprintf(inv.stderr, "podgents: log stream closed before eof\n")
				return cli.ExitLocal
			}
			if errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
				return cli.ExitLocal
			}
			fmt.Fprintf(inv.stderr, "podgents: %v\n", readErr)
			return cli.ExitLocal
		}
	}
}

// exitCodeForLogStreamError maps server log-stream error-frame codes to stable exit codes.
// timeout/broken/canceled/unavailable are stream interruptions (local failure); permission and
// not-found keep their own categories rather than collapsing into one code.
func exitCodeForLogStreamError(code string) int {
	switch code {
	case "forbidden", "unauthorized", "session_expired", "app_not_authorized":
		return cli.ExitRejected
	case "not_found":
		return cli.ExitMissing
	case "conflict", "precondition_failed":
		return cli.ExitConflict
	case "internal_error":
		return cli.ExitRemote
	default:
		// timeout / unavailable / broken / canceled: stream interruptions are treated as local failures.
		return cli.ExitLocal
	}
}
