package v1

// This file freezes the mapping from real runtime events to Gent states, plus each state's enter/switch/exit conditions.
// The UI must not fake thinking, working, or progress with fixed timers: agent state is derived from events only; animation is presentation.
// Prototype demo timers (e.g. setTimeout simulating a reply) are out of scope for this contract.

// PresenceState is an agent's presence state within a topic, matching Gent's seven expressions.
type PresenceState string

const (
	// PresenceIdle is idle: no work for this agent in the current round.
	PresenceIdle PresenceState = "idle"
	// PresenceThinking is thinking: the run has started with no visible tool call yet.
	PresenceThinking PresenceState = "thinking"
	// PresenceWorking is working: tool calls or tool results are in flight.
	PresenceWorking PresenceState = "working"
	// PresenceDone is done: this run produced a visible reply.
	PresenceDone PresenceState = "done"
	// PresenceSilent is silent: this run decided not to speak (no chat message).
	PresenceSilent PresenceState = "silent"
	// PresenceWaiting is waiting: queued, awaiting lease, machine offline, or awaiting reconciliation.
	PresenceWaiting PresenceState = "waiting"
	// PresenceError is error: the run failed or its result is unknown.
	PresenceError PresenceState = "error"
)

// PresenceStates lists all presence states (prototype states page order).
var PresenceStates = []PresenceState{
	PresenceIdle, PresenceThinking, PresenceWorking, PresenceDone, PresenceSilent, PresenceWaiting, PresenceError,
}

// PresencePriority is the precedence when multiple enter conditions hold at once (low → high): later entries win.
// Clients must resolve by this order and not define their own, or the same event sequence will show regressions or flicker.
var PresencePriority = []PresenceState{
	PresenceIdle, PresenceWaiting, PresenceThinking, PresenceWorking, PresenceSilent, PresenceDone, PresenceError,
}

// RunPhase is the visible phase in a run.progress event.
type RunPhase string

const (
	PhaseThinking   RunPhase = "thinking"
	PhaseToolCall   RunPhase = "tool_call"
	PhaseToolResult RunPhase = "tool_result"
)

// RunOutcome is the objective conclusion on whether a visible reply was produced when a run ends.
type RunOutcome string

const (
	OutcomeNone    RunOutcome = ""
	OutcomeReplied RunOutcome = "replied"
	OutcomeNoReply RunOutcome = "no_reply"
)

// PresenceTrigger is a condition that puts an agent into a presence state.
//
// Event is required; phase and reply distinguish meanings of the same event so one event never counts as two states:
//   - run.progress(phase=thinking) is "thinking"; only run.progress(phase=tool_call|tool_result) is "working";
//   - message.processed(reply=false) is "silent"; message.processed(reply=true) is "done".
type PresenceTrigger struct {
	Event EventType `json:"event"`
	// Phase only applies to run.progress; empty for other events.
	Phase RunPhase `json:"phase,omitempty"`
	// Reply only applies to message.processed; nil means unspecified.
	Reply *bool `json:"reply,omitempty"`
	// Outcome only applies to run.succeeded: replied=produced a visible reply, no_reply=decided not to speak.
	// For a single attempt the controller emits only one of run.succeeded and run.no_reply; they are mutually exclusive.
	Outcome RunOutcome `json:"outcome,omitempty"`
}

// PresenceRule describes a presence state's display baseline, enter conditions, and exit conditions.
type PresenceRule struct {
	State     PresenceState `json:"state"`
	LabelKey  string        `json:"label_key"`
	IconKey   string        `json:"icon_key"`
	Animation string        `json:"animation_id"`
	// EnterOn lists the event conditions that put an agent into this state; an empty array means the state is not entered directly by an event
	// (e.g. "idle" is the default state).
	EnterOn []PresenceTrigger `json:"enter_on"`
	// ExitOn is a human-readable exit condition; it must be satisfied by an event or state change, never by a timer alone.
	ExitOn string `json:"exit_on"`
	// ReducedMotion describes the identifying information kept when motion is reduced.
	ReducedMotion string `json:"reduced_motion"`
	// Note adds semantic constraints not inferable from the fields (e.g. event exclusivity) that clients must honor.
	Note string `json:"note,omitempty"`
}

func boolPtr(value bool) *bool { return &value }

