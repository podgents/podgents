package v1_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"

	"github.com/podgents/podgents/contracts/go/internal/contractgen"
	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// TestFixturesMatchEventContract checks event fixtures against Go validation and generated JSON Schema.
func TestFixturesMatchEventContract(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "contracts", "fixtures", "events")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	payloadDoc := readFile(t, filepath.Join(root, "contracts", "schema", "v1", "event-payloads.schema.json"))
	var index struct {
		EventTypes map[string]struct {
			Payload string `json:"payload"`
		} `json:"event_types"`
	}
	if err := json.Unmarshal(payloadDoc, &index); err != nil {
		t.Fatalf("decode payload index: %v", err)
	}

	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("mem://payloads.json", bytes.NewReader(payloadDoc)); err != nil {
		t.Fatalf("add payload schema: %v", err)
	}
	envelopeSchema, err := compiler.Compile(filepath.Join(root, "contracts", "schema", "v1", "event-envelope.schema.json"))
	if err != nil {
		t.Fatalf("compile envelope schema: %v", err)
	}

	seen := map[v1.EventType]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw := readFile(t, path)
		var envelope v1.EventEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("%s: decode envelope: %v", entry.Name(), err)
		}
		if err := envelope.Validate(); err != nil {
			t.Fatalf("%s: Go validation: %v", entry.Name(), err)
		}
		if _, err := v1.DecodePayload(envelope); err != nil {
			t.Fatalf("%s: decode payload: %v", entry.Name(), err)
		}

		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			t.Fatalf("%s: decode generic: %v", entry.Name(), err)
		}
		if err := envelopeSchema.Validate(generic); err != nil {
			t.Fatalf("%s: envelope schema: %v", entry.Name(), err)
		}

		ref, ok := index.EventTypes[string(envelope.Type)]
		if !ok {
			t.Fatalf("%s: event type %s missing from generated index", entry.Name(), envelope.Type)
		}
		name := strings.TrimPrefix(ref.Payload, "#/$defs/")
		doc := map[string]any{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$ref":    ref.Payload,
			"$defs":   mustJSON(t, payloadDoc)["$defs"],
		}
		docBytes, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("%s: build payload doc: %v", entry.Name(), err)
		}
		url := "mem://payload-" + name + ".json"
		if err := compiler.AddResource(url, bytes.NewReader(docBytes)); err != nil {
			t.Fatalf("%s: add payload doc: %v", entry.Name(), err)
		}
		schema, err := compiler.Compile(url)
		if err != nil {
			t.Fatalf("%s: compile payload schema %s: %v", entry.Name(), name, err)
		}
		var payloadValue any
		if err := json.Unmarshal(envelope.Payload, &payloadValue); err != nil {
			t.Fatalf("%s: decode payload value: %v", entry.Name(), err)
		}
		if err := schema.Validate(payloadValue); err != nil {
			t.Fatalf("%s: payload schema: %v", entry.Name(), err)
		}
		seen[envelope.Type] = true
	}

	for _, eventType := range v1.EventTypes() {
		if !seen[eventType] {
			t.Errorf("event type %s has no fixture under contracts/fixtures/events", eventType)
		}
	}
}

