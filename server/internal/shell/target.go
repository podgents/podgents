// Package shell brokers interactive terminal sessions between the SSH gateway and the Daemon
// that owns the target machine.
//
// A session is a durable row with a small state machine (queued -> claimed -> closed); terminal
// bytes are short-lived frames in PostgreSQL, deleted as soon as the reader has consumed them, so
// terminal output is never kept as history. Authorization is decided by the caller before a
// session is created: this package stores who opened which target but does not invent roles.
package shell

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TargetKind distinguishes a machine shell from a pod exec.
const (
	KindMachine = "machine"
	KindPod     = "pod"
)

// Target is the resolved destination of a shell session. MachineID is the machine whose Daemon
// must claim the session: the machine itself for a machine shell, a cluster node for a pod exec.
type Target struct {
	Kind        string
	WorkspaceID string
	MachineID   string
	MachineName string
	ClusterID   string
	ClusterName string
	Namespace   string
	Pod         string
	Container   string
}

// Ref renders the short target form for messages and audit details.
func (t Target) Ref() string {
	switch t.Kind {
	case KindPod:
		ref := "pod/" + t.ClusterName + "/" + t.Namespace + "/" + t.Pod
		if t.Container != "" {
			ref += ":" + t.Container
		}
		return ref
	default:
		return "machine/" + t.MachineName
	}
}

type targetSpec struct {
	workspace string
	kind      string
	machine   string
	cluster   string
	namespace string
	pod       string
	container string
}

var (
	dnsLabelPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	dnsSubdomain    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
)

// parseTarget accepts:
//
//	machine/<machine id, name or hostname>
//	pod/<cluster id or name>/<namespace>/<pod>[:<container>]
//	[workspace/<workspace id>/]<the above>
//	<machine id, name or hostname>            (short form, machine only)
func parseTarget(raw string) (targetSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return targetSpec{}, errTargetInvalid("empty_target", "")
	}
	for _, segment := range strings.Split(strings.Trim(trimmed, "/"), "/") {
		if strings.TrimSpace(segment) == "" {
			return targetSpec{}, errTargetInvalid("empty_segment", "")
		}
	}
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	spec := targetSpec{}
	if len(parts) >= 2 && parts[0] == "workspace" {
		if _, err := uuid.Parse(parts[1]); err != nil {
			return targetSpec{}, errTargetInvalid("workspace_id_invalid", "")
		}
		spec.workspace = parts[1]
		parts = parts[2:]
		if len(parts) == 0 {
			return targetSpec{}, errTargetInvalid("target_missing", "")
		}
	}
	switch parts[0] {
	case "machine":
		if len(parts) != 2 {
			return targetSpec{}, errTargetInvalid("machine_target_shape", "")
		}
		spec.kind = KindMachine
		spec.machine = parts[1]
	case "pod":
		if len(parts) != 4 {
			return targetSpec{}, errTargetInvalid("pod_target_shape", "")
		}
		spec.kind = KindPod
		spec.cluster = parts[1]
		spec.namespace = parts[2]
		spec.pod = parts[3]
		if index := strings.LastIndex(spec.pod, ":"); index >= 0 {
			spec.container = spec.pod[index+1:]
			spec.pod = spec.pod[:index]
		}
		if !dnsSubdomain.MatchString(spec.namespace) {
			return targetSpec{}, errTargetInvalid("namespace_invalid", "")
		}
		if !dnsSubdomain.MatchString(spec.pod) {
			return targetSpec{}, errTargetInvalid("pod_invalid", "")
		}
		if spec.container != "" && !dnsLabelPattern.MatchString(spec.container) {
			return targetSpec{}, errTargetInvalid("container_invalid", "")
		}
	default:
		// A single segment (or a name containing '/') is a machine reference; machine names are free text.
		spec.kind = KindMachine
		spec.machine = strings.Trim(trimmed, "/")
		if spec.workspace != "" {
			spec.machine = strings.Join(parts, "/")
		}
	}
	return spec, nil
}

