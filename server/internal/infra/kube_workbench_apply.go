package infra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// UpdateKubeResource updates an existing resource from edited YAML and records an audit entry.
func (s *Service) UpdateKubeResource(ctx context.Context, workspaceID, clusterID, actorID string, in KubeResourceUpdateInput, meta RequestMeta) (KubeResourceDetail, error) {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(in.Kind))]
	if !ok || spec.Key == "events" {
		return KubeResourceDetail{}, errInvalid("kind", "unsupported_resource_kind")
	}
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if !validateKubeIdentifier(name) {
		return KubeResourceDetail{}, errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return KubeResourceDetail{}, errInvalid("namespace", "invalid")
	}
	if strings.TrimSpace(in.YAML) == "" {
		return KubeResourceDetail{}, errInvalid("yaml", "required")
	}
	obj, err := parseYAMLObject([]byte(in.YAML))
	if err != nil {
		return KubeResourceDetail{}, errInvalid("yaml", err.Error())
	}
	if objName := nestedString(obj, "metadata", "name"); objName != "" && objName != name {
		return KubeResourceDetail{}, errInvalid("yaml", "metadata_name_mismatch")
	}
	if spec.Namespaced {
		if objNS := nestedString(obj, "metadata", "namespace"); objNS != "" && objNS != ns {
			return KubeResourceDetail{}, errInvalid("yaml", "metadata_namespace_mismatch")
		}
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return KubeResourceDetail{}, errInvalid("yaml", "json_encode_failed")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return KubeResourceDetail{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodPut, spec.itemPath(ns, name), body, "application/json", 4<<20)
	if err != nil {
		return KubeResourceDetail{}, kubeTransportError(err)
	}
	if status < 200 || status >= 300 {
		return KubeResourceDetail{}, kubeHTTPError(status, payload, spec.Key)
	}
	auditAction := "infra.k8s.resource_update"
	if spec.Key == "secrets" {
		auditAction = "infra.k8s.secret_update"
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, auditAction, clusterID, map[string]any{
		"kind": spec.Key, "namespace": ns, "name": name,
	}, meta)
	return s.getKubeResourceWithClient(callCtx, client, spec, ns, name, true)
}

// ApplyKubeYAML parses multi-document YAML manifests and creates, updates, or dry-run previews each resource.
func (s *Service) ApplyKubeYAML(ctx context.Context, workspaceID, clusterID, actorID string, in KubeApplyInput, meta RequestMeta) ([]KubeApplyItemResult, error) {
	rawYAML := strings.TrimSpace(in.YAML)
	if rawYAML == "" {
		return nil, errInvalid("yaml", "required")
	}
	if len(rawYAML) > 1<<20 {
		return nil, errInvalid("yaml", "too_large")
	}
	defaultNS := strings.TrimSpace(in.DefaultNamespace)
	if defaultNS == "" || defaultNS == "_all" {
		defaultNS = "default"
	}
	if validateNamespace(defaultNS) != nil {
		return nil, errInvalid("default_namespace", "invalid")
	}
	docs, err := parseMultiYAMLObjects([]byte(rawYAML))
	if err != nil {
		return nil, errInvalid("yaml", err.Error())
	}
	if len(docs) == 0 {
		return nil, errInvalid("yaml", "no_documents")
	}
	if len(docs) > 50 {
		return nil, errInvalid("yaml", "too_many_documents")
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout()*2)
	defer cancel()
	results := s.applyKubeDocsWithClient(callCtx, client, docs, defaultNS, in.DryRun)

	if !in.DryRun {
		appliedSummary := make([]map[string]any, 0, len(results))
		for _, r := range results {
			appliedSummary = append(appliedSummary, map[string]any{
				"kind": r.Kind, "namespace": r.Namespace, "name": r.Name, "action": r.Action,
			})
		}
		s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.apply", clusterID, map[string]any{
			"count": len(results), "results": appliedSummary,
		}, meta)
	}
	return results, nil
}