// TestEnvelopeRejectsInvalid checks negative envelope constraints.
func TestEnvelopeRejectsInvalid(t *testing.T) {
	valid := v1.EventEnvelope{
		EventID:       "evt-1",
		Type:          v1.EventRoundSilent,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   "ws-jia",
		Sequence:      9,
		OccurredAt:    time.Date(2026, 11, 3, 5, 30, 0, 0, time.UTC),
		Source:        v1.EventSource{Kind: v1.SourceKindSystem, ID: "system"},
		Subject:       v1.Subject{TopicID: "t-1", RoundID: "r-1"},
		Causality:     v1.Causality{TraceID: "trace-1"},
		Payload:       json.RawMessage(`{"watermark":42}`),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid envelope rejected: %v", err)
	}

	cases := map[string]func(e *v1.EventEnvelope){
		"wrong schema version": func(e *v1.EventEnvelope) { e.SchemaVersion = "v2" },
		"missing workspace":    func(e *v1.EventEnvelope) { e.WorkspaceID = "" },
		"negative seq":         func(e *v1.EventEnvelope) { e.Sequence = -1 },
		"non UTC timestamp": func(e *v1.EventEnvelope) {
			e.OccurredAt = time.Date(2026, 11, 3, 13, 30, 0, 0, time.FixedZone("CST", 8*3600))
		},
		"missing subject field": func(e *v1.EventEnvelope) { e.Subject.RoundID = "" },
		"missing payload":       func(e *v1.EventEnvelope) { e.Payload = nil },
		"payload mismatch":      func(e *v1.EventEnvelope) { e.Payload = json.RawMessage(`{"watermark":"x"}`) },
		"unknown type":          func(e *v1.EventEnvelope) { e.Type = "run.teleported" },
	}
	if err := (v1.EventEnvelope{
		EventID: "evt-1", Type: v1.EventRoundSilent, SchemaVersion: v1.SchemaVersion,
		WorkspaceID: "ws-jia", OccurredAt: time.Date(2026, 11, 3, 5, 30, 0, 0, time.UTC),
		Source:  v1.EventSource{Kind: v1.SourceKindSystem, ID: "system"},
		Subject: v1.Subject{TopicID: "t-1", RoundID: "r-1"}, Causality: v1.Causality{TraceID: "t"},
		Payload: json.RawMessage(`{"watermark":1}`),
	}).ValidateAssigned(); err == nil {
		t.Error("ValidateAssigned must reject an event without a sequence")
	}

	for name, mutate := range cases {
		envelope := valid
		mutate(&envelope)
		if err := envelope.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

// TestGeneratedArtifactsUpToDate detects drift between Go contracts and committed generated artifacts.
func TestGeneratedArtifactsUpToDate(t *testing.T) {
	root := repoRoot(t)
	targets, err := contractgen.Render()
	if err != nil {
		t.Fatalf("render contracts: %v", err)
	}
	for relative, want := range targets {
		path := filepath.Join(root, relative)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: missing generated artifact, run `make contracts`: %v", relative, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: stale generated artifact, run `make contracts`", relative)
		}
	}
}

// TestStateTransitionsMatchGenerated checks Go transition tables against generated output and terminal-state closure.
func TestStateTransitionsMatchGenerated(t *testing.T) {
	root := repoRoot(t)
	var generated map[string]map[string][]string
	if err := json.Unmarshal(readFile(t, filepath.Join(root, "contracts", "schema", "v1", "state-transitions.json")), &generated); err != nil {
		t.Fatalf("decode transitions: %v", err)
	}
	checks := []struct {
		name   string
		states []string
		can    func(from, to string) bool
	}{
		{"run", stringsOf(v1.RunStates), func(from, to string) bool {
			return v1.CanTransitionRun(v1.RunState(from), v1.RunState(to))
		}},
		{"message", stringsOf(v1.MessageStates), func(from, to string) bool {
			return v1.CanTransitionMessage(v1.MessageState(from), v1.MessageState(to))
		}},
		{"round", stringsOf(v1.RoundStates), func(from, to string) bool {
			return v1.CanTransitionRound(v1.RoundState(from), v1.RoundState(to))
		}},
		{"operation", stringsOf(v1.OperationStates), func(from, to string) bool {
			return v1.CanTransitionOperation(v1.OperationState(from), v1.OperationState(to))
		}},
		{"release", stringsOf(v1.ReleaseStates), func(from, to string) bool {
			return v1.CanTransitionRelease(v1.ReleaseState(from), v1.ReleaseState(to))
		}},
		{"build", stringsOf(v1.BuildStates), func(from, to string) bool {
			return v1.CanTransitionBuild(v1.BuildState(from), v1.BuildState(to))
		}},
		{"target", stringsOf(v1.TargetStates), func(from, to string) bool {
			return v1.CanTransitionTarget(v1.TargetState(from), v1.TargetState(to))
		}},
	}
	for _, check := range checks {
		table, ok := generated[check.name]
		if !ok {
			t.Errorf("%s: generated table missing", check.name)
			continue
		}
		for _, from := range check.states {
			var expected []string
			for _, to := range check.states {
				if from != to && check.can(from, to) {
					expected = append(expected, to)
				}
			}
			if len(expected) == 0 {
				expected = []string{}
			}
			got := table[from]
			if got == nil {
				got = []string{}
			}
			if !reflect.DeepEqual(got, expected) {
				t.Errorf("%s: %s transitions mismatch: generated %v, code %v", check.name, from, got, expected)
			}
		}
	}

	if v1.CanTransitionRun(v1.RunSucceeded, v1.RunRunning) {
		t.Error("terminal run state must not transition back to running")
	}
	if v1.CanTransitionOperation(v1.OperationExpired, v1.OperationApproved) {
		t.Error("late approval must not revive an expired elevation")
	}
	if !v1.CanTransitionRelease(v1.ReleasePartial, v1.ReleaseDeploying) {
		t.Error("partial release must allow retrying failed targets")
	}
	if v1.CanTransitionMessage(v1.MessageProcessed, v1.MessagePending) {
		t.Error("processed message must not return to pending")
	}
}

