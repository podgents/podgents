package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func infraEnvCommands() []command {
	const wsBase = "/api/v1/workspaces/{ws}"
	ingParams := func(create bool) []param {
		s := func(name, key, sum string) param {
			if create {
				return bParam(fReq(name, sum), fieldSpec{flag: name, key: key})
			}
			return bStr(name, key, sum)
		}
		return []param{
			s("app", "app_id", "application id"), s("env", "environment_id", "environment id"), s("host", "", "host name"),
			bStr("path", "", "path (default /)"), bStr("path-type", "", "prefix or exact"),
			bIntPos("service-port", "", "service port"), bIntPos("priority", "", "route priority"),
			bBoolCh("tls", "", "terminate TLS"), bStr("certificate", "certificate_id", "certificate id"),
			pFlag(fStr("backend-service", "backend service name")), pFlag(fInt("backend-port", "backend service port")),
		}
	}
	postIngBackend := func(inv *invocation, _ string, body map[string]any) error {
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
		return nil
	}
	awaitCert := func(inv *invocation, ws, certID string) (json.RawMessage, error) {
		return inv.awaitPoll("/api/v1/workspaces/"+url.PathEscape(ws)+"/certificates/"+url.PathEscape(certID),
			func(raw json.RawMessage) (bool, string, error) {
				var cert struct {
					RenewalStatus string `json:"renewal_status"`
				}
				err := json.Unmarshal(raw, &cert)
				return cert.RenewalStatus != "issuing" && cert.RenewalStatus != "renewing", cert.RenewalStatus, err
			}, "certificate "+certID+" still %q after waiting; inspect with `podgents certificate get "+certID+"`")
	}
	return []command{
		cmdList("environment list", "list environments", v1.PermInfraRead, wsBase+"/environments", false, "id name description version created_at", ""),
		cmdGet("environment get", "show one environment with cluster mappings", v1.PermInfraRead, wsBase+"/environments/{0}", "environment-id"),
		cmdAct("environment create", "create an environment", v1.PermEnvManage, http.MethodPost, wsBase+"/environments", "",
			bParam(fReq("name", "environment name"), fieldSpec{flag: "name"}), bStr("description", "", "description"),
			pRep(fStr("cluster", "repeatable cluster id[:namespace]"))).reqFlags("name").
			staticBody(map[string]any{"description": ""}).
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				body["clusters"] = environmentClusters(inv)
				return nil
			}),
		cmdAct("environment update", "update name, description or cluster mappings", v1.PermEnvManage, http.MethodPatch, wsBase+"/environments/{0}", "environment-id",
			bStrCh("name", "", "environment name"), bStrCh("description", "", "description"),
			pRep(fStr("cluster", "repeatable cluster id[:namespace]; replaces the mapping"))).
			postBody(func(inv *invocation, _ string, body map[string]any) error {
				if inv.flags.Changed("cluster") {
					body["clusters"] = environmentClusters(inv)
				}
				return nil
			}).requireAny(),
		cmdAct("environment delete", "delete an environment", v1.PermEnvManage, http.MethodDelete, wsBase+"/environments/{0}", "environment-id").scope("destructive").out("none").confirmYes(),
		cmdAct("environment add-cluster", "map a cluster into the environment", v1.PermEnvManage, http.MethodPost, wsBase+"/environments/{0}/clusters", "environment-id",
			bParam(fReq("cluster", "cluster id"), fieldSpec{flag: "cluster", key: "cluster_id"}),
			bStr("namespace", "", "namespace in that cluster")).reqFlags("cluster").staticBody(map[string]any{"namespace": ""}),
		cmdAct("environment remove-cluster", "remove a cluster mapping", v1.PermEnvManage, http.MethodDelete, wsBase+"/environments/{0}/clusters/{flag:cluster}", "environment-id",
			pFlag(fReq("cluster", "cluster id"))).scope("destructive").confirmYes(),
		cmdList("environment scopes", "show every application scope in the environment", v1.PermInfraRead, wsBase+"/environments/{0}/scopes", false, "id app_id mode version updated_at", "environment-id"),
		cmdList("environment targets", "show deployment targets of the environment", v1.PermInfraRead, wsBase+"/environments/{0}/deployment-targets", false,
			"app_id cluster_id namespace state config_version release_id", "environment-id"),
		cmdGet("app scope get", "show the deployment scope of an app in an environment", v1.PermAppRead, wsBase+"/apps/{flag:app}/environments/{flag:env}/scope", "",
			pFlag(fReq("app", "application id")), pFlag(fReq("env", "environment id"))),
		cmdAct("app scope save", "save the deployment scope (pending until release)", v1.PermAppConfigSave, http.MethodPut, wsBase+"/apps/{flag:app}/environments/{flag:env}/scope", "",
			pFlag(fReq("app", "application id")), pFlag(fReq("env", "environment id")),
			pFlag(fBool("all-clusters", "use every cluster in the environment")), pRep(fStr("cluster", "repeatable cluster id in the scope"))).buildBody(buildAppScopeSaveBody),

		cmdList("ingress list", "list ingress routes", v1.PermInfraRead, wsBase+"/ingresses", false,
			"id host path path_type app_id environment_id gateway_state", "", qStr("app", "app_id", "filter by app id"), qStr("env", "environment_id", "filter by environment id")),
		cmdGet("ingress get", "show one ingress route", v1.PermInfraRead, wsBase+"/ingresses/{0}", "ingress-id"),
		cmdAct("ingress create", "create an ingress route", v1.PermIngressManage, http.MethodPost, wsBase+"/ingresses", "", ingParams(true)...).
			reqFlags("app/env/host").staticBody(map[string]any{"path": "", "path_type": "", "service_port": 0, "priority": 0, "tls": false, "certificate_id": ""}).postBody(postIngBackend),
		cmdAct("ingress update", "update an ingress route", v1.PermIngressManage, http.MethodPatch, wsBase+"/ingresses/{0}", "ingress-id", ingParams(false)...).
			postBody(postIngBackend).requireAny(),
		cmdAct("ingress delete", "delete an ingress route", v1.PermIngressManage, http.MethodDelete, wsBase+"/ingresses/{0}", "ingress-id").scope("destructive").out("none").confirmYes(),
		cmdAct("ingress verify", "verify the route through the gateway", v1.PermIngressManage, http.MethodPost, wsBase+"/ingresses/{0}/verify", "ingress-id"),
		cmdAct("ingress apply", "apply the route to the cluster gateway", v1.PermIngressManage, http.MethodPost, wsBase+"/ingresses/{0}/apply", "ingress-id"),

		cmdList("dns-credential providers", "list supported DNS-01 providers", "", wsBase+"/dns-providers", false, "id name", ""),
		cmdList("dns-credential list", "list DNS provider credentials (metadata only)", "", wsBase+"/dns-credentials", false, "id name provider bound_certificate_count updated_at", ""),
		cmdGet("dns-credential get", "show one DNS credential (metadata only)", "", wsBase+"/dns-credentials/{0}", "credential-id"),
		cmdAct("dns-credential create", "create a DNS provider credential (secret is write-only)", "", http.MethodPost, wsBase+"/dns-credentials", "",
			pFlag(fReq("name", "credential name")), pFlag(fReq("provider", "DNS provider (cloudflare, alidns, dnspod)"))).
			scope("secrets").secret().reqFlags("name", "provider").buildBody(buildDNSCredentialCreateBody),
		cmdAct("dns-credential update", "rename or rotate a DNS provider credential", "", http.MethodPatch, wsBase+"/dns-credentials/{0}", "credential-id",
			bStr("name", "", "new credential name")).scope("secrets").secret().postBody(postDNSCredentialUpdateBody).requireAny(),
		cmdAct("dns-credential delete", "delete a DNS provider credential", "", http.MethodDelete, wsBase+"/dns-credentials/{0}", "credential-id").scope("destructive").out("none").confirmYes(),

		cmdList("certificate list", "list certificates (metadata only)", v1.PermInfraRead, wsBase+"/certificates", false, "id name source state renewal_status domains not_after", ""),
		cmdGet("certificate get", "show one certificate (metadata only)", v1.PermInfraRead, wsBase+"/certificates/{0}", "certificate-id"),
		cmdAct("certificate import", "import a certificate chain (private key is write-only)", v1.PermCertManage, http.MethodPost, wsBase+"/certificates", "",
			bStrReq("name", "", "certificate name"), bFileText("cert-file", "certificate_pem", "certificate chain file (- for stdin)", "certificate chain", true, false)).
			scope("secrets").secret().extraBody(fieldSpec{key: "private_key_pem", kind: fkSecret, label: "private-key"}),
		cmdAct("certificate issue", "issue an ACME TLS certificate via DNS-01", "", http.MethodPost, wsBase+"/certificates/issue", "",
			bParam(fReq("name", "certificate name"), fieldSpec{flag: "name"}),
			bRepeat("domain", "domains", "repeatable domain name (supports *.example.com)", true, false),
			bParam(fReq("dns-credential", "DNS credential id"), fieldSpec{flag: "dns-credential", key: "dns_credential_id"}),
			bStr("email", "acme_email", "optional ACME contact email"), bStr("directory", "acme_directory", "ACME directory preset (letsencrypt, letsencrypt_staging) or custom https URL"),
			bIntPos("renew-before-days", "", "auto-renewal window in days before expiry (default 30)"),
			bBoolInv("no-auto-renew", "auto_renew", "disable automatic background renewal"), pFlag(fBool("wait", "wait until issuance completes"))).
			reqFlags("name", "dns-credential").after(func(inv *invocation, ws string, raw json.RawMessage) (json.RawMessage, error) {
			if inv.flags.Bool("wait") {
				var c struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(raw, &c) == nil && c.ID != "" {
					return awaitCert(inv, ws, c.ID)
				}
			}
			return raw, nil
		}),
		cmdAct("certificate update", "update ACME renewal settings on a managed certificate", "", http.MethodPatch, wsBase+"/certificates/{0}", "certificate-id",
			bStr("dns-credential", "dns_credential_id", "DNS credential id"), bStrCh("email", "acme_email", "ACME contact email"),
			bToggle("auto-renew", "no-auto-renew", "auto_renew", "enable automatic renewal", "disable automatic renewal"),
			bIntPos("renew-before-days", "", "auto-renewal window in days (1-60)")).requireAny(),
		cmdAct("certificate renew", "trigger immediate ACME certificate renewal", "", http.MethodPost, wsBase+"/certificates/{0}/renew", "certificate-id",
			pFlag(fBool("wait", "wait until renewal completes"))).after(func(inv *invocation, ws string, raw json.RawMessage) (json.RawMessage, error) {
			if inv.flags.Bool("wait") {
				return awaitCert(inv, ws, strings.TrimSpace(inv.args[0]))
			}
			return raw, nil
		}),
		cmdAct("certificate sync", "sync certificate TLS Secret to all bound deployed cluster ingresses", "", http.MethodPost, wsBase+"/certificates/{0}/sync", "certificate-id"),
		cmdAct("certificate delete", "delete a certificate", v1.PermCertManage, http.MethodDelete, wsBase+"/certificates/{0}", "certificate-id").scope("destructive").out("none").confirmYes(),
	}
}

