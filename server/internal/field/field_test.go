package field

import (
	"encoding/json"
	"testing"
)

func definition(fieldType string, options ...string) Definition {
	return Definition{ID: "f1", Key: "team", FieldType: fieldType, Options: options}
}

func TestValidateValueByType(t *testing.T) {
	if _, err := validateValue(definition("text"), json.RawMessage(`"订单"`)); err != nil {
		t.Errorf("text value rejected: %v", err)
	}
	if _, err := validateValue(definition("text"), json.RawMessage(`12`)); err == nil {
		t.Error("text field must reject numbers")
	}
	if _, err := validateValue(definition("number"), json.RawMessage(`42.5`)); err != nil {
		t.Errorf("number value rejected: %v", err)
	}
	if _, err := validateValue(definition("number"), json.RawMessage(`"42"`)); err == nil {
		t.Error("number field must reject strings")
	}
	if _, err := validateValue(definition("date"), json.RawMessage(`"2026-11-01"`)); err != nil {
		t.Errorf("date value rejected: %v", err)
	}
	if _, err := validateValue(definition("date"), json.RawMessage(`"2026-13-01"`)); err == nil {
		t.Error("invalid date must be rejected")
	}
	if _, err := validateValue(definition("select", "订单", "用户"), json.RawMessage(`"订单"`)); err != nil {
		t.Errorf("select value rejected: %v", err)
	}
	if _, err := validateValue(definition("select", "订单", "用户"), json.RawMessage(`"其他"`)); err == nil {
		t.Error("select value outside options must be rejected")
	}
	long := make([]rune, 2001)
	for i := range long {
		long[i] = 'a'
	}
	raw, _ := json.Marshal(string(long))
	if _, err := validateValue(definition("text"), raw); err == nil {
		t.Error("over-long text must be rejected")
	}
}

func TestValidateOptions(t *testing.T) {
	if err := validateOptions("select", nil); err == nil {
		t.Error("select without options must be rejected")
	}
	if err := validateOptions("text", []string{"x"}); err == nil {
		t.Error("non-select field must not carry options")
	}
	if err := validateOptions("select", []string{"a", "b"}); err != nil {
		t.Errorf("valid select rejected: %v", err)
	}
	if got := normalizeOptions([]string{" a ", "", "a", "b"}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("normalizeOptions = %v, want [a b]", got)
	}
}

func TestValidateWrite(t *testing.T) {
	valid := Write{ResourceKind: "topic", Key: "owner_team", Label: "负责团队", FieldType: "select", Options: []string{"订单"}}
	if err := validateWrite(&valid); err != nil {
		t.Fatalf("valid definition rejected: %v", err)
	}
	cases := map[string]Write{
		"unknown resource kind":    {ResourceKind: "unknown", Key: "k", Label: "x", FieldType: "text"},
		"unwired project resource": {ResourceKind: "project", Key: "k", Label: "x", FieldType: "text"},
		"unwired app resource":     {ResourceKind: "app", Key: "k", Label: "x", FieldType: "text"},
		"unwired machine resource": {ResourceKind: "machine", Key: "k", Label: "x", FieldType: "text"},
		"bad key":                  {ResourceKind: "topic", Key: "Owner-Team", Label: "x", FieldType: "text"},
		"unknown type":             {ResourceKind: "topic", Key: "k", Label: "x", FieldType: "json"},
		"empty label":              {ResourceKind: "topic", Key: "k", Label: " ", FieldType: "text"},
		"select without options":   {ResourceKind: "topic", Key: "k", Label: "x", FieldType: "select"},
	}
	for name, input := range cases {
		candidate := input
		if err := validateWrite(&candidate); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
}