// TestPresenceDerivation covers event-to-Gent presence mapping.
func TestPresenceDerivation(t *testing.T) {
	cases := []struct {
		run     v1.RunState
		phase   v1.RunPhase
		outcome v1.RunOutcome
		want    v1.PresenceState
	}{
		{"", "", "", v1.PresenceIdle},
		{v1.RunQueued, "", "", v1.PresenceWaiting},
		{v1.RunLeased, "", "", v1.PresenceWaiting},
		{v1.RunWaiting, "", "", v1.PresenceWaiting},
		{v1.RunRunning, v1.PhaseThinking, "", v1.PresenceThinking},
		{v1.RunRunning, "", "", v1.PresenceThinking},
		{v1.RunRunning, v1.PhaseToolCall, "", v1.PresenceWorking},
		{v1.RunRunning, v1.PhaseToolResult, "", v1.PresenceWorking},
		{v1.RunSucceeded, v1.PhaseToolCall, v1.OutcomeReplied, v1.PresenceDone},
		{v1.RunSucceeded, "", v1.OutcomeNoReply, v1.PresenceSilent},
		{v1.RunFailed, "", "", v1.PresenceError},
		{v1.RunUnknown, "", "", v1.PresenceError},
	}
	for _, c := range cases {
		if got := v1.DerivePresence(c.run, c.phase, c.outcome); got != c.want {
			t.Errorf("presence for run=%q phase=%q outcome=%q: got %s want %s", c.run, c.phase, c.outcome, got, c.want)
		}
	}
	for _, state := range v1.PresenceStates {
		if _, ok := v1.PresenceRuleFor(state); !ok {
			t.Errorf("presence state %s has no rule", state)
		}
	}
	// Rule event types must be registered; phase and reply only apply to events with those semantics.
	phaseEvents := map[v1.EventType]bool{v1.EventRunProgress: true}
	replyEvents := map[v1.EventType]bool{v1.EventMessageProcessed: true}
	validPhase := map[v1.RunPhase]bool{v1.PhaseThinking: true, v1.PhaseToolCall: true, v1.PhaseToolResult: true}
	for _, rule := range v1.PresenceRules() {
		if rule.EnterOn == nil {
			t.Errorf("presence rule %s: enter_on must be an array, not null", rule.State)
		}
		for _, trigger := range rule.EnterOn {
			if _, ok := v1.PayloadFor(trigger.Event); !ok {
				t.Errorf("presence rule %s references unknown event %s", rule.State, trigger.Event)
			}
			if trigger.Phase != "" {
				if !phaseEvents[trigger.Event] {
					t.Errorf("presence rule %s: phase %q only applies to run.progress, got %s", rule.State, trigger.Phase, trigger.Event)
				}
				if !validPhase[trigger.Phase] {
					t.Errorf("presence rule %s: unknown phase %q", rule.State, trigger.Phase)
				}
			}
			if trigger.Reply != nil && !replyEvents[trigger.Event] {
				t.Errorf("presence rule %s: reply only applies to message.processed, got %s", rule.State, trigger.Event)
			}
			if trigger.Outcome != "" {
				if trigger.Event != v1.EventRunSucceeded {
					t.Errorf("presence rule %s: outcome only applies to run.succeeded, got %s", rule.State, trigger.Event)
				}
				if trigger.Outcome != v1.OutcomeReplied && trigger.Outcome != v1.OutcomeNoReply {
					t.Errorf("presence rule %s: unknown outcome %q", rule.State, trigger.Outcome)
				}
			}
		}
		if _, ok := v1.AnimationSpecFor(rule.Animation); !ok {
			t.Errorf("presence rule %s references unknown animation %s", rule.State, rule.Animation)
		}
	}

	// Thinking and working must be distinguished by phase, not a shared run.progress trigger.
	thinkingTriggers, _ := v1.PresenceRuleFor(v1.PresenceThinking)
	workingTriggers, _ := v1.PresenceRuleFor(v1.PresenceWorking)
	if !hasPhaseTrigger(thinkingTriggers.EnterOn, v1.PhaseThinking) {
		t.Error("thinking must be entered by run.progress(phase=thinking)")
	}
	if !hasPhaseTrigger(workingTriggers.EnterOn, v1.PhaseToolCall) || !hasPhaseTrigger(workingTriggers.EnterOn, v1.PhaseToolResult) {
		t.Error("working must be entered by run.progress(phase=tool_call|tool_result)")
	}
	if hasPhaseTrigger(workingTriggers.EnterOn, v1.PhaseThinking) {
		t.Error("working must not be entered by the thinking phase")
	}

	// Reply semantics: message.processed(reply=false) means no update; reply=true means finished.
	silentRule, _ := v1.PresenceRuleFor(v1.PresenceSilent)
	doneRule, _ := v1.PresenceRuleFor(v1.PresenceDone)
	if !hasReplyTrigger(silentRule.EnterOn, false) {
		t.Error("silent must be entered by message.processed(reply=false)")
	}
	if !hasReplyTrigger(doneRule.EnterOn, true) {
		t.Error("done must be entered by message.processed(reply=true)")
	}
	if !hasOutcomeTrigger(doneRule.EnterOn, v1.OutcomeReplied) {
		t.Error("done must be entered by run.succeeded(outcome=replied)")
	}
	// run.succeeded and run.no_reply are mutually exclusive, preventing silent-to-done regressions.
	if hasOutcomeTrigger(silentRule.EnterOn, v1.OutcomeReplied) {
		t.Error("silent must not be entered by run.succeeded(replied)")
	}

	// Round silence is separate from presence and must not be an individual Agent trigger.
	if roundSilence := v1.RoundSilenceDisplay(); roundSilence.IndependentOfPresence != true || roundSilence.DisplayAnimation == "" {
		t.Errorf("round silence contract invalid: %+v", roundSilence)
	}
	if hasEventTrigger(silentRule.EnterOn, v1.EventRoundSilent) {
		t.Error("round.silent must not be an agent presence trigger")
	}
	if spec, ok := v1.AnimationSpecFor("gent.silent"); ok {
		for _, eventType := range spec.EnterOn {
			if eventType == v1.EventRoundSilent {
				t.Error("gent.silent animation must not claim round.silent as an agent state trigger; use also_used_by")
			}
		}
		if len(spec.AlsoUsedBy) == 0 || spec.AlsoUsedBy[0] != "round_silence" {
			t.Errorf("gent.silent should declare also_used_by round_silence, got %v", spec.AlsoUsedBy)
		}
	}

	// Priority order must cover all presence states and strictly increase from low to high.
	if len(v1.PresencePriority) != len(v1.PresenceStates) {
		t.Errorf("priority length %d != presence states %d", len(v1.PresencePriority), len(v1.PresenceStates))
	}
	for index, state := range v1.PresencePriority {
		if index > 0 && priorityIndex(state) <= priorityIndex(v1.PresencePriority[index-1]) {
			t.Errorf("priority must be strictly increasing at %s", state)
		}
	}
}

