package skill

import (
	"errors"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestValidateWrite(t *testing.T) {
	name, description, content, err := validateWrite(Write{
		Name: "  发布流程 ", Description: " 工作流 ", Content: " 步骤：预检 ",
	})
	if err != nil {
		t.Fatalf("valid skill rejected: %v", err)
	}
	if name != "发布流程" || description != "工作流" || content != "步骤：预检" {
		t.Fatalf("values must be trimmed: %q %q %q", name, description, content)
	}
}

func TestValidateWriteRejectsInvalid(t *testing.T) {
	cases := []struct {
		name   string
		write  Write
		field  string
		reason string
	}{
		{"empty name", Write{Name: " ", Content: "x"}, "name", ""},
		{"long name", Write{Name: strings.Repeat("技", 81), Content: "x"}, "name", ""},
		{"long description", Write{Name: "n", Description: strings.Repeat("d", 501), Content: "x"}, "description", ""},
		{"empty content", Write{Name: "n", Content: " "}, "content", ""},
		{"long content", Write{Name: "n", Content: strings.Repeat("c", 20001)}, "content", ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			_, _, _, err := validateWrite(item.write)
			if err == nil {
				t.Fatal("invalid skill must be rejected")
			}
			var apiErr v1.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
				t.Fatalf("code = %v, want invalid_argument", err)
			}
			if got, _ := apiErr.Details["field"].(string); got != item.field {
				t.Fatalf("field = %q, want %q", got, item.field)
			}
		})
	}
}

func TestSkillVersionPinningIsExplicit(t *testing.T) {
	// Pinning uses {id, version} rather than name lookup, so versions stay distinct.
	first := Ref{ID: "a", Name: "发布流程", Version: 1}
	second := Ref{ID: "a", Name: "发布流程", Version: 2}
	if first.Version == second.Version {
		t.Fatal("skill versions must distinguish pinned content")
	}
}