func environmentClusters(inv *invocation) []map[string]any {
	values := inv.flags.Strings("cluster")
	out := make([]map[string]any, 0, len(values))
	for _, value := range values {
		id, ns, _ := strings.Cut(strings.TrimSpace(value), ":")
		out = append(out, map[string]any{"cluster_id": id, "namespace": strings.TrimSpace(ns)})
	}
	return out
}

func buildAppScopeSaveBody(inv *invocation, _ string) (any, error) {
	all, clusters := inv.flags.Bool("all-clusters"), inv.flags.Strings("cluster")
	if all && len(clusters) > 0 {
		return nil, usageErr("flag_conflict", map[string]any{"flags": []string{"--all-clusters", "--cluster"}})
	}
	if all {
		return map[string]any{"mode": "all"}, nil
	}
	if len(clusters) == 0 {
		return nil, missingFlagErr("--cluster/--all-clusters")
	}
	return map[string]any{"mode": "selected", "cluster_ids": clusters}, nil
}

func parseDNSCredentialSecret(provider, raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, usageErr("empty_secret", map[string]any{"field": "credentials"})
	}
	if strings.HasPrefix(trimmed, "{") {
		out := map[string]string{}
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return nil, usageErr("invalid_secret_json", map[string]any{"field": "credentials"})
		}
		return out, nil
	}
	if strings.Contains(trimmed, "=") {
		out := map[string]string{}
		for _, line := range strings.Split(trimmed, "\n") {
			if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return nil, usageErr("invalid_secret_format", map[string]any{"field": "credentials"})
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
	return nil, usageErr("expected_json_or_kv_secret", map[string]any{"provider": provider})
}

func buildDNSCredentialCreateBody(inv *invocation, _ string) (any, error) {
	name, provider := strings.TrimSpace(inv.flags.String("name")), strings.TrimSpace(inv.flags.String("provider"))
	rawSecret, err := inv.readSecret("dns-credentials", "DNS provider credentials (JSON or key=value lines)")
	if err != nil {
		return nil, err
	}
	creds, err := parseDNSCredentialSecret(provider, rawSecret)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": name, "provider": provider, "credentials": creds}, nil
}

func postDNSCredentialUpdateBody(inv *invocation, ws string, body map[string]any) error {
	if rawSecret, err := inv.optionalSecret("dns-credentials"); err != nil {
		return err
	} else if rawSecret != "" {
		curRaw, _, err := inv.call(http.MethodGet, "/api/v1/workspaces/"+url.PathEscape(ws)+"/dns-credentials/"+url.PathEscape(strings.TrimSpace(inv.args[0])), nil, nil)
		if err != nil {
			return err
		}
		var cur struct {
			Provider string `json:"provider"`
		}
		_ = json.Unmarshal(curRaw, &cur)
		creds, err := parseDNSCredentialSecret(cur.Provider, rawSecret)
		if err != nil {
			return err
		}
		body["credentials"] = creds
	}
	return nil
}
