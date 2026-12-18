package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func infraClusterCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	cmds := []command{
		cmdGet("infra support-matrix", "show the real support matrix", v1.PermInfraRead, wsBase+"/infra/support-matrix", ""),
		cmdList("cluster list", "list clusters (including detached and destroyed)", v1.PermInfraRead, wsBase+"/clusters", false,
			"id name origin distribution state api_server kubernetes_version", ""),
		cmdGet("cluster get", "show one cluster", v1.PermInfraRead, wsBase+"/clusters/{0}", "cluster-id"),
		cmdAct("cluster adopt", "adopt an existing cluster (CA and credential are read from files/stdin)", v1.PermClusterAdopt, http.MethodPost, wsBase+"/clusters", "",
			pFlag(fReq("name", "cluster name")), pFlag(fReq("api-server", "control plane url")),
			pFlag(fStr("ca-file", "cluster CA certificate (PEM) file")), pFlag(fBool("ca-stdin", "read the cluster CA certificate from stdin")),
			pFlag(fStr("ingress-class", "ingress class (default: nginx)"))).scope("secrets").secret().buildBody(buildClusterAdoptBody),
		cmdAct("cluster create", "create a cluster from a passed precheck", v1.PermClusterCreate, http.MethodPost, wsBase+"/clusters", "",
			bParam(fReq("name", "cluster name"), fieldSpec{flag: "name"}),
			bParam(fReq("precheck", "precheck operation id"), fieldSpec{flag: "precheck", key: "precheck_id"}),
			bStr("api-server", "", "address the control plane should use")).reqFlags("name/precheck").staticBody(map[string]any{"source": "created", "api_server": ""}),
		cmdAct("cluster precheck", "precheck machines before creating a cluster", v1.PermClusterCreate, http.MethodPost, wsBase+"/clusters/prechecks", "",
			pRep(fStr("machine", "repeatable machine id[:role]")), pFlag(fStr("distribution", "cluster distribution (k3s or rke2)")),
			pFlag(fStr("kubernetes-version", "target kubernetes version")), pFlag(fStr("pod-cidr", "pod CIDR")), pFlag(fStr("service-cidr", "service CIDR")),
			pFlag(fStr("ingress-class", "ingress class")), pFlag(fStr("ingress-mode", "ingress exposure: exclusive (80/443), shared (NodePort) or external")),
			pFlag(fInt("ingress-http-port", "HTTP NodePort for shared ingress mode (default 30080)")),
			pFlag(fInt("ingress-https-port", "HTTPS NodePort for shared ingress mode (default 30443)")),
			pFlag(fStr("mirror", "install script mirror (cn)"))).buildBody(buildClusterPrecheckBody),
		cmdAct("cluster reconcile", "re-apply platform capabilities on a created cluster", v1.PermClusterAdopt, http.MethodPost, wsBase+"/clusters/{0}/reconcile", "cluster-id",
			pFlag(fBool("wait", "poll the operation until it finishes"))).after(func(inv *invocation, ws string, raw json.RawMessage) (json.RawMessage, error) {
			if !inv.flags.Bool("wait") {
				return raw, nil
			}
			var p struct {
				ID        string `json:"id"`
				Operation struct {
					ID string `json:"id"`
				} `json:"operation"`
			}
			if json.Unmarshal(raw, &p) != nil {
				return raw, nil
			}
			opID := nonEmpty(p.Operation.ID, p.ID)
			if opID == "" {
				return raw, nil
			}
			return inv.awaitPoll("/api/v1/workspaces/"+url.PathEscape(ws)+"/infra-operations/"+url.PathEscape(opID),
				func(r json.RawMessage) (bool, string, error) {
					var op struct {
						State string `json:"state"`
					}
					err := json.Unmarshal(r, &op)
					return terminalOperationStates[op.State], op.State, err
				}, "operation "+opID+" still %q after waiting; read it again with `podgents infra-operation get "+opID+"`")
		}),
		cmdAct("cluster reconnect", "re-authenticate and refresh connectivity", v1.PermClusterAdopt, http.MethodPost, wsBase+"/clusters/{0}/connectivity-checks", "cluster-id"),
		cmdAct("cluster rotate-credential", "verify then atomically replace the cluster credential", v1.PermClusterAdopt, http.MethodPut, wsBase+"/clusters/{0}/credential", "cluster-id",
			pFlag(fStr("ca-file", "new cluster CA certificate (PEM) file")), pFlag(fBool("ca-stdin", "read the new CA certificate from stdin"))).
			scope("secrets").secret().buildBody(buildClusterRotateCredentialBody),
		cmdAct("cluster detach", "detach a cluster without destroying it", v1.PermClusterDetach, http.MethodPost, wsBase+"/clusters/{0}/detach", "cluster-id").scope("destructive").confirmYes(),
		cmdAct("cluster destroy", "destroy a created cluster (name + downtime confirmation)", v1.PermClusterDestroy, http.MethodPost, wsBase+"/clusters/{0}/destroy", "cluster-id",
			pFlag(fReq("confirm-name", "must equal the cluster name")), pFlag(fBool("acknowledge-downtime", "confirm the downtime impact")),
			pRep(fStr("node", "repeatable target node id"))).scope("destructive").confirmYes().buildBody(buildClusterDestroyBody),
		cmdList("cluster node list", "list cluster nodes", v1.PermInfraRead, wsBase+"/clusters/{0}/nodes", false, "id name role state machine_id ready", "cluster-id"),
		cmdAct("cluster node join", "join a machine to the cluster", v1.PermNodeManage, http.MethodPost, wsBase+"/clusters/{0}/nodes", "cluster-id",
			bParam(fReq("machine", "machine id"), fieldSpec{flag: "machine", key: "machine_id"}),
			bParam(fReq("role", "control_plane or worker"), fieldSpec{flag: "role"})).
			scope("secrets").secret().reqFlags("machine").staticBody(map[string]any{"role": ""}).extraBody(fieldSpec{key: "join_token", kind: fkSecretOpt, label: "join-token"}),
		cmdAct("cluster node drain", "drain a node (workload impact acknowledged)", v1.PermNodeManage, http.MethodPost, wsBase+"/clusters/{0}/nodes/{1}/drain", "cluster-id node-id",
			pFlag(fBool("acknowledge-workloads", "confirm the workload impact")), pFlag(fDur("timeout", "drain timeout (default 5m)"))).
			scope("destructive").confirmYes().buildBody(buildClusterNodeDrainBody),
		cmdAct("cluster node remove", "remove a drained node from the cluster", v1.PermNodeManage, http.MethodPost, wsBase+"/clusters/{0}/nodes/{1}/remove", "cluster-id node-id").
			scope("destructive").confirmYes(),
	}
	cmds = append(cmds, kubeCommands()...)
	return append(cmds,
		cmdList("infra-operation list", "list infrastructure operations", v1.PermInfraRead, wsBase+"/infra-operations", false,
			"id kind state cluster_id stage created_at", "", qStr("cluster", "cluster_id", "filter by cluster id")),
		cmdGet("infra-operation get", "show one infrastructure operation", v1.PermInfraRead, wsBase+"/infra-operations/{0}", "operation-id"),
		cmdAct("infra-operation retry", "retry a failed infrastructure operation", v1.PermNodeManage, http.MethodPost, wsBase+"/infra-operations/{0}/retry", "operation-id"),
	)
}