// TestRoundSilence checks silence derivation: silent only when all processed and no active or queued work.
func TestRoundSilence(t *testing.T) {
	if !v1.RoundSilence(10, map[string]int64{"a": 10, "b": 12}, 0, 0) {
		t.Error("all processed and idle should be silent")
	}
	if v1.RoundSilence(10, map[string]int64{"a": 10, "b": 9}, 0, 0) {
		t.Error("unprocessed participant must not be silent")
	}
	if v1.RoundSilence(10, map[string]int64{"a": 10}, 1, 0) {
		t.Error("active run must not be silent")
	}
	if v1.RoundSilence(10, map[string]int64{"a": 10}, 0, 2) {
		t.Error("queued work must not be silent")
	}
}

// TestAnimationParametersMatchStyles checks animation parameters against frontend stylesheets.
func TestAnimationParametersMatchStyles(t *testing.T) {
	root := repoRoot(t)
	var cssBuilder strings.Builder
	stylesDir := filepath.Join(root, "web", "src", "styles")
	if err := filepath.WalkDir(stylesDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".css") {
			cssBuilder.Write(readFile(t, path))
			cssBuilder.WriteByte('\n')
		}
		return nil
	}); err != nil {
		t.Fatalf("walk styles: %v", err)
	}
	css := cssBuilder.String()

	for _, spec := range v1.AnimationSpecs() {
		for _, name := range strings.Split(spec.Keyframes, " + ") {
			name = strings.TrimSpace(name)
			if name == "" || strings.Contains(name, "..") {
				continue
			}
			if !strings.Contains(css, name) {
				t.Errorf("%s: keyframes %q not found in styles", spec.ID, name)
			}
		}
		if spec.DurationMS == 0 {
			continue
		}
		if !containsDuration(css, spec.DurationMS) {
			t.Errorf("%s: duration %dms not found in styles", spec.ID, spec.DurationMS)
		}
		for _, delay := range spec.DelaysMS {
			if delay == 0 {
				continue
			}
			if !containsDuration(css, delay) {
				t.Errorf("%s: delay %dms not found in styles", spec.ID, delay)
			}
		}
		switch spec.Easing {
		case v1.EasingTokenBase, v1.EasingTokenSpring:
			if !strings.Contains(css, spec.Easing) {
				t.Errorf("%s: easing token %s missing from styles", spec.ID, spec.Easing)
			}
		case v1.EasingEase:
			// `ease` is the CSS default and is not always declared explicitly.
		default:
			if !strings.Contains(css, spec.Easing) {
				t.Errorf("%s: easing %q missing from styles", spec.ID, spec.Easing)
			}
		}
	}

	if !strings.Contains(css, "prefers-reduced-motion") {
		t.Error("styles must keep prefers-reduced-motion handling")
	}
	if !strings.Contains(css, `[data-motion="reduced"]`) {
		t.Error("styles must keep the manual reduced-motion switch")
	}
	for _, key := range []string{"asm0", "asm1", "asm2", "asm3", "face-pop", "mosaic-spin"} {
		if !strings.Contains(css, key) {
			t.Errorf("baseline animation %q missing", key)
		}
	}
}

