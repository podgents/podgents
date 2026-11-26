// Package contractgen generates language-agnostic JSON Schema and JSON data from the Go contracts in contracts/go/v1.
// The Go types and constants are the single source of truth; generated artifacts must be committed, and tests verify that files in the repo match fresh generation output.
package contractgen

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/invopop/jsonschema"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func Render() (map[string][]byte, error) {
	targets := map[string][]byte{}

	envelopeSchema, err := namedSchema(newReflector().Reflect(&v1.EventEnvelope{}), "EventEnvelope", "event-envelope")
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "event-envelope.schema.json")] = envelopeSchema

	payloadSchema, err := payloadsSchema()
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "event-payloads.schema.json")] = payloadSchema

	eventTypes, err := marshalIndent(eventTypeIndex())
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "event-types.json")] = eventTypes
	targets[filepath.Join("contracts", "ts", "v1", "event-payload-map.ts")] = tsPayloadMap()

	metaSchema, err := namedSchema(newReflector().Reflect(&v1.InstanceMeta{}), "InstanceMeta", "meta")
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "meta.schema.json")] = metaSchema

	errorSchema, err := namedSchema(newReflector().Reflect(&v1.APIError{}), "APIError", "api-error")
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "api-error.schema.json")] = errorSchema

	codes, err := marshalIndent(v1.ErrorSpecs())
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "errors", "v1", "codes.json")] = codes

	permissions, err := marshalIndent(map[string]any{
		"categories":  v1.PermissionCategories,
		"permissions": v1.PermissionSpecs(),
		"roles":       []v1.UserRole{v1.RoleSuperAdmin, v1.RoleAdmin, v1.RoleMember},
	})
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "permissions", "v1", "permissions.json")] = permissions

	presence, err := marshalIndent(map[string]any{
		"presence_states": v1.PresenceStates,
		"priority":        v1.PresencePriority,
		"rules":           v1.PresenceRules(),
		"round_silence":   v1.RoundSilenceDisplay(),
	})
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "animation", "v1", "presence-map.json")] = presence

	animations, err := marshalIndent(map[string]any{
		"animations":     v1.AnimationSpecs(),
		"reduced_motion": v1.ReducedMotion(),
		"easing_tokens":  map[string]string{"ease": v1.EasingTokenBase, "spring": v1.EasingTokenSpring},
	})
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "animation", "v1", "animations.json")] = animations

	states, err := marshalIndent(map[string]any{
		"run":             transitionTable(v1.RunStates, v1.CanTransitionRun),
		"message":         transitionTable(v1.MessageStates, v1.CanTransitionMessage),
		"round":           transitionTable(v1.RoundStates, v1.CanTransitionRound),
		"operation":       transitionTable(v1.OperationStates, v1.CanTransitionOperation),
		"release":         transitionTable(v1.ReleaseStates, v1.CanTransitionRelease),
		"target":          transitionTable(v1.TargetStates, v1.CanTransitionTarget),
		"cluster":         transitionTable(v1.ClusterStates, v1.CanTransitionCluster),
		"node":            transitionTable(v1.NodeStates, v1.CanTransitionNode),
		"infra_operation": transitionTable(v1.InfraOperationStates, v1.CanTransitionInfraOperation),
		"build":           transitionTable(v1.BuildStates, v1.CanTransitionBuild),
	})
	if err != nil {
		return nil, err
	}
	targets[filepath.Join("contracts", "schema", "v1", "state-transitions.json")] = states

	return targets, nil
}

func newReflector() *jsonschema.Reflector {
	reflector := &jsonschema.Reflector{
		DoNotReference:             false,
		ExpandedStruct:             true,
		RequiredFromJSONSchemaTags: false,
	}
	reflector.Namer = func(t reflect.Type) string { return t.Name() }
	return reflector
}