var terminalOperationStates = map[string]bool{"succeeded": true, "failed": true, "cancelled": true, "unknown": true}

func (inv *invocation) caInput() (string, error) {
	stdin, file := inv.flags.Bool("ca-stdin"), strings.TrimSpace(inv.flags.String("ca-file"))
	switch {
	case stdin && file != "":
		return "", usageErr("flag_conflict", map[string]any{"flags": []string{"--ca-stdin", "--ca-file"}})
	case stdin:
		data, err := io.ReadAll(io.LimitReader(inv.stdin, 1<<20))
		if err != nil {
			return "", &cli.LocalError{Err: err}
		}
		return string(data), nil
	case file != "":
		data, err := readLocalFile(file)
		return string(data), err
	}
	return "", nil
}

func buildClusterAdoptBody(inv *invocation, _ string) (any, error) {
	ca, err := inv.caInput()
	if err != nil {
		return nil, err
	}
	credential, err := inv.readSecret("credential", "cluster credential")
	if err != nil {
		return nil, err
	}
	name, apiServer := strings.TrimSpace(inv.flags.String("name")), strings.TrimSpace(inv.flags.String("api-server"))
	if name == "" || apiServer == "" {
		return nil, missingFlagErr("--name/--api-server")
	}
	if ca == "" {
		return nil, missingFlagErr("--ca-file/--ca-stdin")
	}
	return map[string]any{
		"source": "adopted", "name": name, "api_server": apiServer,
		"ca_cert_pem": ca, "credential": credential, "ingress_class": strings.TrimSpace(inv.flags.String("ingress-class")),
	}, nil
}

