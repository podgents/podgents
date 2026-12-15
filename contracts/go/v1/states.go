package v1

// This file encodes the legal transitions of every cross-platform state machine as
// executable data: the server validates before writing a state, and the client renders
// from the same enums. See docs/ARCHITECTURE.md#5-state-machines for the mirrored documentation.

// RunState is the state of one run. Topic state, discussion rounds, and run state are
// modeled separately; a run reaching a terminal state does not change the topic state.
type RunState string

const (
	RunQueued  RunState = "queued"
	RunLeased  RunState = "leased"
	RunRunning RunState = "running"
	RunWaiting RunState = "waiting"
	// RunCancelled means the user aborted this run: no further input, retry, or reply.
	// Kept separate from failed because an abort is a human decision, not an executor fault.
	RunCancelled RunState = "cancelled"
	RunSucceeded RunState = "succeeded"
	RunFailed    RunState = "failed"
	RunUnknown   RunState = "unknown"
)

var runTransitions = map[RunState][]RunState{
	RunQueued:    {RunLeased, RunWaiting, RunFailed, RunCancelled},
	RunLeased:    {RunRunning, RunQueued, RunWaiting, RunFailed, RunCancelled},
	RunRunning:   {RunSucceeded, RunFailed, RunUnknown, RunWaiting, RunCancelled},
	RunWaiting:   {RunQueued, RunFailed, RunUnknown, RunCancelled},
	RunCancelled: {},
	RunSucceeded: {},
	// A failed or unverified run may be queued again by explicit user retry: same logical
	// work and input watermark, a new attempt. Automatic retry stays bounded and never
	// starts from a terminal state.
	RunFailed:  {RunQueued},
	RunUnknown: {RunQueued},
}

// MessageState is the delivery/processing state of a message: pending, delivered, processed.
// Delivery is not completion, and processed does not mean the topic is complete.
type MessageState string

const (
	MessagePending   MessageState = "pending"
	MessageDelivered MessageState = "delivered"
	MessageProcessed MessageState = "processed"
	MessageFailed    MessageState = "failed"
)

var messageTransitions = map[MessageState][]MessageState{
	MessagePending:   {MessageDelivered, MessageFailed},
	MessageDelivered: {MessageProcessed, MessageFailed},
	MessageProcessed: {},
	MessageFailed:    {MessagePending},
}

// RoundState is the state of a discussion round. Silence is not a state but a display
// conclusion derived from RoundSilent.
type RoundState string

const (
	RoundOpen  RoundState = "open"
	RoundEnded RoundState = "ended"
)

var roundTransitions = map[RoundState][]RoundState{
	RoundOpen:  {RoundEnded},
	RoundEnded: {},
}

// OperationState is the binding lifecycle of a single privilege-escalation request.
// An approval is valid only for one operation_id and is checked together with the
// target, the parameter digest, and the expiry.
type OperationState string

const (
	OperationRequested OperationState = "requested"
	OperationApproved  OperationState = "approved"
	OperationRejected  OperationState = "rejected"
	OperationExpired   OperationState = "expired"
	OperationVoided    OperationState = "voided"
	OperationApplied   OperationState = "applied"
	OperationFailed    OperationState = "failed"
	OperationUnknown   OperationState = "unknown"
)

var operationTransitions = map[OperationState][]OperationState{
	OperationRequested: {OperationApproved, OperationRejected, OperationExpired, OperationVoided},
	OperationApproved:  {OperationApplied, OperationFailed, OperationUnknown, OperationExpired, OperationVoided},
	OperationUnknown:   {OperationApplied, OperationFailed},
	OperationRejected:  {},
	OperationExpired:   {},
	OperationVoided:    {},
	OperationApplied:   {},
	OperationFailed:    {},
}

// ReleaseState is the overall state of a release record. Partial success counts as non-success.
type ReleaseState string

const (
	ReleaseCreated   ReleaseState = "created"
	ReleaseDeploying ReleaseState = "deploying"
	ReleaseSucceeded ReleaseState = "succeeded"
	ReleasePartial   ReleaseState = "partial"
	ReleaseFailed    ReleaseState = "failed"
)