// TestErrorCodeContract checks consistency of the error code table.
func TestErrorCodeContract(t *testing.T) {
	seen := map[v1.ErrorCode]bool{}
	for _, spec := range v1.ErrorSpecs() {
		if spec.Code == "" {
			t.Error("empty error code")
		}
		if seen[spec.Code] {
			t.Errorf("duplicate error code %s", spec.Code)
		}
		seen[spec.Code] = true
		if spec.HTTPStatus < 200 || spec.HTTPStatus > 599 {
			t.Errorf("%s: invalid http status %d", spec.Code, spec.HTTPStatus)
		}
		if !strings.HasPrefix(spec.MessageKey, "error.") {
			t.Errorf("%s: message key %q must be namespaced under error.", spec.Code, spec.MessageKey)
		}
		if spec.Description == "" {
			t.Errorf("%s: description required", spec.Code)
		}
		if !strings.Contains(strings.ToLower(string(spec.Code)), strings.ReplaceAll(string(spec.Code), ".", "-")) {
			t.Errorf("%s: code must be lowercase", spec.Code)
		}
	}
	// Error codes emitted by the reference implementation must all be registered.
	for _, code := range []v1.ErrorCode{
		v1.ErrWorkspaceScope, v1.ErrRoleRequired, v1.ErrAppNotAuthorized,
		v1.ErrElevationRequired, v1.ErrElevationExpired, v1.ErrAgentUsageDenied,
		v1.ErrInvalidArgument, v1.ErrForbidden,
	} {
		if !seen[code] {
			t.Errorf("decision code %s missing from error registry", code)
		}
	}
	if v1.Retryable(v1.ErrMachineOffline) != true {
		t.Error("machine_offline should be retryable once the machine returns")
	}
	// Unsupported endpoints must be distinguishable via structured details, not parsed human-readable text.
	// unsupported always includes operation_id; only reason=not_implemented adds phase.
	// Environment reasons such as streaming_unsupported must not fabricate a phase.
	keys := v1.DetailsKeysFor(v1.ErrUnsupported)
	if len(keys) != 1 || keys[0] != "operation_id" {
		t.Errorf("unsupported details_keys = %v, want [operation_id]", keys)
	}
	reasonKeys := v1.DetailsReasonKeys(v1.ErrUnsupported, v1.DetailsReasonNotImplemented)
	if len(reasonKeys) != 1 || reasonKeys[0] != "phase" {
		t.Errorf("unsupported reason=not_implemented keys = %v, want [phase]", reasonKeys)
	}
	if envKeys := v1.DetailsReasonKeys(v1.ErrUnsupported, v1.DetailsReasonStreamingUnsupported); len(envKeys) != 0 {
		t.Errorf("environment-type unsupported must not require extra keys, got %v", envKeys)
	}
	reasons := v1.DetailsReasonValues(v1.ErrUnsupported)
	if len(reasons) != 7 {
		t.Errorf("unsupported details_reason_values = %v", reasons)
	}
	for _, want := range []string{
		v1.DetailsReasonEmailNotConfigured, v1.DetailsReasonProviderNotConfigured,
		v1.DetailsReasonToolNotInstalled, v1.DetailsReasonToolVersionUnsupported,
		v1.DetailsReasonToolCapabilityUnsupported,
	} {
		if !containsString(reasons, want) {
			t.Errorf("unsupported must enumerate %s, got %v", want, reasons)
		}
	}
	entryFound := false
	for _, entry := range v1.ErrorSpecs() {
		if entry.Code == v1.ErrUnsupported {
			entryFound = true
			if len(entry.DetailsKeys) != 1 || entry.DetailsKeys[0] != "operation_id" {
				t.Errorf("codes.json entry for unsupported must expose details_keys [operation_id], got %v", entry.DetailsKeys)
			}
			if len(entry.DetailsReasonValues) != 7 {
				t.Errorf("codes.json entry for unsupported must expose details_reason_values, got %v", entry.DetailsReasonValues)
			}
			if len(entry.DetailsReasonKeys[v1.DetailsReasonNotImplemented]) != 1 {
				t.Errorf("codes.json entry for unsupported must expose details_reason_keys, got %v", entry.DetailsReasonKeys)
			}
		}
	}
	if !entryFound {
		t.Error("unsupported must appear in the generated error code table")
	}

	if v1.Retryable(v1.ErrResultUnknown) {
		t.Error("operation_result_unknown must not be blindly retried")
	}
}

