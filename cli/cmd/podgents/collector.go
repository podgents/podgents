package main

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/podgents/podgents/cli/internal/cli"
)

func runMachineCollectorGet(inv *invocation) int {
	return runMachineCollector(inv, http.MethodGet, nil)
}

func runMachineCollectorSet(inv *invocation) int {
	raw, err := inv.readInput("config-file", "collector settings")
	if err != nil {
		return inv.out.Error(err)
	}
	var body json.RawMessage
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		return inv.out.Error(&cli.UsageError{Code: "cli.usage", Reason: "invalid_collector_config"})
	}
	return runMachineCollector(inv, http.MethodPut, body)
}

func runMachineCollector(inv *invocation, method string, body any) int {
	ws, err := inv.ws()
	if err != nil {
		return inv.out.Error(err)
	}
	id, err := inv.arg(0, "machine-id")
	if err != nil {
		return inv.out.Error(err)
	}
	raw, _, err := inv.call(method, "/api/v1/workspaces/"+url.PathEscape(ws)+"/machines/"+url.PathEscape(id)+"/collector", nil, body)
	if err != nil {
		return inv.out.Error(err)
	}
	return inv.outputRecord(raw)
}
