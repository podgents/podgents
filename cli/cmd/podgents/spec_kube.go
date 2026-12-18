package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func kubeCommands() []command {
	const base = "/api/v1/workspaces/{ws}/clusters/{0}/k8s"
	resParams := []param{pFlag(fReq("kind", "resource kind")), pFlag(fStr("namespace", "resource namespace")), pFlag(fReq("name", "resource name"))}
	resQuery := func(inv *invocation) (url.Values, error) {
		kind, err := inv.requireFlag("kind", "--kind")
		if err != nil {
			return nil, err
		}
		name, err := inv.requireFlag("name", "--name")
		if err != nil {
			return nil, err
		}
		q := url.Values{"kind": {kind}, "name": {name}}
		if ns := strings.TrimSpace(inv.flags.String("namespace")); ns != "" {
			q.Set("namespace", ns)
		}
		return q, nil
	}
	return []command{
		cmdGet("cluster k8s summary", "show Kubernetes workbench summary for a cluster", v1.PermInfraRead, base+"/summary", "cluster-id"),
		cmdList("cluster k8s list", "list Kubernetes resources in a cluster", v1.PermInfraRead, base+"/resources/{flag:kind}", true, "name namespace created_at", "cluster-id",
			pFlag(fReq("kind", "resource kind (e.g. pods, deployments, services, nodes)")),
			qStr("namespace", "", "filter by namespace"), qStr("label-selector", "", "Kubernetes label selector"), qStr("field-selector", "", "Kubernetes field selector")),
		cmdGet("cluster k8s get", "show one Kubernetes resource manifest", v1.PermInfraRead, base+"/resource", "cluster-id", resParams...).buildQuery(resQuery),
		cmdAct("cluster k8s update", "update one Kubernetes resource from YAML", v1.PermNodeManage, http.MethodPut, base+"/resource", "cluster-id",
			bStrReq("kind", "", "resource kind"), bStr("namespace", "", "resource namespace"), bStrReq("name", "", "resource name"),
			bFileText("yaml-file", "yaml", "YAML file (- for stdin)", "Kubernetes resource YAML", true, false)).scope("secrets").secret(),
		cmdAct("cluster k8s delete", "delete one Kubernetes resource", v1.PermNodeManage, http.MethodDelete, base+"/resource", "cluster-id", resParams...).
			scope("destructive").out("none").confirmYes().nilRecord().buildQuery(resQuery),
		cmdAct("cluster k8s apply", "apply one or more Kubernetes YAML manifests", v1.PermNodeManage, http.MethodPost, base+"/apply", "cluster-id",
			bFileText("yaml-file", "yaml", "YAML manifests file (- for stdin)", "Kubernetes manifests YAML", true, false),
			bStr("namespace", "default_namespace", "default namespace")).scope("destructive").confirmYes().secret(),
		cmdAct("cluster k8s scale", "scale a Kubernetes Deployment or StatefulSet", v1.PermNodeManage, http.MethodPost, base+"/workloads/scale", "cluster-id",
			bStrReq("kind", "", "Deployment or StatefulSet"), bStrReq("namespace", "", "workload namespace"),
			bStrReq("name", "", "workload name"), bIntReq("replicas", "", "target replica count")).scope("destructive").confirmYes(),
		cmdAct("cluster k8s restart", "trigger a rolling restart on a Kubernetes workload", v1.PermNodeManage, http.MethodPost, base+"/workloads/restart", "cluster-id",
			bStrReq("kind", "", "Deployment, StatefulSet or DaemonSet"), bStrReq("namespace", "", "workload namespace"),
			bStrReq("name", "", "workload name")).scope("destructive").confirmYes(),
		cmdAct("cluster k8s cordon", "cordon or uncordon a Kubernetes node", v1.PermNodeManage, http.MethodPost, base+"/nodes/cordon", "cluster-id",
			bStrReq("node", "node_name", "Kubernetes node name"),
			bToggleReq("unschedulable", "schedulable", "unschedulable", "mark node unschedulable (cordon)", "mark node schedulable (uncordon)")).scope("destructive").confirmYes(),
		cmdAct("cluster k8s create-namespace", "create a Kubernetes namespace", v1.PermNodeManage, http.MethodPost, base+"/namespaces", "cluster-id",
			bStrReq("name", "", "namespace name"), bKV("label", "labels", "repeatable key=value namespace label")),
		cmdAct("cluster k8s trigger-cronjob", "manually trigger a Kubernetes CronJob", v1.PermNodeManage, http.MethodPost, base+"/cronjobs/trigger", "cluster-id",
			bStrReq("namespace", "", "CronJob namespace"), bStrReq("name", "", "CronJob name")),
		cmdCustom("cluster k8s pod-logs", "read or follow Kubernetes pod logs", v1.PermNodeManage, "read", "stream", 1, runClusterK8sPodLogs,
			fReq("namespace", "pod namespace"), fReq("pod", "pod name"), fStr("container", "container name"),
			fInt("tail", "lines to tail (default 200)"), fBool("previous", "read previous terminated container logs"),
			fBool("no-timestamps", "omit log timestamps"), fBool("follow", "stream live log lines")),
	}
}

func runClusterK8sPodLogs(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.arg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	ns, err := inv.requireFlag("namespace", "--namespace")
	if err != nil {
		return inv.out.Error(err)
	}
	pod, err := inv.requireFlag("pod", "--pod")
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	if c := strings.TrimSpace(inv.flags.String("container")); c != "" {
		q.Set("container", c)
	}
	if tail := inv.flags.Int("tail"); tail > 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	if inv.flags.Bool("previous") {
		q.Set("previous", "true")
	}
	if inv.flags.Bool("no-timestamps") {
		q.Set("timestamps", "false")
	}
	path := "/api/v1/workspaces/" + url.PathEscape(ws) + "/clusters/" + url.PathEscape(clusterID) +
		"/k8s/pods/" + url.PathEscape(ns) + "/" + url.PathEscape(pod) + "/logs"
	if !inv.flags.Bool("follow") {
		return inv.record(http.MethodGet, path, q, nil)
	}
	q.Set("follow", "true")
	return inv.followLogStream(path, q)
}