// TestPermissionMatrix checks permission point categories and minimum role requirements.
func TestPermissionMatrix(t *testing.T) {
	byCategory := map[v1.PermissionCategory]int{}
	for _, spec := range v1.PermissionSpecs() {
		byCategory[spec.Category]++
		if _, ok := v1.PermissionSpecFor(spec.Point); !ok {
			t.Errorf("%s: lookup failed", spec.Point)
		}
		if !strings.HasPrefix(string(spec.Point), string(spec.Category)+".") &&
			!(spec.Category == v1.CategoryAppDelivery && strings.HasPrefix(string(spec.Point), "app.")) &&
			!(spec.Category == v1.CategoryAppOps && strings.HasPrefix(string(spec.Point), "app.")) &&
			!(spec.Category == v1.CategoryWorkspaceAdmin && strings.HasPrefix(string(spec.Point), "workspace.")) &&
			!(spec.Category == v1.CategoryInfrastructure && strings.HasPrefix(string(spec.Point), "infra.")) {
			t.Errorf("%s: point namespace does not match category %s", spec.Point, spec.Category)
		}
		if !v1.RoleSatisfies(spec.MinUserRole, spec.MinUserRole) {
			t.Errorf("%s: minimum role %s does not satisfy itself", spec.Point, spec.MinUserRole)
		}
	}
	for _, category := range v1.PermissionCategories {
		if byCategory[category] == 0 {
			t.Errorf("category %s has no permission points", category)
		}
	}
	if len(v1.PermissionPoints()) != len(v1.PermissionSpecs()) {
		t.Error("permission point list must be unique and complete")
	}
	// The grant ceiling matches the direct-action ceiling: members cannot self-grant admin points.
	memberGrantable := v1.PresetPermissionPoints(v1.RoleMember)
	for _, point := range memberGrantable {
		spec, ok := v1.PermissionSpecFor(point)
		if !ok || spec.MinUserRole != v1.RoleMember {
			t.Errorf("member must not be able to self-grant %s", point)
		}
	}
	if len(v1.PresetPermissionPoints(v1.RoleSuperAdmin)) != len(v1.PermissionPoints()) {
		t.Error("superadmin must be able to grant every point")
	}
	if len(memberGrantable) >= len(v1.PermissionPoints()) {
		t.Error("member grant ceiling must be narrower than the full point set")
	}
}

