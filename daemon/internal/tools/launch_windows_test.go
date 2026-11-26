//go:build windows

package tools

import "testing"

// TestUnsafeBatchArgument covers which arguments cmd.exe would reinterpret: quoted arguments
// keep separators literal, while unquoted ones turn them into operators.
func TestUnsafeBatchArgument(t *testing.T) {
	tests := []struct {
		value string
		want  string
	}{
		{"plain", ""},
		{"a b", ""},
		{`C:\Program Files (x86)\nodejs\tool.cmd`, ""},
		{`C:\tools\a&b.cmd`, "a command separator"},
		{"a b&c", ""},
		{"a&b", "a command separator"},
		{"a|b", "a command separator"},
		{"100%", "a percent sign"},
		{"a\nb", "a line break"},
		{`a"b`, "a double quote"},
		{"a^b", "a caret"},
	}
	for _, test := range tests {
		if got := unsafeBatchArgument(test.value); got != test.want {
			t.Fatalf("unsafeBatchArgument(%q) = %q, want %q", test.value, got, test.want)
		}
	}
}
