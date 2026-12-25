package tools

import (
	"strings"
)

// capabilitiesFor builds the capability matrix from mechanisms actually exposed by the current version.
// Version numbers in notes refer to the probed version so acceptance records can cite them.
func capabilitiesFor(tool Tool, help, version string, codexSkills codexSkillProbe) []Capability {
	readable := strings.Contains(help, "--") && len(help) > 40
	if !readable {
		return unsupportedCapabilities("无法读取 --help")
	}
	// Text-mode tools: only "single run + plain-text output" is wired up; there are no structured events, usage, or append entry points.
	// These tools still run, but the capability matrix must honestly state what is not wired up and must not infer from strings in --help.
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolACP {
		if (tool == Antigravity || tool == CommandCode || tool == Crush) && !strings.Contains(strings.ToLower(help), "acp") {
			return unsupportedCapabilities("当前版本未暴露 acp 子命令")
		}
		// ACP provides structured message/tool/usage notifications and session resume; model selection and in-app injection also go through protocol methods.
		appendCap := Capability{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "ACP 没有轮次内追加入口（session/prompt 是一次完整轮次）"}
		if tool == Kiro {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP _session/steer 扩展支持运行中追加"}
		} else if tool == Grok {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP _x.ai/interject 扩展支持运行中追加"}
		} else if tool == Antigravity {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP 并发 session/prompt 支持运行中追加"}
		}
		resumeNote := "ACP session/load 续接同一会话"
		switch tool {
		case Kimi, Hermes, Reasonix, ZeroClaw, Antigravity, CommandCode, MistralVibe, Crush:
			resumeNote = "ACP session/resume 续接同一会话"
		}
		modelCap := Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_model"}
		switch tool {
		case QwenPaw, MiniMaxCode, ZeroClaw:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: "该工具 ACP 实现不支持 session/set_model 动态切模型"}
		case Goose:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model）"}
		case Antigravity:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model / thought_level）"}
		case CommandCode:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model / effort）"}
		case Crush:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model / reasoning_effort）"}
		case MistralVibe:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: "vibe-acp 的 model / thinking 配置会改写用户全局默认配置，暂不支持动态切模型"}
		}
		mcpCap := Capability{Name: CapabilityMCP, Status: StatusSupported, Note: "session/new 的 mcpServers（HTTP 传输）"}
		if tool == ZeroClaw {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "zeroclaw ACP 不支持 mcpServers 注入"}
		} else if tool == Cline {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "cline ACP 当前未接入 mcpServers 注入"}
		}
		usageCap := Capability{Name: CapabilityUsageReport, Status: StatusSupported, Note: "session/update 的 usage 通知（工具不报时为缺失）"}
		if tool == Cline {
			usageCap = Capability{Name: CapabilityUsageReport, Status: StatusUnsupported, Note: "cline ACP 当前不通过 usage_update 或 PromptResponse 上报 Token 用量"}
		} else if tool == Antigravity || tool == CommandCode || tool == MistralVibe {
			usageCap = Capability{Name: CapabilityUsageReport, Status: StatusSupported, Note: "session/prompt 结果与 usage_update 含用量"}
		}
		skills := Capability{Name: CapabilitySkills, Status: StatusUnsupported, Note: "当前协议未确认原生技能机制"}
		switch tool {
		case Gemini:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 gemini skills；项目 .gemini/skills、全局 ~/.gemini/skills"}
		case Antigravity:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "工作目录 .agents/skills 与全局 ~/.gemini/antigravity-cli/skills 自动发现"}
		case Cline:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 cline skills；项目 .cline/skills、全局 ~/.cline/skills"}
		case Kilo:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 kilo skills；项目 .kilo/skills、全局 ~/.kilo/skills"}
		case Goose:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 goose skills；项目 .agents/skills、全局 ~/.agents/skills"}
		case CommandCode:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 command-code skills；项目 .commandcode/skills、全局 ~/.commandcode/skills"}
		case MistralVibe:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 mistral-vibe skills；项目 .vibe/skills、全局 ~/.vibe/skills"}
		case Crush:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 crush skills；项目 .crush/skills、全局 ~/.config/crush/skills"}
		}
		return []Capability{
			appendCap,
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: resumeNote},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "session/update 的 tool_call / tool_call_update 通知"},
			usageCap,
			modelCap,
			mcpCap,
			skills,
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolOpenCode {
		mcpCap := Capability{Name: CapabilityMCP, Status: StatusSupported, Note: "通过 OPENCODE_CONFIG_CONTENT 注入 HTTP MCP 服务"}
		if tool == DevEco {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "DevEco CLI 暂不支持动态 MCP 注入"}
		}
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "一次 run 是一条完整轮次，没有运行中追加"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--session <id> 续接同一会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "NDJSON 的 tool_use 事件含调用与状态"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "step_finish 含该步 input/output/cache"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--model；--variant 控制思考强度"},
			mcpCap,
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolOpenClaw {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "单次 agent 调用，无追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--session-id 续接"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "支持 tool_use / tool_result 事件解析"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "meta.agentMeta.usage 报告 input/output/cache token"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--agent <id> 选择预注册 Agent；--thinking 控制思考强度"},
			{Name: CapabilityMCP, Status: StatusUnsupported, Note: "MCP 注入未接入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolCopilot {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "单次执行模式，无运行中追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--resume <sessionId> 续接同一会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "--output-format json 的 toolRequests / tool.execution_complete 事件"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "assistant.usage 事件含 input/output/cache token"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--model；--reasoning-effort 控制思考强度"},
			{Name: CapabilityMCP, Status: StatusSupported, Note: "--additional-mcp-config 注入受管 MCP 服务"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolDSH {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "stdio 单轮 execute 请求，无运行中追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "execute 请求 resume_session_id 续接会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "stdio v2 tool_use / tool_result 事件"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "stdio v2 usage / turn_completed 事件含 token 用量"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "execute 请求 model 与 reasoning_effort"},
			{Name: CapabilityMCP, Status: StatusSupported, Note: "execute 请求 mcp_servers 注入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolText {
		note := "未接入该工具的结构化协议（多为 ACP）：按单次执行与纯文本输出运行"
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: note},
			{Name: CapabilityResumeSession, Status: StatusUnsupported, Note: note + "，续接参数未接入"},
			{Name: CapabilityToolEvents, Status: StatusUnsupported, Note: note},
			{Name: CapabilityUsageReport, Status: StatusUnsupported, Note: note},
			{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: note + "，模型参数未接入"},
			{Name: CapabilityMCP, Status: StatusUnsupported, Note: note + "，MCP 注入未接入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: note + "，技能机制未接入"},
		}
	}
	has := func(tokens ...string) bool {
		for _, token := range tokens {
			if !strings.Contains(help, token) {
				return false
			}
		}
		return true
	}
	note := func(value string) string {
		return value + "（核验版本 " + version + "）"
	}
	result := make([]Capability, 0, len(CapabilityNames))
	add := func(name CapabilityName, status CapabilityStatus, detail string) {
		result = append(result, Capability{Name: name, Status: status, Note: detail})
	}
	switch tool {
	case ClaudeCode:
		if has("--input-format", "stream-json") {
			add(CapabilityAppendInput, StatusSupported, note("stream-json 输入，可向运行中会话写入 user 消息"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 --input-format stream-json"))
		}
		if has("--resume") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <session-id>"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 --resume"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 的 assistant/user 事件含 tool_use/tool_result"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage 与 total_cost_usd"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model；--effort 控制思考强度"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("claude mcp 与 --mcp-config"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 配置入口"))
		}
		if has("--disable-slash-commands") || has("--plugin-dir") {
			add(CapabilitySkills, StatusSupported, note("工作目录 .claude/skills 自动发现；--disable-slash-commands、--settings skillOverrides 控制启用范围"))
		} else {
			add(CapabilitySkills, StatusUnsupported, note("当前版本未暴露原生 skills 机制"))
		}
	case Codex:
		// app-server (JSON-RPC) is Codex's append entry point: turn/steer appends to a running turn.
		// Headless exec has no equivalent, so only when it is missing does this degrade to "resume queuing".
		if has("app-server") {
			add(CapabilityAppendInput, StatusSupported, note("app-server 的 turn/steer，运行中追加"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 app-server，exec 无法运行中追加"))
		}
		if has("app-server") || has("resume") {
			add(CapabilityResumeSession, StatusSupported, note("thread/resume（app-server）；旧版本用 exec resume"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 resume"))
		}
		if has("app-server") {
			add(CapabilityToolEvents, StatusSupported, note("app-server 的 item 事件含命令、文件变更、MCP 调用与消息"))
			add(CapabilityUsageReport, StatusSupported, note("thread/tokenUsage/updated 给出本轮 input/output 与缓存输入"))
		} else if has("--json") {
			add(CapabilityToolEvents, StatusSupported, note("--json 的 item/turn 事件含命令执行与消息"))
			add(CapabilityUsageReport, StatusSupported, note("turn.completed 含 input/output token（含 cached_input_tokens）"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --json"))
		}
		if has("--model") || has("-m,") {
			add(CapabilityModelSelect, StatusSupported, note("-m/--model；思考强度经 -c 配置项"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露模型参数"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("codex mcp 子命令"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		if codexSkills.supported {
			add(CapabilitySkills, StatusSupported, note(codexSkills.note))
		} else {
			add(CapabilitySkills, StatusUnsupported, note(codexSkills.note))
		}
	case Qoder, QoderCN, CodeBuddy, Qwen:
		// Claude-family CLIs follow Claude Code's stream-json output shape.
		// Qwen Code runs one-shot via stdin prompt (no --input-format stream-json).
		if tool == Qwen {
			add(CapabilityAppendInput, StatusUnsupported, note("单次执行模式，通过 stdin 传入 prompt，无运行中追加入口"))
		} else if has("--input-format", "stream-json") {
			add(CapabilityAppendInput, StatusSupported, note("stream-json 输入，可向运行中会话写入 user 消息"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 --input-format stream-json"))
		}
		if has("--resume") || has("--session-id") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <id> / --session-id"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露会话续接参数"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 的 assistant/user 事件含 tool_use/tool_result"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("--mcp-config") {
			add(CapabilityMCP, StatusSupported, note("--mcp-config"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 --mcp-config"))
		}
		add(CapabilitySkills, StatusUnsupported, note("未接入原生技能控制机制"))
	case Cursor:
		// Cursor Agent only supports one-shot --print execution: the prompt is an argument and there is no append entry point.
		add(CapabilityAppendInput, StatusUnsupported, note("--print 一次性执行，无运行中追加入口"))
		if has("--resume") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <chatId> 续接同一会话"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 --resume"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 事件含工具调用"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("--approve-mcps") || has("mcp") {
			add(CapabilityMCP, StatusSupported, note("mcp 子命令与 --approve-mcps"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		add(CapabilitySkills, StatusUnsupported, note("未接入原生技能控制机制"))
	case Pi:
		if has("--mode", "rpc") {
			add(CapabilityAppendInput, StatusSupported, note("RPC 模式 steer 命令，运行中追加"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 RPC 模式"))
		}
		if has("--resume") || has("--session") {
			add(CapabilityResumeSession, StatusSupported, note("--session <id> / --resume"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露会话续接参数"))
		}
		if has("--mode") {
			add(CapabilityToolEvents, StatusSupported, note("--mode json/rpc 的 tool_execution_* 事件"))
			add(CapabilityUsageReport, StatusSupported, note("message_end/turn_end 含 usage（input/output/cache）"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露结构化输出"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露结构化输出"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model；--thinking 控制思考等级"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("pi mcp 子命令"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		if has("--skill") {
			add(CapabilitySkills, StatusSupported, note("原生 --skill / --no-skills"))
		} else {
			add(CapabilitySkills, StatusUnsupported, note("当前版本未暴露原生 skills 机制"))
		}
	}
	return result
}

// unsupportedCapabilities returns unsupported status for every capability.
func unsupportedCapabilities(reason string) []Capability {
	out := make([]Capability, 0, len(CapabilityNames))
	for _, name := range CapabilityNames {
		out = append(out, Capability{Name: name, Status: StatusUnsupported, Note: reason})
	}
	return out
}

func parseVersion(output string) string {
	if match := versionPattern.FindStringSubmatch(output); match != nil {
		return match[0]
	}
	return ""
}

// compareVersions compares dotted version numbers and returns -1/0/1. Missing segments count as 0.
func compareVersions(left, right string) int {
	leftParts := splitVersion(left)
	rightParts := splitVersion(right)
	for i := 0; i < 3; i++ {
		if leftParts[i] < rightParts[i] {
			return -1
		}
		if leftParts[i] > rightParts[i] {
			return 1
		}
	}
	return 0
}

func splitVersion(version string) [3]int {
	var out [3]int
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(trimmed, "-+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	parts := strings.Split(trimmed, ".")
	for i := 0; i < 3 && i < len(parts); i++ {
		value := 0
		for _, char := range parts[i] {
			if char < '0' || char > '9' {
				break
			}
			value = value*10 + int(char-'0')
		}
		out[i] = value
	}
	return out
}