// TestOpenAPIContract checks that cross-module API contract rules are declared, not just resource fields.
func TestOpenAPIContract(t *testing.T) {
	root := repoRoot(t)
	doc := readFile(t, filepath.Join(root, "contracts", "api", "v1", "openapi.yaml"))
	var spec map[string]any
	if err := yaml.Unmarshal(doc, &spec); err != nil {
		t.Fatalf("decode openapi: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Errorf("openapi version = %v, want 3.1.0", spec["openapi"])
	}
	info, _ := spec["info"].(map[string]any)
	if info["version"] != "v1" {
		t.Errorf("api version = %v, want v1", info["version"])
	}
	servers, _ := spec["servers"].([]any)
	if len(servers) == 0 {
		t.Fatal("servers required")
	}
	if server, _ := servers[0].(map[string]any); server["url"] != "/api/v1" {
		t.Errorf("server url = %v, want /api/v1", server["url"])
	}

	components, _ := spec["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	if _, ok := schemas["ErrorResponse"]; !ok {
		t.Error("components.schemas.ErrorResponse required")
	}
	responses, _ := components["responses"].(map[string]any)
	errResp, _ := responses["Error"].(map[string]any)
	if errResp == nil {
		t.Fatal("components.responses.Error required")
	}
	errContent, _ := errResp["content"].(map[string]any)
	appJSON, _ := errContent["application/json"].(map[string]any)
	errSchema, _ := appJSON["schema"].(map[string]any)
	errRef, _ := errSchema["$ref"].(string)
	if !strings.HasSuffix(errRef, "ErrorResponse") {
		t.Errorf("error response schema = %v, want ErrorResponse", errRef)
	}
	params, _ := components["parameters"].(map[string]any)
	if _, ok := params["IdempotencyKey"]; !ok {
		t.Error("Idempotency-Key parameter required")
	}
	if _, ok := components["securitySchemes"].(map[string]any)["bearerAuth"]; !ok {
		t.Error("bearerAuth security scheme required")
	}

	paths, _ := spec["paths"].(map[string]any)
	operationIDs := map[string]string{}
	for path, raw := range paths {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s: path item must be an object", path)
		}
		pathParams, _ := item["parameters"].([]any)
		hasWorkspaceParam := false
		for _, p := range pathParams {
			if param, ok := p.(map[string]any); ok {
				if ref, _ := param["$ref"].(string); strings.HasSuffix(ref, "WorkspaceID") {
					hasWorkspaceParam = true
				}
			}
		}
		if strings.Contains(path, "{workspace_id}") && !hasWorkspaceParam {
			t.Errorf("%s: workspace path must declare WorkspaceID parameter ref", path)
		}
		for method, rawOp := range item {
			switch method {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			op, ok := rawOp.(map[string]any)
			if !ok {
				t.Fatalf("%s %s: operation must be an object", method, path)
			}
			id, _ := op["operationId"].(string)
			if id == "" {
				t.Errorf("%s %s: operationId required", method, path)
			}
			if previous, dup := operationIDs[id]; dup {
				t.Errorf("%s %s: duplicate operationId %s (also %s)", method, path, id, previous)
			}
			operationIDs[id] = method + " " + path
			opResponses, _ := op["responses"].(map[string]any)
			if _, ok := opResponses["default"]; !ok {
				t.Errorf("%s %s: default error response required", method, path)
			}
			if len(opResponses) < 2 {
				t.Errorf("%s %s: needs success and error responses", method, path)
			}
			if method != "get" {
				found := false
				for _, p := range append(pathParams, operationParams(op)...) {
					param, ok := p.(map[string]any)
					if !ok {
						continue
					}
					if ref, _ := param["$ref"].(string); strings.HasSuffix(ref, "IdempotencyKey") {
						found = true
					}
				}
				if !found {
					t.Errorf("%s %s: mutating operation must accept Idempotency-Key", method, path)
				}
			}
		}
	}
	for _, required := range []string{
		"getMeta", "streamEvents", "listEvents", "createAgent", "updateAgent",
		"createTopic", "postMessage", "endRound", "getRun", "decideOperation",
		"createConnectToken", "saveAppEnvConfig", "createRelease", "retryFailedTargets",
		"getStatsOverview",
	} {
		if _, ok := operationIDs[required]; !ok {
			t.Errorf("required operation %s missing from API contract", required)
		}
	}

	// Meta, like ErrorResponse, must reference the generated schema to avoid separate server and frontend type definitions.
	meta, _ := schemas["Meta"].(map[string]any)
	metaRef, _ := meta["$ref"].(string)
	if !strings.HasSuffix(metaRef, "meta.schema.json") {
		t.Errorf("Meta component must reference the generated meta schema, got %v", metaRef)
	}

	// EventEnvelope must reference the generated schema to prevent definition drift.
	envelope, _ := schemas["EventEnvelope"].(map[string]any)
	description, _ := envelope["description"].(string)
	if !strings.Contains(description, "contracts/schema/v1/event-envelope.schema.json") {
		t.Error("EventEnvelope must reference the generated schema file")
	}
}

func operationParams(op map[string]any) []any {
	params, _ := op["parameters"].([]any)
	return params
}

func mustJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	return out
}