func buildClusterPrecheckBody(inv *invocation, _ string) (any, error) {
	machines := inv.flags.Strings("machine")
	if len(machines) == 0 {
		return nil, missingFlagErr("--machine")
	}
	entries := make([]map[string]any, 0, len(machines))
	for _, value := range machines {
		id, role, ok := strings.Cut(strings.TrimSpace(value), ":")
		if !ok {
			role = "worker"
		}
		entries = append(entries, map[string]any{"machine_id": id, "role": role})
	}
	body := map[string]any{"machines": entries}
	for _, k := range []string{"distribution", "kubernetes-version", "pod-cidr", "service-cidr", "ingress-class", "ingress-mode", "mirror"} {
		body[strings.ReplaceAll(k, "-", "_")] = strings.TrimSpace(inv.flags.String(k))
	}
	_ = inv.applyBodySpecs(body, fieldSpec{flag: "ingress-http-port", kind: fkInt, changed: true}, fieldSpec{flag: "ingress-https-port", kind: fkInt, changed: true})
	return body, nil
}

func buildClusterRotateCredentialBody(inv *invocation, _ string) (any, error) {
	credential, err := inv.readSecret("credential", "cluster credential")
	if err != nil {
		return nil, err
	}
	ca, err := inv.caInput()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"credential": credential}
	if ca != "" {
		body["ca_cert_pem"] = ca
	}
	return body, nil
}

func buildClusterDestroyBody(inv *invocation, ws string) (any, error) {
	name := strings.TrimSpace(inv.flags.String("confirm-name"))
	if name == "" {
		return nil, &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": "cluster destroy", "flag": "--confirm-name"}}
	}
	detail, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/clusters/"+url.PathEscape(strings.TrimSpace(inv.args[0])), nil, nil)
	if err != nil {
		return nil, err
	}
	var cluster struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(detail, &cluster); err != nil {
		return nil, &cli.LocalError{Err: err}
	}
	if err := inv.requireNameConfirm("cluster destroy", cluster.Name); err != nil {
		return nil, err
	}
	if !inv.flags.Bool("acknowledge-downtime") {
		return nil, &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": "cluster destroy", "flag": "--acknowledge-downtime"}}
	}
	return map[string]any{"confirm_name": name, "acknowledge_downtime": true, "target_node_ids": inv.flags.Strings("node")}, nil
}

func buildClusterNodeDrainBody(inv *invocation, _ string) (any, error) {
	if !inv.flags.Bool("acknowledge-workloads") {
		return nil, &cli.UsageError{Code: "cli.confirmation_required", Reason: "confirmation_required", Details: map[string]any{"command": "cluster node drain", "flag": "--acknowledge-workloads"}}
	}
	body := map[string]any{"acknowledge_workloads": true}
	if inv.flags.Changed("timeout") {
		body["timeout_seconds"] = int(inv.timeout().Seconds())
	}
	return body, nil
}
