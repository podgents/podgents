package run

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const permissionInlineLimit = 12

var (
	permSpecOnce   sync.Once
	permAllSpecs   []v1.PermissionSpec
	permKnownSet   map[string]v1.PermissionCategory
	permByCategory map[v1.PermissionCategory][]string
)

func initPermSpecIndex() {
	permSpecOnce.Do(func() {
		permAllSpecs = v1.PermissionSpecs()
		permKnownSet = make(map[string]v1.PermissionCategory, len(permAllSpecs))
		permByCategory = make(map[v1.PermissionCategory][]string, len(v1.PermissionCategories))
		for _, spec := range permAllSpecs {
			name := string(spec.Point)
			permKnownSet[name] = spec.Category
			permByCategory[spec.Category] = append(permByCategory[spec.Category], name)
		}
	})
}

// buildPrefix builds the stable prefix for a non-bot agent execution.
func buildPrefix(execution *agent.Execution, budget int) string {
	return buildPrefixFor(execution, budget, false)
}

func buildPrefixFor(execution *agent.Execution, budget int, isBot bool) string {
	var builder strings.Builder
	isDirectModel := execution.Kind == agent.KindDirectModel
	switch {
	case isDirectModel:
		builder.WriteString("你正在 PodGents 空间的话题中直接与用户对话（当前模型：")
		builder.WriteString(execution.Name)
		builder.WriteString("）。\n")
		if role := strings.TrimSpace(execution.RolePrompt); role != "" {
			builder.WriteString("\n## 角色\n")
			builder.WriteString(role)
			builder.WriteByte('\n')
		}
	case isBot:
		builder.WriteString("你是 PodGents 空间内的 Bot「")
		builder.WriteString(execution.Name)
		builder.WriteString("」。\n\n## 角色\n")
		builder.WriteString(strings.TrimSpace(execution.RolePrompt))
		builder.WriteByte('\n')
	default:
		builder.WriteString("你是 PodGents 空间内的 Agent「")
		builder.WriteString(execution.Name)
		builder.WriteString("」。\n\n## 角色\n")
		builder.WriteString(strings.TrimSpace(execution.RolePrompt))
		builder.WriteByte('\n')
	}

	if len(execution.Skills) > 0 {
		builder.WriteString("\n## 技能（按固定版本挂载，工具自动发现）\n")
		for _, skill := range execution.Skills {
			fmt.Fprintf(&builder, "- %s（v%d）\n", skill.Name, skill.Version)
		}
		builder.WriteString("技能正文由工具从技能目录自行读取：需要时按名称打开对应 SKILL.md 再执行。\n")
	}

	builder.WriteString("\n## 工具与授权\n")
	fmt.Fprintf(&builder, "执行工具：%s。\n", execution.Tool)
	if execution.Tool == "antigravity" {
		builder.WriteString("- 文件工具的路径参数必须是绝对路径（相对路径会被拒绝）：先用 `pwd` 取到工作目录，再拼完整路径。\n")
		builder.WriteString("- 长耗时命令规范：预期执行超过几分钟的命令不要单次前台阻塞等待，改用后台运行并定期用 `command_status` 轮询状态（或按需 `send_command_input`），让事件流保持持续输出，避免长时间静默被看门狗判定为挂死。\n")
	} else {
		builder.WriteString("- 长耗时命令规范：预期执行超过几分钟的命令避免长时间静默阻塞，优先后台执行并定期输出或轮询状态，保持运行事件流持续更新。\n")
	}
	if hasAgentBrowserSkill(execution) {
		builder.WriteString("- 网页截图与页面调试优先使用平台自带的 `agent-browser` 技能，不要手写裸 CDP 脚本或直接用 headless Chrome `--screenshot`。\n")
	} else {
		builder.WriteString("- 网页截图或浏览器自动化脚本必须使用有明确超时的成熟方案（如 Playwright/Puppeteer）或显式筛选 `type === 'page'` 的 target，禁止直接取 CDP `targets[0]`（可能命中 `background_page` 导致截图永久挂起），且所有异步操作须设置超时并在 `finally` 中回收浏览器进程。\n")
	}
	for _, capability := range execution.Capabilities {
		if capability.Status != "supported" {
			fmt.Fprintf(&builder, "- %s：%s（%s）\n", capability.Name, capability.Status, capability.Note)
		}
	}
	grantPage := "Agent 页「我的授权」"
	if isBot {
		grantPage = "Bot 配置「我的授权」"
	}
	if summary := formatPermissionSummary(execution.PermissionPoints); summary != "" {
		fmt.Fprintf(&builder, "- 已授予权限点：%s（实际以每次请求的实时判定为准；未列出的可提权点需单次批准）。\n", summary)
	} else {
		builder.WriteString("- 尚未授予任何权限点：不要假定可执行平台操作；需要时直接调用，" +
			"可提权的点按返回的 `operation_id` 申请批准，不可提权的点请使用者在 " + grantPage + "补勾。\n")
	}
	builder.WriteString("- 平台操作统一走 `podgents` CLI（凭据已在 `PODGENTS_SERVER`、`PODGENTS_TOKEN`、`PODGENTS_WORKSPACE`，" +
		"免登录免 `--workspace`，`podgents help --output json` 查命令）；禁止用 curl/kubectl/Docker 绕过平台。\n")
	builder.WriteString("- 授权按每次请求实时判定，旧会话里的工具说明不构成授权；被拒时读 `reason`：" +
		"可提权的点返回 `elevation_required` + `operation_id`（批准后带 `--operation-id <id>` 重试同一操作），" +
		"`role_required`/`app_not_authorized` 不走提权，不可提权的点返回 `forbidden`（请使用者在 " + grantPage + "补勾），" +
		"`agent_human_only` 等平台限制如实回报勿绕过。\n")
	builder.WriteString("- `git clone` 自动复用空间仓库缓存（默认分离 HEAD，需分支请自建）；只依据上下文与真实工具输出作答，附件缺失如实说明。\n")
	builder.WriteString("- 交付文件：`podgents file upload --file <路径>` 后用 `![说明](attachment:<file_id>)` 或 `[文件名](attachment:<file_id>)` 引用；" +
		"话题发文件用 `podgents topic message post --attach <路径>`。\n")
	builder.WriteString("- 富消息形态：发言可附 `--blocks-file ./blocks.json`、`--form-file ./form.json` 或 `--card <kind>:<id>[:compact|standard]`（正文可用 `:::block <id>` 原地嵌入），" +
		"支持控制台卡片（`entity_card`/`card_grid`/`monitoring`/`stats`）、交互式提问表单（`form`，支持单选/选项卡/多选/下拉/文本/数字/滑块/开关/日期/空间实体选择）、" +
		"风险确认（`confirm`）、快捷按钮（`actions`）、KPI 指标（`metrics`）、图表（`chart`）、提示（`callout`）、键值（`key_value`）、清单（`checklist`）、时间线（`timeline`）、代码变更（`diff`）、折叠块（`collapsible`）、多标签（`tabs`），以及 Markdown 内原生 ```mermaid 图表。\n")
	if isBot {
		builder.WriteString("\n## 长期记忆\n")
		builder.WriteString("把记忆当成写给「下周失忆后的自己」看的便签，而不是工作流水账。\n")
		builder.WriteString("- 何时顺手记：出现让你「噢，原来如此 / 下次不能再这样 / 原来对方习惯这样」的瞬间——尤其是对方纠正了你、明确了偏好或红线、交代了持久背景，或你刚踩坑验证出一条可复用套路——不等对方说「记住」，顺手落一条。\n")
		builder.WriteString("- 失忆测试（防流水账）：下周开新会话忘了它，会多问一遍或再踩同一个坑吗？会才记；单次任务进度、临时报错、客套寒暄，或看一眼代码/待办/归档就能查到的现状，一律不记。\n")
		builder.WriteString("- 放哪与怎么改：每次对话都用得上的长期偏好与核心约定，精炼写进 `MEMORY.md`（像桌面便利贴）；具体事实、分工、排障经验用 `bot memory remember` 存成独立条目（像档案柜，按需联想）。旧说法变了就用 `--supersedes` 或直接更新，不要新旧堆叠。\n")
	}
	return builder.String()
}