var releaseTransitions = map[ReleaseState][]ReleaseState{
	ReleaseCreated:   {ReleaseDeploying, ReleaseFailed},
	ReleaseDeploying: {ReleaseSucceeded, ReleasePartial, ReleaseFailed, ReleaseDeploying},
	// Retrying failed targets from partial/failed reuses the original snapshot and does not
	// redeploy targets that already succeeded.
	ReleasePartial:   {ReleaseDeploying, ReleaseSucceeded, ReleasePartial, ReleaseFailed},
	ReleaseFailed:    {ReleaseDeploying, ReleaseSucceeded, ReleasePartial, ReleaseFailed},
	ReleaseSucceeded: {},
}

// TargetState is the state of one release target (app environment × cluster).
type TargetState string

const (
	TargetPending   TargetState = "pending"
	TargetDeploying TargetState = "deploying"
	TargetVerifying TargetState = "verifying"
	TargetSucceeded TargetState = "succeeded"
	TargetFailed    TargetState = "failed"
	TargetUnknown   TargetState = "unknown"
	TargetExited    TargetState = "exited"
)

var targetTransitions = map[TargetState][]TargetState{
	TargetPending:   {TargetDeploying, TargetFailed, TargetExited},
	TargetDeploying: {TargetVerifying, TargetFailed, TargetUnknown},
	TargetVerifying: {TargetSucceeded, TargetFailed, TargetUnknown},
	TargetSucceeded: {TargetExited},
	TargetFailed:    {TargetDeploying, TargetExited},
	TargetUnknown:   {TargetDeploying, TargetSucceeded, TargetFailed, TargetExited},
	TargetExited:    {},
}

// ClusterState is the cluster lifecycle. Adopted and created clusters share one view;
// origin only affects how they are set up and wound down, not a separate state set.
// Detaching only removes the platform binding; destroying is a separate action.
type ClusterState string

const (
	ClusterPending     ClusterState = "pending"
	ClusterInstalling  ClusterState = "installing"
	ClusterReady       ClusterState = "ready"
	ClusterDegraded    ClusterState = "degraded"
	ClusterUnreachable ClusterState = "unreachable"
	ClusterFailed      ClusterState = "failed"
	ClusterDetaching   ClusterState = "detaching"
	ClusterDetached    ClusterState = "detached"
	ClusterDestroying  ClusterState = "destroying"
	ClusterDestroyed   ClusterState = "destroyed"
)

var clusterTransitions = map[ClusterState][]ClusterState{
	ClusterPending:     {ClusterInstalling, ClusterReady, ClusterDegraded, ClusterUnreachable, ClusterFailed, ClusterDetaching},
	ClusterInstalling:  {ClusterReady, ClusterDegraded, ClusterUnreachable, ClusterFailed, ClusterDestroying},
	ClusterReady:       {ClusterDegraded, ClusterUnreachable, ClusterDetaching, ClusterDestroying},
	ClusterDegraded:    {ClusterReady, ClusterUnreachable, ClusterDetaching, ClusterDestroying},
	ClusterUnreachable: {ClusterReady, ClusterDegraded, ClusterDetaching, ClusterDestroying},
	ClusterFailed:      {ClusterInstalling, ClusterReady, ClusterDetached, ClusterDetaching, ClusterDestroyed, ClusterDestroying},
	ClusterDetaching:   {ClusterDetached},
	ClusterDestroying:  {ClusterDestroyed, ClusterFailed},
	ClusterDetached:    {},
	ClusterDestroyed:   {},
}

// NodeState is the cluster node lifecycle. ready comes from cluster API observation and
// is separate from the machine daemon's online status. A node must drain before removal;
// a failed drain keeps drain_failed and the blocking reason instead of claiming removal.
type NodeState string

const (
	NodeJoining     NodeState = "joining"
	NodeReady       NodeState = "ready"
	NodeNotReady    NodeState = "not_ready"
	NodeDraining    NodeState = "draining"
	NodeDrained     NodeState = "drained"
	NodeDrainFailed NodeState = "drain_failed"
	NodeRemoving    NodeState = "removing"
	NodeRemoved     NodeState = "removed"
)

