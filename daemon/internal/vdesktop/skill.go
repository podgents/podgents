package vdesktop

import (
	_ "embed"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

//go:embed skill/SKILL.md
var skillMarkdown string

// RunSkill returns the embedded virtual-desktop skill delivered only while enabled on the machine.
func RunSkill() v1.RunSkill {
	return v1.RunSkill{
		Name:    "virtual-desktop",
		Content: strings.TrimSpace(strings.ReplaceAll(skillMarkdown, "\r\n", "\n")),
	}
}