// YAMLContainsSecret reports whether any document in rawYAML declares a Kubernetes Secret.
func YAMLContainsSecret(rawYAML string) (bool, error) {
	trimmed := strings.TrimSpace(rawYAML)
	if trimmed == "" {
		return false, nil
	}
	docs, err := parseMultiYAMLObjects([]byte(trimmed))
	if err != nil {
		return false, errInvalid("yaml", err.Error())
	}
	for _, doc := range docs {
		if strings.EqualFold(strings.TrimSpace(stringFrom(doc["kind"])), "Secret") {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) applyKubeDocsWithClient(ctx context.Context, client *ClusterClient, docs []map[string]any, defaultNS string, dryRun bool) []KubeApplyItemResult {
	results := make([]KubeApplyItemResult, 0, len(docs))
	for _, doc := range docs {
		apiVersion := strings.TrimSpace(stringFrom(doc["apiVersion"]))
		kind := strings.TrimSpace(stringFrom(doc["kind"]))
		name := strings.TrimSpace(nestedString(doc, "metadata", "name"))
		namespace := strings.TrimSpace(nestedString(doc, "metadata", "namespace"))
		res := KubeApplyItemResult{APIVersion: apiVersion, Kind: kind, Namespace: namespace, Name: name, DryRun: dryRun}
		spec, ok := kubeApplySpecs[apiVersion+"/"+kind]
		if !ok {
			res.Action = "error"
			res.Error = fmt.Sprintf("unsupported manifest type %s/%s", apiVersion, kind)
			results = append(results, res)
			continue
		}
		if !validateKubeIdentifier(name) {
			res.Action = "error"
			res.Error = "invalid or missing metadata.name"
			results = append(results, res)
			continue
		}
		if spec.Namespaced {
			if namespace == "" {
				namespace = defaultNS
				if metadata, ok := doc["metadata"].(map[string]any); ok {
					metadata["namespace"] = namespace
				}
			}
			if validateNamespace(namespace) != nil {
				res.Action = "error"
				res.Error = "invalid metadata.namespace"
				results = append(results, res)
				continue
			}
			res.Namespace = namespace
			if systemProtectedNamespaces[namespace] {
				res.Action = "error"
				res.Error = fmt.Sprintf("writes to protected system namespace %q are not allowed", namespace)
				results = append(results, res)
				continue
			}
		} else {
			res.Namespace = ""
			if spec.Key == "namespaces" && systemProtectedNamespaces[name] {
				res.Action = "error"
				res.Error = fmt.Sprintf("modifying protected system namespace %q is not allowed", name)
				results = append(results, res)
				continue
			}
		}

		getStatus, getPayload, getErr := client.DoRaw(ctx, http.MethodGet, spec.itemPath(namespace, name), nil, "", 2<<20)
		if getErr != nil {
			res.Action = "error"
			res.Error = getErr.Error()
			results = append(results, res)
			continue
		}
		if getStatus != http.StatusNotFound && (getStatus < 200 || getStatus >= 300) {
			res.Action = "error"
			msg := kubeStatusMessage(getPayload)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", getStatus)
			}
			res.Error = msg
			results = append(results, res)
			continue
		}
		existed := getStatus != http.StatusNotFound
		yamlBody, marshalErr := marshalCleanYAML(doc)
		if marshalErr != nil {
			res.Action = "error"
			res.Error = marshalErr.Error()
			results = append(results, res)
			continue
		}
		ssaPath := spec.itemPath(namespace, name) + "?fieldManager=podgents-workbench&force=true"
		if dryRun {
			ssaPath += "&dryRun=All"
		}
		patchStatus, patchBody, patchErr := client.DoRaw(ctx, http.MethodPatch, ssaPath, yamlBody, "application/apply-patch+yaml", 2<<20)
		if patchErr != nil {
			res.Action = "error"
			res.Error = patchErr.Error()
		} else if patchStatus < 200 || patchStatus >= 300 {
			res.Action = "error"
			msg := kubeStatusMessage(patchBody)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", patchStatus)
			}
			res.Error = msg
		} else if existed {
			res.Action = "updated"
		} else {
			res.Action = "created"
		}
		results = append(results, res)
	}
	return results
}

// DeleteKubeResource deletes a Kubernetes resource from the cluster.
func (s *Service) DeleteKubeResource(ctx context.Context, workspaceID, clusterID, actorID, kind, namespace, name string, meta RequestMeta) error {
	spec, ok := kubeResourceSpecs[strings.ToLower(strings.TrimSpace(kind))]
	if !ok || spec.Key == "nodes" || spec.Key == "events" {
		return errInvalid("kind", "delete_not_supported")
	}
	ns := strings.TrimSpace(namespace)
	name = strings.TrimSpace(name)
	if !validateKubeIdentifier(name) {
		return errInvalid("name", "invalid")
	}
	if spec.Namespaced && validateNamespace(ns) != nil {
		return errInvalid("namespace", "invalid")
	}
	if spec.Key == "namespaces" && protectedNamespaces[name] {
		return errConflict("protected_namespace", map[string]any{"name": name})
	}
	client, err := s.ClusterClientFor(ctx, workspaceID, clusterID)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	status, payload, err := client.DoRaw(callCtx, http.MethodDelete, spec.itemPath(ns, name), nil, "", 1<<20)
	if err != nil {
		return kubeTransportError(err)
	}
	if status != http.StatusNotFound && (status < 200 || status >= 300) {
		return kubeHTTPError(status, payload, spec.Key)
	}
	s.recordKubeAudit(ctx, workspaceID, actorID, "infra.k8s.resource_delete", clusterID, map[string]any{
		"kind": spec.Key, "namespace": ns, "name": name,
	}, meta)
	return nil
}