var nodeTransitions = map[NodeState][]NodeState{
	NodeJoining:     {NodeReady, NodeNotReady, NodeRemoving},
	NodeReady:       {NodeNotReady, NodeDraining, NodeRemoving},
	NodeNotReady:    {NodeReady, NodeDraining, NodeRemoving},
	NodeDraining:    {NodeDrained, NodeDrainFailed, NodeNotReady},
	NodeDrained:     {NodeRemoving, NodeRemoved, NodeReady, NodeNotReady},
	NodeDrainFailed: {NodeDraining, NodeNotReady, NodeReady, NodeRemoving, NodeRemoved},
	NodeRemoving:    {NodeRemoved},
	NodeRemoved:     {},
}

// InfraOperationState is the state of an external infrastructure action (adopt, create,
// detach, destroy, node operation). Unknown results are verified before a terminal state;
// a failure retries from the first unsuccessful step and does not repeat successful ones.
type InfraOperationState string

const (
	InfraOpQueued    InfraOperationState = "queued"
	InfraOpRunning   InfraOperationState = "running"
	InfraOpSucceeded InfraOperationState = "succeeded"
	InfraOpFailed    InfraOperationState = "failed"
	InfraOpBlocked   InfraOperationState = "blocked"
	InfraOpCancelled InfraOperationState = "cancelled"
	InfraOpUnknown   InfraOperationState = "unknown"
)

var infraOperationTransitions = map[InfraOperationState][]InfraOperationState{
	InfraOpQueued:    {InfraOpRunning, InfraOpBlocked, InfraOpCancelled, InfraOpFailed},
	InfraOpRunning:   {InfraOpSucceeded, InfraOpFailed, InfraOpUnknown, InfraOpBlocked, InfraOpCancelled},
	InfraOpFailed:    {InfraOpQueued, InfraOpCancelled},
	InfraOpBlocked:   {InfraOpQueued, InfraOpCancelled},
	InfraOpUnknown:   {InfraOpSucceeded, InfraOpFailed, InfraOpQueued, InfraOpCancelled},
	InfraOpSucceeded: {},
	InfraOpCancelled: {},
}

// BuildState is the state of an app build or an existing-image resolution. Failure or an
// unknown result produces no app version, so there is no "build failed but deployable"
// state; a retry is a new build record and does not rewrite the original.
type BuildState string

const (
	BuildQueued    BuildState = "queued"
	BuildRunning   BuildState = "running"
	BuildSucceeded BuildState = "succeeded"
	BuildFailed    BuildState = "failed"
	BuildCancelled BuildState = "cancelled"
	BuildUnknown   BuildState = "unknown"
)

var buildTransitions = map[BuildState][]BuildState{
	BuildQueued:    {BuildRunning, BuildCancelled, BuildFailed},
	BuildRunning:   {BuildSucceeded, BuildFailed, BuildUnknown, BuildCancelled},
	BuildSucceeded: {},
	BuildFailed:    {},
	BuildCancelled: {},
	BuildUnknown:   {},
}

// Exported state sets, used by docs, schemas, and client-side validation.
var (
	ClusterStates        = []ClusterState{ClusterPending, ClusterInstalling, ClusterReady, ClusterDegraded, ClusterUnreachable, ClusterFailed, ClusterDetaching, ClusterDetached, ClusterDestroying, ClusterDestroyed}
	NodeStates           = []NodeState{NodeJoining, NodeReady, NodeNotReady, NodeDraining, NodeDrained, NodeDrainFailed, NodeRemoving, NodeRemoved}
	InfraOperationStates = []InfraOperationState{InfraOpQueued, InfraOpRunning, InfraOpSucceeded, InfraOpFailed, InfraOpBlocked, InfraOpCancelled, InfraOpUnknown}
	RunStates            = []RunState{RunQueued, RunLeased, RunRunning, RunWaiting, RunSucceeded, RunFailed, RunUnknown, RunCancelled}
	MessageStates        = []MessageState{MessagePending, MessageDelivered, MessageProcessed, MessageFailed}
	RoundStates          = []RoundState{RoundOpen, RoundEnded}
	OperationStates      = []OperationState{OperationRequested, OperationApproved, OperationRejected, OperationExpired, OperationVoided, OperationApplied, OperationFailed, OperationUnknown}
	ReleaseStates        = []ReleaseState{ReleaseCreated, ReleaseDeploying, ReleaseSucceeded, ReleasePartial, ReleaseFailed}
	TargetStates         = []TargetState{TargetPending, TargetDeploying, TargetVerifying, TargetSucceeded, TargetFailed, TargetUnknown, TargetExited}
	BuildStates          = []BuildState{BuildQueued, BuildRunning, BuildSucceeded, BuildFailed, BuildCancelled, BuildUnknown}
)

