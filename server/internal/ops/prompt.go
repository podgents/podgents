package ops

import (
	"fmt"
	"strings"
)

func buildIncidentTitle(p dispatchParams) string {
	target := nonEmpty(p.ObjectName, p.ObjectID)
	if p.Alert != nil {
		return fmt.Sprintf("[Auto-Ops] %s · %s", p.Alert.RuleName, target)
	}
	return fmt.Sprintf("[Patrol] %s (%s)", target, p.ObjectKind)
}

func buildIncidentPrompt(p dispatchParams, granted []string) string {
	var b strings.Builder
	target := nonEmpty(p.ObjectName, p.ObjectID)
	if p.Alert != nil {
		b.WriteString("## Autonomous Alert Handling\n\n")
		fmt.Fprintf(&b, "- **Object**: `%s` · **%s** (`%s`)\n", p.ObjectKind, target, p.ObjectID)
		fmt.Fprintf(&b, "- **Alert Rule**: %s (`%s`)\n", p.Alert.RuleName, strings.ToUpper(p.Alert.Severity))
		if p.Alert.MetricName != "" {
			fmt.Fprintf(&b, "- **Metric**: `%s` (%s %s %s)\n",
				p.Alert.MetricName, formatFloat(p.Alert.TriggerValue), p.Alert.Operator, formatFloat(p.Alert.Threshold))
		}
		if p.Alert.Summary != "" {
			fmt.Fprintf(&b, "- **Summary**: %s\n", p.Alert.Summary)
		}
		fmt.Fprintf(&b, "- **Alert Event ID**: `%s`\n", p.Alert.EventID)
	} else {
		b.WriteString("## Autonomous Health Patrol\n\n")
		fmt.Fprintf(&b, "- **Object**: `%s` · **%s** (`%s`)\n", p.ObjectKind, target, p.ObjectID)
		if p.ManualNote != "" {
			fmt.Fprintf(&b, "- **Focus**: %s\n", p.ManualNote)
		}
	}

	fmt.Fprintf(&b, "- **Autonomy Mode**: `%s`\n", p.Assignment.AutonomyMode)
	if len(granted) > 0 {
		fmt.Fprintf(&b, "- **Pre-granted Autonomous Permissions**: `%s`\n", strings.Join(granted, "`, `"))
	} else {
		b.WriteString("- **Pre-granted Autonomous Permissions**: none (mutating operations will require approval)\n")
	}
	if p.Assignment.Note != "" {
		fmt.Fprintf(&b, "- **Runbook / Guardrails**: %s\n", p.Assignment.Note)
	}

	b.WriteString("\n### Instructions\n")
	if p.Assignment.AutonomyMode == AutonomyObserve {
		b.WriteString("1. Investigate the object's health, metrics, logs, and recent changes in read-only mode.\n")
		b.WriteString("2. Non-read-only API mutations and SSH/PodExec sessions are enforced as blocked in `observe` mode.\n")
		b.WriteString("3. Reply with a concise diagnosis and recommended remediation steps.\n")
	} else {
		b.WriteString("1. Investigate the object's status, logs, metrics, and recent changes.\n")
		b.WriteString("2. For operations within your pre-granted permissions, execute safe remediation directly without waiting for confirmation.\n")
		b.WriteString("3. Verify health after remediation and reply with a concise summary covering: root cause, actions executed, and current state.\n")
	}
	return b.String()
}
