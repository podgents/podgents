package vdesktop

import (
	_ "embed"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

//go:embed skill/SKILL.md
var skillMarkdown string

//go:embed skill/SKILL_REMOTE.md
var remoteSkillMarkdown string

// RunSkill returns the embedded virtual-desktop skill delivered when a local virtual desktop is active.
func RunSkill() v1.RunSkill {
	return v1.RunSkill{
		Name:    "virtual-desktop",
		Content: strings.TrimSpace(strings.ReplaceAll(skillMarkdown, "\r\n", "\n")),
	}
}

// RemoteRunSkill returns the embedded virtual-desktop skill delivered when a Bot uses the remote pool.
func RemoteRunSkill() v1.RunSkill {
	return v1.RunSkill{
		Name:    "virtual-desktop",
		Content: strings.TrimSpace(strings.ReplaceAll(remoteSkillMarkdown, "\r\n", "\n")),
	}
}