// hasAgentBrowserSkill reports whether the execution binds or enables the agent-browser skill.
func hasAgentBrowserSkill(execution *agent.Execution) bool {
	if execution == nil {
		return false
	}
	for _, skill := range execution.Skills {
		if strings.EqualFold(strings.TrimSpace(skill.Name), "agent-browser") {
			return true
		}
	}
	for _, skill := range execution.RuntimeSkills {
		if skill.Enabled && strings.EqualFold(strings.TrimSpace(skill.Name), "agent-browser") {
			return true
		}
	}
	return false
}

// sortedPoints returns a stably ordered, deduplicated copy of permission points.
func sortedPoints(points []string) []string {
	out := sqlkit.UniqueNonEmpty(points)
	sort.Strings(out)
	return out
}

// formatPermissionSummary renders granted permission points compactly while preserving exact,
// deterministic membership information so full-grant prompts do not repeat 50+ identifiers.
func formatPermissionSummary(points []string) string {
	unique := sortedPoints(points)
	if len(unique) == 0 {
		return ""
	}
	initPermSpecIndex()
	granted := make(map[string]bool, len(unique))
	knownCount := 0
	var extra []string
	for _, p := range unique {
		granted[p] = true
		if _, ok := permKnownSet[p]; ok {
			knownCount++
		} else {
			extra = append(extra, p)
		}
	}
	if knownCount == len(permAllSpecs) && len(permAllSpecs) > 0 {
		summary := fmt.Sprintf("全部 %d 项平台权限点", len(permAllSpecs))
		if len(extra) > 0 {
			summary += "、" + strings.Join(extra, "、")
		}
		return summary
	}
	if len(unique) <= permissionInlineLimit {
		return strings.Join(unique, "、")
	}
	missingCount := len(permAllSpecs) - knownCount
	if missingCount > 0 && missingCount <= permissionInlineLimit && missingCount < knownCount {
		missing := make([]string, 0, missingCount)
		for _, spec := range permAllSpecs {
			if !granted[string(spec.Point)] {
				missing = append(missing, string(spec.Point))
			}
		}
		sort.Strings(missing)
		summary := fmt.Sprintf("%d/%d 项平台权限点（未授予：%s）", knownCount, len(permAllSpecs), strings.Join(missing, "、"))
		if len(extra) > 0 {
			summary += "；扩展：" + strings.Join(extra, "、")
		}
		return summary
	}
	parts := make([]string, 0, len(unique))
	for _, cat := range v1.PermissionCategories {
		catPoints := permByCategory[cat]
		var held []string
		for _, p := range catPoints {
			if granted[p] {
				held = append(held, p)
			}
		}
		if len(held) == 0 {
			continue
		}
		if len(held) == len(catPoints) && len(catPoints) > 1 {
			parts = append(parts, fmt.Sprintf("%s.*（%d项）", permissionCategoryWildcard(cat), len(catPoints)))
			continue
		}
		sort.Strings(held)
		parts = append(parts, held...)
	}
	parts = append(parts, extra...)
	return strings.Join(parts, "、")
}

func permissionCategoryWildcard(cat v1.PermissionCategory) string {
	switch cat {
	case v1.CategoryCollab:
		return "collab"
	case v1.CategoryAppDelivery:
		return "app.delivery"
	case v1.CategoryAppOps:
		return "app.ops"
	case v1.CategoryInfrastructure:
		return "infra"
	case v1.CategoryWorkspaceAdmin:
		return "workspace"
	default:
		return string(cat)
	}
}