func containsDuration(css string, ms int) bool {
	seconds := float64(ms) / 1000
	plain := strconv.FormatFloat(seconds, 'f', -1, 64)
	short := strings.TrimPrefix(plain, "0")
	if strings.Contains(css, short+"s") || strings.Contains(css, plain+"s") {
		return true
	}
	if strings.Contains(css, fmt.Sprintf("%dms", ms)) {
		return true
	}
	return false
}

func hasPhaseTrigger(triggers []v1.PresenceTrigger, phase v1.RunPhase) bool {
	for _, trigger := range triggers {
		if trigger.Event == v1.EventRunProgress && trigger.Phase == phase {
			return true
		}
	}
	return false
}

func hasReplyTrigger(triggers []v1.PresenceTrigger, reply bool) bool {
	for _, trigger := range triggers {
		if trigger.Event == v1.EventMessageProcessed && trigger.Reply != nil && *trigger.Reply == reply {
			return true
		}
	}
	return false
}

func hasOutcomeTrigger(triggers []v1.PresenceTrigger, outcome v1.RunOutcome) bool {
	for _, trigger := range triggers {
		if trigger.Event == v1.EventRunSucceeded && trigger.Outcome == outcome {
			return true
		}
	}
	return false
}

func hasEventTrigger(triggers []v1.PresenceTrigger, event v1.EventType) bool {
	for _, trigger := range triggers {
		if trigger.Event == event {
			return true
		}
	}
	return false
}

func priorityIndex(state v1.PresenceState) int {
	for index, candidate := range v1.PresencePriority {
		if candidate == state {
			return index
		}
	}
	return -1
}

func stringsOf[T ~string](values []T) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, string(value))
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, value := range list {
		if value == want {
			return true
		}
	}
	return false
}