// presenceRules is contract data; contractgen generates contracts/animation/v1/presence-map.json from it.
// Order is display order; see PresencePriority for resolution precedence.
var presenceRules = []PresenceRule{
	{
		State: PresenceIdle, LabelKey: "agent.presence.idle", IconKey: "eye",
		Animation: "gent.idle",
		// After the user cancels a run the agent is no longer busy: back to idle, not stuck in "working" or flipped to error.
		EnterOn:       []PresenceTrigger{{Event: EventRunCancelled}},
		ExitOn:        "该 Agent 出现 queued/running 执行或本轮结果事件",
		ReducedMotion: "静态表情与文字标签，保留角标图标",
	},
	{
		State: PresenceWaiting, LabelKey: "agent.presence.waiting", IconKey: "clock",
		Animation: "gent.waiting",
		EnterOn: []PresenceTrigger{
			{Event: EventRunQueued},
			{Event: EventRunLeased},
			{Event: EventRunWaiting},
		},
		ExitOn:        "进入 running（收到 run.started）或执行终态",
		ReducedMotion: "停止摇摆，保留等待角标与原因文案（排队/机器离线/工具未登录）",
	},
	{
		State: PresenceThinking, LabelKey: "agent.presence.thinking", IconKey: "spark",
		Animation: "gent.thinking",
		EnterOn: []PresenceTrigger{
			{Event: EventRunStarted},
			{Event: EventRunProgress, Phase: PhaseThinking},
		},
		ExitOn:        "出现 tool_call/tool_result 阶段、执行终态或本轮结束",
		ReducedMotion: "停止天线脉冲与眼神漂移，保留思考角标与文字",
	},
	{
		State: PresenceWorking, LabelKey: "agent.presence.working", IconKey: "tool",
		Animation: "gent.working",
		EnterOn: []PresenceTrigger{
			{Event: EventRunProgress, Phase: PhaseToolCall},
			{Event: EventRunProgress, Phase: PhaseToolResult},
		},
		ExitOn:        "执行终态（succeeded/failed/unknown）",
		ReducedMotion: "停止四块石片波动，保留处理角标与工具名",
	},
	{
		State: PresenceSilent, LabelKey: "agent.presence.silent", IconKey: "mute",
		Animation: "gent.silent",
		EnterOn: []PresenceTrigger{
			{Event: EventRunNoReply},
			{Event: EventMessageProcessed, Reply: boolPtr(false)},
		},
		ExitOn:        "该 Agent 在后续轮次产生新执行或新消息",
		ReducedMotion: "静态表情与\"暂无补充\"文案",
		Note:          "run.no_reply 与 run.succeeded 互斥：判断不发言的尝试只发 run.no_reply。",
	},
	{
		State: PresenceDone, LabelKey: "agent.presence.done", IconKey: "check",
		Animation: "gent.done",
		EnterOn: []PresenceTrigger{
			{Event: EventRunSucceeded, Outcome: OutcomeReplied},
			{Event: EventMessageProcessed, Reply: boolPtr(true)},
		},
		ExitOn:        "该 Agent 在后续轮次产生新执行，或用户切换话题",
		ReducedMotion: "停止跳跃，保留完成角标与文字",
		Note:          "run.succeeded 只在产出可见回复时发出；无可见回复用 run.no_reply。",
	},
	{
		State: PresenceError, LabelKey: "agent.presence.error", IconKey: "alert",
		Animation: "gent.error",
		EnterOn: []PresenceTrigger{
			{Event: EventRunFailed},
			{Event: EventRunResultUnknown},
		},
		ExitOn:        "出现新的执行事件（重试或新轮）",
		ReducedMotion: "停止抖动，保留异常角标与可操作原因",
	},
}

// RoundSilenceContract describes the display contract for "round silence".
//
// Round silence is neither an agent's presence state nor a round state: it is a derived value
// (all participating agents processed up to the watermark with no running or queued runs), presented separately from presence.
// The two artifacts (presence-map and animations) must not mix round.silent into any single agent's enter conditions.
type RoundSilenceContract struct {
	Event string `json:"event"`
	// DerivedBy is the derivation entry point; client and server must use the same derivation.
	DerivedBy string `json:"derived_by"`
	// DisplayAnimation is the animation used for whole-round silence (shares the same static expression as the silent presence state).
	DisplayAnimation string `json:"display_animation"`
	// IndependentOfPresence fixes the semantics: round silence does not change any agent's presence state.
	IndependentOfPresence bool   `json:"independent_of_presence"`
	Note                  string `json:"note"`
}

// RoundSilenceDisplay returns the display contract for round silence.
func RoundSilenceDisplay() RoundSilenceContract {
	return RoundSilenceContract{
		Event:                 string(EventRoundSilent),
		DerivedBy:             "RoundSilence(watermark, processedWatermarks, activeRuns, queuedRuns)",
		DisplayAnimation:      "gent.silent",
		IndependentOfPresence: true,
		Note:                  "静默只表示没有新内容在流转，不代表话题完成，也不改变任何 Agent 的在场状态。",
	}
}

// PresenceRuleFor returns the rule for a presence state.
func PresenceRuleFor(state PresenceState) (PresenceRule, bool) {
	for _, rule := range presenceRules {
		if rule.State == state {
			return rule, true
		}
	}
	return PresenceRule{}, false
}

// PresenceRules returns all rules in display order.
func PresenceRules() []PresenceRule {
	out := make([]PresenceRule, len(presenceRules))
	copy(out, presenceRules)
	return out
}

// DerivePresence derives an agent's presence state from run state, visible phase, and final outcome.
// An empty run means no run for this agent. Derivation is pure: the same inputs always yield the same result,
// so server, CLI, and frontend agree on the same event sequence.
func DerivePresence(run RunState, phase RunPhase, outcome RunOutcome) PresenceState {
	switch run {
	case "":
		return PresenceIdle
	case RunQueued, RunLeased, RunWaiting:
		return PresenceWaiting
	case RunRunning:
		switch phase {
		case PhaseToolCall, PhaseToolResult:
			return PresenceWorking
		default:
			return PresenceThinking
		}
	case RunSucceeded:
		if outcome == OutcomeNoReply {
			return PresenceSilent
		}
		return PresenceDone
	case RunCancelled:
		return PresenceIdle
	case RunFailed, RunUnknown:
		return PresenceError
	default:
		return PresenceIdle
	}
}
