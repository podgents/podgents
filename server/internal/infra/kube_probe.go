package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (p *kubeProber) checkCapabilityForInput(ctx context.Context, client HTTPDoer, base string, in probeInput,
	request capabilityRequest, required bool, now time.Time) CapabilityCheck {
	token := in.Token
	if request.Name == "pod_exec" && in.Created {
		// Created clusters isolate pods/exec on podgents-shell rather than podgents-controlplane.
		execToken, detail := p.requestShellToken(ctx, client, base, in.Token)
		if execToken == "" {
			checkedAt := now
			return CapabilityCheck{Name: request.Name, Required: required, State: "denied", Detail: detail, CheckedAt: &checkedAt}
		}
		token = execToken
	}
	return p.checkCapability(ctx, client, base, token, request, required, now)
}

func (p *kubeProber) requestShellToken(ctx context.Context, client HTTPDoer, base, token string) (string, string) {
	payload, _ := json.Marshal(map[string]any{
		"apiVersion": "authentication.k8s.io/v1",
		"kind":       "TokenRequest",
		"spec":       map[string]any{"expirationSeconds": shellTokenTTLSeconds},
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+shellServiceAccountPath, bytes.NewReader(payload))
	if err != nil {
		return "", "构造 podgents-shell 凭据请求失败"
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", "请求 podgents-shell 凭据失败"
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return "", fmt.Sprintf("签发 podgents-shell 凭据失败（%d）", response.StatusCode)
	}
	var decoded struct {
		Status struct {
			Token string `json:"token"`
		} `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&decoded); err != nil || strings.TrimSpace(decoded.Status.Token) == "" {
		return "", "podgents-shell 凭据响应无效"
	}
	return strings.TrimSpace(decoded.Status.Token), ""
}

func (p *kubeProber) checkCapability(ctx context.Context, client HTTPDoer, base, token string,
	request capabilityRequest, required bool, now time.Time) CapabilityCheck {
	checkedAt := now
	check := CapabilityCheck{Name: request.Name, Required: required, State: "granted", CheckedAt: &checkedAt}
	denied := make([]string, 0, len(request.Checks))
	unknown := make([]string, 0, len(request.Checks))
	allowedReasons := make([]string, 0, len(request.Checks))
	for _, attributes := range request.Checks {
		state, detail := p.checkAccess(ctx, client, base, token, attributes)
		switch state {
		case "denied":
			denied = append(denied, describeCheck(attributes)+"："+detail)
		case "unknown":
			unknown = append(unknown, describeCheck(attributes)+"："+detail)
		default:
			allowedReasons = append(allowedReasons, detail)
		}
	}
	switch {
	case len(denied) > 0:
		check.State = "denied"
		check.Detail = strings.Join(denied, "；")
	case len(unknown) > 0:
		check.State = "unknown"
		check.Detail = strings.Join(unknown, "；")
	case len(allowedReasons) > 0:
		check.Detail = allowedReasons[0]
	}
	return check
}

// describeCheck renders a human-readable permission description.
func describeCheck(attributes capabilityCheck) string {
	resource := attributes.Resource
	if attributes.Group != "" {
		resource = attributes.Group + "/" + resource
	}
	if attributes.Subresource != "" {
		resource += "/" + attributes.Subresource
	}
	return attributes.Verb + " " + resource
}

// checkAccess tests one permission with SelfSubjectAccessReview; returns granted/denied/unknown.
func (p *kubeProber) checkAccess(ctx context.Context, client HTTPDoer, base, token string,
	attributes capabilityCheck) (string, string) {
	body := map[string]any{
		"apiVersion": "authorization.k8s.io/v1",
		"kind":       "SelfSubjectAccessReview",
		"spec": map[string]any{
			"resourceAttributes": map[string]any{
				"group":       attributes.Group,
				"resource":    attributes.Resource,
				"subresource": attributes.Subresource,
				"verb":        attributes.Verb,
			},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "unknown", "请求编码失败"
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", bytes.NewReader(payload))
	if err != nil {
		return "unknown", "请求构造失败"
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	if token != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(httpRequest)
	if err != nil {
		return "unknown", "能力检查请求失败"
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return "unknown", "集群未提供可用的权限检查接口"
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "unknown", fmt.Sprintf("权限检查返回 %d", response.StatusCode)
	}
	var decoded ssarResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<16)).Decode(&decoded); err != nil {
		return "unknown", "权限检查响应无法解析"
	}
	if decoded.Status.Allowed {
		return "granted", decoded.Status.Reason
	}
	detail := decoded.Status.Reason
	if detail == "" {
		detail = "当前身份没有该操作权限"
	}
	return "denied", detail
}

func (p *kubeProber) listNodes(ctx context.Context, client HTTPDoer, base, token string) ([]NodeObservation, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/nodes", nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("nodes status %d", response.StatusCode)
	}
	var decoded kubeNodeList
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&decoded); err != nil {
		return nil, err
	}
	nodes := make([]NodeObservation, 0, len(decoded.Items))
	for _, item := range decoded.Items {
		node := NodeObservation{
			Name:           item.Metadata.Name,
			Role:           "worker",
			Schedulable:    true,
			KubeletVersion: item.Status.NodeInfo.KubeletVersion,
			CPUMillicores:  parseCPU(item.Status.Capacity["cpu"]),
			MemoryBytes:    parseMemory(item.Status.Capacity["memory"]),
		}
		if _, ok := item.Metadata.Labels["node-role.kubernetes.io/control-plane"]; ok {
			node.Role = "control_plane"
		} else if _, ok := item.Metadata.Labels["node-role.kubernetes.io/master"]; ok {
			node.Role = "control_plane"
		}
		for _, condition := range item.Status.Conditions {
			if condition.Type == "Ready" {
				node.Ready = condition.Status == "True"
			}
		}
		if item.Spec.Unschedulable {
			node.Schedulable = false
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func (p *kubeProber) getJSON(ctx context.Context, client HTTPDoer, url, token string, out any) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return response.StatusCode, nil
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return response.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out); err != nil {
		return response.StatusCode, err
	}
	return response.StatusCode, nil
}

func (p *kubeProber) getStatus(ctx context.Context, client HTTPDoer, url, token string) (int, error) {
	return p.getJSON(ctx, client, url, token, nil)
}
