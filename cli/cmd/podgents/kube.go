package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/podgents/podgents/cli/internal/cli"
)

// Kubernetes workbench CLI commands scoped to a cluster (`podgents cluster k8s ...`).

func clusterK8sPath(workspaceID, clusterID, suffix string) string {
	return "/api/v1/workspaces/" + url.PathEscape(workspaceID) + "/clusters/" + url.PathEscape(clusterID) + "/k8s" + suffix
}

func runClusterK8sSummary(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, clusterK8sPath(ws, clusterID, "/summary"), nil, nil)
}

func runClusterK8sList(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	kind, err := inv.requireFlag("kind", "--kind")
	if err != nil {
		return inv.out.Error(err)
	}
	q := url.Values{}
	for flag, param := range map[string]string{
		"namespace":      "namespace",
		"label-selector": "label_selector",
		"field-selector": "field_selector",
	} {
		if v := strings.TrimSpace(inv.flags.String(flag)); v != "" {
			q.Set(param, v)
		}
	}
	return inv.runList(listSpec{
		path:     clusterK8sPath(ws, clusterID, "/resources/"+url.PathEscape(kind)),
		envelope: true,
		columns:  []string{"kind", "namespace", "name", "status", "age"},
	}, q)
}

func runClusterK8sGet(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	q, err := kubeResourceQuery(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodGet, clusterK8sPath(ws, clusterID, "/resource"), q, nil)
}

func runClusterK8sUpdate(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	kind, err := inv.requireFlag("kind", "--kind")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	yamlText, err := inv.readInput("yaml-file", "Kubernetes resource YAML")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{
		"kind": kind,
		"name": name,
		"yaml": yamlText,
	}
	if ns := strings.TrimSpace(inv.flags.String("namespace")); ns != "" {
		body["namespace"] = ns
	}
	return inv.record(http.MethodPut, clusterK8sPath(ws, clusterID, "/resource"), nil, body)
}

func runClusterK8sDelete(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	q, err := kubeResourceQuery(inv)
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster k8s delete"); err != nil {
		return inv.out.Error(err)
	}
	if _, _, err := inv.call(http.MethodDelete, clusterK8sPath(ws, clusterID, "/resource"), q, nil); err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(nil)
}

func runClusterK8sApply(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	yamlText, err := inv.readInput("yaml-file", "Kubernetes manifests YAML")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster k8s apply"); err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"yaml": yamlText}
	if ns := strings.TrimSpace(inv.flags.String("namespace")); ns != "" {
		body["default_namespace"] = ns
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/apply"), nil, body)
}

func runClusterK8sScale(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	kind, err := inv.requireFlag("kind", "--kind")
	if err != nil {
		return inv.out.Error(err)
	}
	ns, err := inv.requireFlag("namespace", "--namespace")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	if !inv.flags.Changed("replicas") {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "missing_flag",
			Details: map[string]any{"flag": "--replicas"}})
	}
	if err := inv.requireYes("cluster k8s scale"); err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/workloads/scale"), nil, map[string]any{
		"kind":      kind,
		"namespace": ns,
		"name":      name,
		"replicas":  inv.flags.Int("replicas"),
	})
}

func runClusterK8sRestart(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	kind, err := inv.requireFlag("kind", "--kind")
	if err != nil {
		return inv.out.Error(err)
	}
	ns, err := inv.requireFlag("namespace", "--namespace")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	if err := inv.requireYes("cluster k8s restart"); err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/workloads/restart"), nil, map[string]any{
		"kind":      kind,
		"namespace": ns,
		"name":      name,
	})
}

func runClusterK8sCordon(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	nodeName, err := inv.requireFlag("node", "--node")
	if err != nil {
		return inv.out.Error(err)
	}
	cordon := inv.flags.Bool("unschedulable")
	uncordon := inv.flags.Bool("schedulable")
	if cordon == uncordon {
		return inv.out.Error(&cli.UsageError{
			Code:    "cli.usage",
			Reason:  "flag_conflict",
			Details: map[string]any{"flags": []string{"--unschedulable", "--schedulable"}},
		})
	}
	if err := inv.requireYes("cluster k8s cordon"); err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/nodes/cordon"), nil, map[string]any{
		"node_name":     nodeName,
		"unschedulable": cordon,
	})
}

func runClusterK8sCreateNamespace(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	body := map[string]any{"name": name}
	if labels, err := inv.keyValuePairs("label"); err != nil {
		return inv.out.Error(err)
	} else if labels != nil {
		body["labels"] = labels
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/namespaces"), nil, body)
}

func runClusterK8sTriggerCronJob(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
	if err != nil {
		return inv.out.Error(err)
	}
	ns, err := inv.requireFlag("namespace", "--namespace")
	if err != nil {
		return inv.out.Error(err)
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.record(http.MethodPost, clusterK8sPath(ws, clusterID, "/cronjobs/trigger"), nil, map[string]any{
		"namespace": ns,
		"name":      name,
	})
}

func runClusterK8sPodLogs(inv *invocation) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	clusterID, err := inv.requireArg(0, "cluster-id")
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
	path := clusterK8sPath(ws, clusterID, "/pods/"+url.PathEscape(ns)+"/"+url.PathEscape(pod)+"/logs")
	if !inv.flags.Bool("follow") {
		return inv.record(http.MethodGet, path, q, nil)
	}
	q.Set("follow", "true")
	return inv.followLogStream(path, q)
}

func kubeResourceQuery(inv *invocation) (url.Values, error) {
	kind, err := inv.requireFlag("kind", "--kind")
	if err != nil {
		return nil, err
	}
	name, err := inv.requireFlag("name", "--name")
	if err != nil {
		return nil, err
	}
	q := url.Values{
		"kind": {kind},
		"name": {name},
	}
	if ns := strings.TrimSpace(inv.flags.String("namespace")); ns != "" {
		q.Set("namespace", ns)
	}
	return q, nil
}