// ResolveTarget resolves a target reference inside the caller's workspaces. An explicit
// workspace/<id> prefix narrows the search; without it a reference must match exactly one target
// so a same-named machine in two workspaces is never picked silently.
func (s *Service) ResolveTarget(ctx context.Context, workspaceIDs []string, raw string) (Target, error) {
	spec, err := parseTarget(raw)
	if err != nil {
		return Target{}, err
	}
	if len(workspaceIDs) == 0 {
		return Target{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}
	if spec.workspace != "" {
		found := false
		for _, id := range workspaceIDs {
			if id == spec.workspace {
				found = true
				break
			}
		}
		if !found {
			return Target{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}
		workspaceIDs = []string{spec.workspace}
	}
	switch spec.kind {
	case KindMachine:
		return s.resolveMachine(ctx, workspaceIDs, spec.machine)
	default:
		return s.resolvePod(ctx, workspaceIDs, spec)
	}
}

func (s *Service) resolveMachine(ctx context.Context, workspaceIDs []string, ref string) (Target, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, workspace_id, name, coalesce(hostname, '')
		FROM machines
		WHERE workspace_id::text = ANY($1::text[])
		  AND revoked_at IS NULL
		  -- The official runtime is the control-plane host, not a user machine: it must never be
		  -- reachable as an SSH terminal target.
		  AND kind IN ('user', 'desktop')
		  AND (id::text = $2 OR name = $2 OR (coalesce(hostname, '') <> '' AND hostname = $2))
		ORDER BY created_at`, workspaceIDs, ref)
	if err != nil {
		return Target{}, errUnavailable()
	}
	defer rows.Close()
	targets := make([]Target, 0, 1)
	for rows.Next() {
		var target Target
		target.Kind = KindMachine
		if err := rows.Scan(&target.MachineID, &target.WorkspaceID, &target.MachineName, new(string)); err != nil {
			return Target{}, errUnavailable()
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return Target{}, errUnavailable()
	}
	switch len(targets) {
	case 0:
		return Target{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "machine_not_found", "target": ref})
	case 1:
		return targets[0], nil
	default:
		return Target{}, ambiguousTarget("machine_ambiguous", ref, len(targets))
	}
}

func (s *Service) resolvePod(ctx context.Context, workspaceIDs []string, spec targetSpec) (Target, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, workspace_id, name
		FROM clusters
		WHERE workspace_id::text = ANY($1::text[])
		  AND detached_at IS NULL AND destroyed_at IS NULL
		  AND (id::text = $2 OR name = $2)
		ORDER BY created_at`, workspaceIDs, spec.cluster)
	if err != nil {
		return Target{}, errUnavailable()
	}
	defer rows.Close()
	type clusterRef struct{ id, workspaceID, name string }
	clusters := make([]clusterRef, 0, 1)
	for rows.Next() {
		var item clusterRef
		if err := rows.Scan(&item.id, &item.workspaceID, &item.name); err != nil {
			return Target{}, errUnavailable()
		}
		clusters = append(clusters, item)
	}
	if err := rows.Err(); err != nil {
		return Target{}, errUnavailable()
	}
	switch len(clusters) {
	case 0:
		return Target{}, v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": "cluster_not_found", "target": spec.cluster})
	case 1:
	default:
		return Target{}, ambiguousTarget("cluster_ambiguous", spec.cluster, len(clusters))
	}
	cluster := clusters[0]
	return Target{
		Kind: KindPod, WorkspaceID: cluster.workspaceID,
		ClusterID: cluster.id, ClusterName: cluster.name,
		Namespace: spec.namespace, Pod: spec.pod, Container: spec.container,
	}, nil
}

func ambiguousTarget(reason, ref string, count int) error {
	return v1.NewAPIError(v1.ErrConflict, map[string]any{
		"reason": reason, "target": ref, "matches": count,
		"detail": "target exists in more than one workspace or more than once; prefix workspace/<id>/ or use the target id",
	})
}

func errTargetInvalid(reason, target string) error {
	details := map[string]any{"reason": reason}
	if target != "" {
		details["target"] = target
	}
	return v1.NewAPIError(v1.ErrInvalidArgument, details)
}

func errUnavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}

func errNotFound(reason string) error {
	return v1.NewAPIError(v1.ErrNotFound, map[string]any{"reason": reason})
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func nowUTC(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	converted := value.UTC()
	return &converted
}

func formatTargetRef(kind, machine, cluster, namespace, pod string) string {
	if kind == KindPod {
		return fmt.Sprintf("pod/%s/%s/%s", cluster, namespace, pod)
	}
	return "machine/" + machine
}