// payloadsSchema builds a payload index keyed by event type while keeping each payload's JSON Schema.
func payloadsSchema() ([]byte, error) {
	reflector := newReflector()
	defs := map[string]any{}
	index := map[string]any{}
	for _, eventType := range v1.EventTypes() {
		payload, ok := v1.PayloadFor(eventType)
		if !ok {
			return nil, fmt.Errorf("event %s has no payload", eventType)
		}
		schema := reflector.Reflect(payload)
		schemaBytes, err := json.Marshal(schema)
		if err != nil {
			return nil, err
		}
		var schemaValue any
		if err := json.Unmarshal(schemaBytes, &schemaValue); err != nil {
			return nil, err
		}
		name := schemaName(payload)
		object, _ := schemaValue.(map[string]any)
		// Nested $defs must be hoisted to the root, otherwise #/$defs/<Type> refs cannot resolve after merging.
		if nested, ok := object["$defs"].(map[string]any); ok {
			delete(object, "$defs")
			for nestedName, nestedSchema := range nested {
				if nestedObject, ok := nestedSchema.(map[string]any); ok {
					// Drop the child schema's own $id so #/$defs/... refs do not resolve relative to the child schema.
					delete(nestedObject, "$id")
					nestedObject["title"] = nestedName
				}
				defs[nestedName] = nestedSchema
			}
		}
		delete(object, "$id")
		object["title"] = name
		defs[name] = object
		index[string(eventType)] = map[string]any{
			"payload":          "#/$defs/" + name,
			"required_subject": v1.RequiredSubject(eventType),
		}
	}
	// The root references every payload via oneOf: a valid JSON Schema (a payload must be one of them)
	// that also lets TypeScript generators expand all interfaces.
	oneOf := make([]any, 0, len(index))
	for _, eventType := range v1.EventTypes() {
		payload, _ := v1.PayloadFor(eventType)
		oneOf = append(oneOf, map[string]any{"$ref": "#/$defs/" + schemaName(payload)})
	}
	root := map[string]any{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"$id":         "https://podgents.dev/contracts/schema/v1/event-payloads.schema.json",
		"title":       "EventPayloads",
		"$defs":       defs,
		"oneOf":       oneOf,
		"event_types": index,
	}
	return marshalIndent(root)
}

func eventTypeIndex() []map[string]any {
	out := make([]map[string]any, 0, len(v1.EventTypes()))
	for _, eventType := range v1.EventTypes() {
		out = append(out, map[string]any{
			"type":             eventType,
			"required_subject": v1.RequiredSubject(eventType),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["type"].(v1.EventType) < out[j]["type"].(v1.EventType)
	})
	return out
}

func transitionTable[T ~string](states []T, can func(from, to T) bool) map[string][]T {
	table := make(map[string][]T, len(states))
	for _, from := range states {
		allowed := []T{}
		for _, to := range states {
			if from != to && can(from, to) {
				allowed = append(allowed, to)
			}
		}
		table[string(from)] = allowed
	}
	return table
}

func schemaName(payload any) string {
	return reflect.TypeOf(payload).Elem().Name()
}

func namedSchema(schema *jsonschema.Schema, title, id string) ([]byte, error) {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	object["$id"] = "https://podgents.dev/contracts/schema/v1/" + id
	object["title"] = title
	return marshalIndent(object)
}

// tsPayloadMap generates the TypeScript event-type-to-payload-type map so the frontend can narrow types when consuming SSE frames.
func tsPayloadMap() []byte {
	var builder strings.Builder
	builder.WriteString("// Code generated by contracts/go/cmd/contractgen. DO NOT EDIT.\n")
	builder.WriteString("// Maps each event type to its payload type so the client can narrow on `type`.\n\n")
	builder.WriteString("import type { EventEnvelope } from \"./event-envelope\";\n")
	builder.WriteString("import type {\n")
	for _, eventType := range v1.EventTypes() {
		payload, _ := v1.PayloadFor(eventType)
		builder.WriteString("  " + schemaName(payload) + ",\n")
	}
	builder.WriteString("} from \"./event-payloads\";\n\n")
	builder.WriteString("export interface EventPayloadByType {\n")
	for _, eventType := range v1.EventTypes() {
		payload, _ := v1.PayloadFor(eventType)
		builder.WriteString("  \"" + string(eventType) + "\": " + schemaName(payload) + ";\n")
	}
	builder.WriteString("}\n\n")
	builder.WriteString("export type AnyEventEnvelope = {\n")
	builder.WriteString("  [T in keyof EventPayloadByType]: Omit<EventEnvelope, \"type\" | \"payload\"> & {\n")
	builder.WriteString("    type: T;\n")
	builder.WriteString("    payload: EventPayloadByType[T];\n")
	builder.WriteString("  };\n")
	builder.WriteString("}[keyof EventPayloadByType];\n\n")
	builder.WriteString("export type EventEnvelopeOf<T extends keyof EventPayloadByType> = Extract<AnyEventEnvelope, { type: T }>;\n")
	return []byte(builder.String())
}

func marshalIndent(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