// CanTransitionRun reports whether a run may move from from to to. Rewriting the same state is idempotent success.
func CanTransitionRun(from, to RunState) bool { return canTransition(runTransitions, from, to) }

// CanTransitionMessage reports whether a message state transition is legal.
func CanTransitionMessage(from, to MessageState) bool {
	return canTransition(messageTransitions, from, to)
}

// CanTransitionRound reports whether a round state transition is legal.
func CanTransitionRound(from, to RoundState) bool { return canTransition(roundTransitions, from, to) }

// CanTransitionOperation reports whether an operation state transition is legal.
func CanTransitionOperation(from, to OperationState) bool {
	return canTransition(operationTransitions, from, to)
}

// CanTransitionRelease reports whether a release state transition is legal.
func CanTransitionRelease(from, to ReleaseState) bool {
	return canTransition(releaseTransitions, from, to)
}

// CanTransitionTarget reports whether a release target state transition is legal.
func CanTransitionTarget(from, to TargetState) bool {
	return canTransition(targetTransitions, from, to)
}

// CanTransitionCluster reports whether a cluster state transition is legal.
func CanTransitionCluster(from, to ClusterState) bool {
	return canTransition(clusterTransitions, from, to)
}

// CanTransitionNode reports whether a node state transition is legal.
func CanTransitionNode(from, to NodeState) bool { return canTransition(nodeTransitions, from, to) }

// CanTransitionBuild reports whether a build state transition is legal.
func CanTransitionBuild(from, to BuildState) bool { return canTransition(buildTransitions, from, to) }

// CanTransitionInfraOperation reports whether an infra operation state transition is legal.
func CanTransitionInfraOperation(from, to InfraOperationState) bool {
	return canTransition(infraOperationTransitions, from, to)
}

// IsTerminalCluster reports that the cluster accepts no further routine lifecycle operations.
func IsTerminalCluster(s ClusterState) bool {
	return s == ClusterDetached || s == ClusterDestroyed
}

// IsTerminalBuild reports that the build will produce no further stages or results.
func IsTerminalBuild(s BuildState) bool { return len(buildTransitions[s]) == 0 }

// IsTerminalInfraOperation reports that the operation will produce no further stage results.
func IsTerminalInfraOperation(s InfraOperationState) bool {
	return len(infraOperationTransitions[s]) == 0
}

// IsTerminalRun reports that the run state accepts no further input or state changes.
func IsTerminalRun(s RunState) bool {
	return s == RunSucceeded || s == RunFailed || s == RunUnknown || s == RunCancelled
}

// IsTerminalOperation reports that the operation can no longer be approved.
func IsTerminalOperation(s OperationState) bool {
	return len(operationTransitions[s]) == 0
}

func canTransition[T ~string](table map[T][]T, from, to T) bool {
	allowed, ok := table[from]
	if !ok {
		return false
	}
	if from == to {
		return true
	}
	for _, candidate := range allowed {
		if candidate == to {
			return true
		}
	}
	return false
}

// RoundSilence reports whether the round is silent: every participating agent has
// processed up to the current message watermark and no runs are active or queued.
// Silence only means no new content is flowing; it does not mean the topic is complete.
func RoundSilence(watermark int64, processed map[string]int64, activeRuns, queuedRuns int) bool {
	if activeRuns > 0 || queuedRuns > 0 {
		return false
	}
	for _, processedWatermark := range processed {
		if processedWatermark < watermark {
			return false
		}
	}
	return true
}
