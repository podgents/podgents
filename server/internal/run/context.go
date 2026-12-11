package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/topic"
)

// Context assembly has two parts:
//
//   - Prefix is a stable prefix: role prompt, skill names and versions, tool notes and fixed
//     rules. It stays byte-identical while config and skill versions are unchanged, so the tool
//     side can cache it; a config change takes effect as a new effective version instead of
//     rewriting the input of an in-flight run.
//   - Dynamic context is this turn's content: topic background, ordered messages, attachment
//     availability, pending inputs and the trigger source.
//
// Budget trimming applies only to dynamic messages: the newest messages and all pending inputs
// are kept, older messages are omitted as budget allows, and the context still discloses how many
// were dropped and which sequence range they cover rather than pretending all history fits.
type promptSource struct {
	MessageID  string
	Sequence   int64
	AuthorKind string
	AuthorID   string
	Body       string
	BlocksRaw  []byte
	CreatedAt  time.Time
	Truncated  bool
}

type attachmentRef struct {
	MessageID string
	FileID    string
	Name      string
	MimeType  string
	SizeBytes int64
	Sequence  int64
	Available bool
}

// promptContext is the result of one assembly.
type promptContext struct {
	TopicTitle          string
	TopicKind           string
	BotEnabled          bool
	Prefix              string
	PrefixHash          string
	TopicStateHash      string
	Dynamic             string
	ResumePrompt        string
	ResumeAfterSequence int64
	Sources             []v1.ContextSource
	// Attachments are the files referenced by this turn's context; the executor fetches them
	// into the working directory so tools can read images and text as local files.
	Attachments          []v1.RunAttachment
	TrimmedMessages      int
	EstimatedTokens      int
	DeltaEstimatedTokens int
	BudgetTokens         int
}

// estimateTokens is a deterministic rough estimate: about 3 characters per token, used for
// budget trimming and disclosure. It is not an authoritative usage metric; trust tool-reported
// usage instead.
func estimateTokens(text string) int {
	runes := 0
	for range text {
		runes++
	}
	if runes == 0 {
		return 0
	}
	return (runes + 2) / 3
}

// buildPrefix builds the stable prefix. Skills contribute only names and versions, not bodies:
//
// Workspace skills are written to the tool's native skill directory at fixed versions (see
// MaterializeSkills), and the tool reads SKILL.md itself to build its callable list. Embedding
// the bodies again would deliver the same content twice and eat the prefix budget this turn
// actually needs; keeping names and versions still lets the run record's effective skill
// versions be cross-checked.
func buildPrefix(execution *agent.Execution, budget int) string {
	return buildPrefixFor(execution, budget, false)
}

func buildPrefixFor(execution *agent.Execution, budget int, isBot bool) string {
	var builder strings.Builder
	if isBot {
		builder.WriteString("你是 PodGents 空间内的 Bot「")
	} else {
		builder.WriteString("你是 PodGents 空间内的 Agent「")
	}
	builder.WriteString(execution.Name)
	builder.WriteString("」。\n\n## 角色\n")
	builder.WriteString(strings.TrimSpace(execution.RolePrompt))
	builder.WriteString("\n")

	if len(execution.Skills) > 0 {
		builder.WriteString("\n## 技能（按固定版本挂载，工具自动发现）\n")
		for _, skill := range execution.Skills {
			builder.WriteString(fmt.Sprintf("- %s（v%d）\n", skill.Name, skill.Version))
		}
		builder.WriteString("技能正文由工具从技能目录自行读取：需要时按名称打开对应 SKILL.md 再执行。\n")
	}

	builder.WriteString("\n## 工具与授权\n")
	builder.WriteString(fmt.Sprintf("执行工具：%s。\n", execution.Tool))
	// Antigravity declares per-call file permissions from tool arguments and rejects relative
	// paths outright, so the rule is stated once here instead of failing on every read.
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
			builder.WriteString(fmt.Sprintf("- %s：%s（%s）\n", capability.Name, capability.Status, capability.Note))
		}
	}
	// Permission point summary: tells the agent which operations this run's user granted. It is a
	// snapshot taken at run start and is informational only; every tool request is still checked
	// against the latest grants, so a revoked point does not keep passing because it is listed.
	grantPage := "Agent 页「我的授权」"
	if isBot {
		grantPage = "Bot 配置「我的授权」"
	}
	if summary := formatPermissionSummary(execution.PermissionPoints); summary != "" {
		builder.WriteString(fmt.Sprintf("- 已授予权限点：%s（实际以每次请求的实时判定为准；未列出的可提权点需单次批准）。\n", summary))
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

// hasAgentBrowserSkill reports whether the execution binds the agent-browser skill
// or enables it in the machine's runtime skills.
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

// sortedPoints returns a stably ordered, deduplicated copy of the permission points: the same
// config must produce a byte-identical prefix regardless of the order supplied by the database or UI.
func sortedPoints(points []string) []string {
	seen := make(map[string]struct{}, len(points))
	out := make([]string, 0, len(points))
	for _, point := range points {
		point = strings.TrimSpace(point)
		if point == "" {
			continue
		}
		if _, dup := seen[point]; dup {
			continue
		}
		seen[point] = struct{}{}
		out = append(out, point)
	}
	sort.Strings(out)
	return out
}

const permissionInlineLimit = 12

// formatPermissionSummary renders granted permission points compactly while preserving exact,
// deterministic membership information so full-grant prompts do not repeat 50+ identifiers.
func formatPermissionSummary(points []string) string {
	unique := sortedPoints(points)
	if len(unique) == 0 {
		return ""
	}
	allSpecs := v1.PermissionSpecs()
	knownSet := make(map[string]v1.PermissionCategory, len(allSpecs))
	byCategory := make(map[v1.PermissionCategory][]string, len(v1.PermissionCategories))
	for _, spec := range allSpecs {
		name := string(spec.Point)
		knownSet[name] = spec.Category
		byCategory[spec.Category] = append(byCategory[spec.Category], name)
	}
	granted := make(map[string]bool, len(unique))
	knownCount := 0
	var extra []string
	for _, p := range unique {
		granted[p] = true
		if _, ok := knownSet[p]; ok {
			knownCount++
		} else {
			extra = append(extra, p)
		}
	}
	// Full platform grant: collapse to one short phrase instead of listing every point.
	if knownCount == len(allSpecs) && len(allSpecs) > 0 {
		summary := fmt.Sprintf("全部 %d 项平台权限点", len(allSpecs))
		if len(extra) > 0 {
			summary += "、" + strings.Join(extra, "、")
		}
		return summary
	}
	// Small grant sets stay explicit.
	if len(unique) <= permissionInlineLimit {
		return strings.Join(unique, "、")
	}
	// Near-full grant sets list only the missing points.
	missingCount := len(allSpecs) - knownCount
	if missingCount > 0 && missingCount <= permissionInlineLimit && missingCount < knownCount {
		missing := make([]string, 0, missingCount)
		for _, spec := range allSpecs {
			if !granted[string(spec.Point)] {
				missing = append(missing, string(spec.Point))
			}
		}
		sort.Strings(missing)
		summary := fmt.Sprintf("%d/%d 项平台权限点（未授予：%s）", knownCount, len(allSpecs), strings.Join(missing, "、"))
		if len(extra) > 0 {
			summary += "；扩展：" + strings.Join(extra, "、")
		}
		return summary
	}
	// Medium grant sets collapse fully granted categories to wildcards and list partial ones.
	parts := make([]string, 0, len(unique))
	for _, cat := range v1.PermissionCategories {
		catPoints := byCategory[cat]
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

func truncateRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

type topicPromptRow struct {
	Kind              string
	Title             string
	Visibility        string
	Mode              string
	Status            string
	Background        string
	GroupName         string
	GroupPrompt       string
	GroupRoutingRules []routing.Rule
}

// promptParticipant is one member in the prompt: the agent needs to know who it is talking to
// and which @ mentions actually reach someone (@ outside the topic is rejected by the server).
type promptParticipant struct {
	Kind string
	ID   string
	Name string
	Role string
	// Description is the member's one-line duty summary from the agent config; including it in
	// the roster tells other members who is suited for what.
	Description string
	IsBot       bool
}

// promptRepository is one workspace repository registered from a daemon cache report. Only the
// summary is used in the prompt; the host path stays on the machine.
type promptRepository struct {
	Name          string
	URL           string
	DefaultBranch string
}

// promptRepositoryList is the catalog slice shown in the prompt. Total counts every usable entry,
// so a truncated list can say how many were left out.
type promptRepositoryList struct {
	Items []promptRepository
	Total int
}

// maxPromptRepositories bounds the catalog section: the list is an index, not an inventory.
const maxPromptRepositories = 8

func (s *Service) loadTopicPromptRow(ctx context.Context, workspaceID, topicID string) (topicPromptRow, error) {
	var row topicPromptRow
	var rulesRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT kind, title, visibility, mode, status, background, group_name, group_prompt, group_routing_rules
		FROM topics WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, topicID,
	).Scan(&row.Kind, &row.Title, &row.Visibility, &row.Mode, &row.Status, &row.Background, &row.GroupName,
		&row.GroupPrompt, &rulesRaw)
	if err != nil {
		return topicPromptRow{}, unavailable()
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &row.GroupRoutingRules); err != nil {
			return topicPromptRow{}, unavailable()
		}
	}
	if row.GroupRoutingRules == nil {
		row.GroupRoutingRules = []routing.Rule{}
	}
	return row, nil
}

// loadPromptParticipants loads the topic's current members; removed members are excluded.
func (s *Service) loadPromptParticipants(ctx context.Context, workspaceID, topicID string) ([]promptParticipant, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.participant_kind, p.participant_id::text, p.role, coalesce(u.display_name, a.name, ''),
		       coalesce(a.description, ''), coalesce(ab.enabled, false)
		FROM topic_participants p
		LEFT JOIN users u ON p.participant_kind = 'user' AND u.id = p.participant_id
		LEFT JOIN agents a ON p.participant_kind = 'agent' AND a.id = p.participant_id
		LEFT JOIN agent_bots ab
		  ON p.participant_kind = 'agent' AND ab.workspace_id = p.workspace_id
		 AND ab.agent_id = p.participant_id AND ab.enabled = true
		WHERE p.workspace_id = $1 AND p.topic_id = $2 AND p.removed_at IS NULL
		ORDER BY (p.role = 'owner') DESC, p.added_at`, workspaceID, topicID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]promptParticipant, 0, 8)
	for rows.Next() {
		var item promptParticipant
		if err := rows.Scan(&item.Kind, &item.ID, &item.Role, &item.Name, &item.Description, &item.IsBot); err != nil {
			return nil, unavailable()
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// loadPromptRepositories lists the workspace repositories reported by daemons. The list lets the
// agent clone the right repository instead of searching the machine for a source tree. Entries
// are ordered by name so the same catalog produces the same section from run to run.
func (s *Service) loadPromptRepositories(ctx context.Context, workspaceID string) (promptRepositoryList, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT name, url, default_branch FROM workspace_repos
		WHERE workspace_id = $1
		ORDER BY name, url`, workspaceID)
	if err != nil {
		return promptRepositoryList{}, unavailable()
	}
	defer rows.Close()
	out := promptRepositoryList{Items: make([]promptRepository, 0, 4)}
	for rows.Next() {
		var item promptRepository
		if err := rows.Scan(&item.Name, &item.URL, &item.DefaultBranch); err != nil {
			return promptRepositoryList{}, unavailable()
		}
		if !remoteRepositoryURL(item.URL) {
			continue
		}
		out.Total++
		if len(out.Items) < maxPromptRepositories {
			out.Items = append(out.Items, item)
		}
	}
	if err := rows.Err(); err != nil {
		return promptRepositoryList{}, unavailable()
	}
	return out, nil
}

// remoteRepositoryURL reports whether a catalog entry can be cloned from any machine. The catalog
// also records local mirror paths reported by one daemon; those paths do not exist elsewhere, so
// they stay out of the prompt.
func remoteRepositoryURL(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	for _, prefix := range []string{"/", "./", "../", "~/", "file:", `\\`} {
		if strings.HasPrefix(value, prefix) {
			return false
		}
	}
	// Windows drive paths: C:\repo or C:/repo.
	if len(value) > 2 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		return false
	}
	return true
}

// hasPermissionPoint reports whether the run's grant snapshot includes the point. It decides which
// context the prompt may include; tool calls are still checked against the latest grants.
func hasPermissionPoint(points []string, point v1.PermissionPoint) bool {
	for _, item := range points {
		if strings.TrimSpace(item) == string(point) {
			return true
		}
	}
	return false
}

func (s *Service) loadPromptMessages(ctx context.Context, workspaceID, topicID string, maxSequence int64) ([]promptSource, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, sequence, author_kind, author_id, body, blocks, created_at
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND sequence <= $3 AND withdrawn_at IS NULL
		ORDER BY sequence DESC
		LIMIT 500`, workspaceID, topicID, maxSequence)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]promptSource, 0, 64)
	for rows.Next() {
		var item promptSource
		if err := rows.Scan(&item.MessageID, &item.Sequence, &item.AuthorKind, &item.AuthorID,
			&item.Body, &item.BlocksRaw, &item.CreatedAt); err != nil {
			return nil, unavailable()
		}
		item.CreatedAt = item.CreatedAt.UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) loadAttachments(ctx context.Context, workspaceID string, messageIDs []string) (map[string][]attachmentRef, error) {
	out := map[string][]attachmentRef{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.message_id, f.id, f.name, f.content_type, f.size_bytes, coalesce(m.sequence, 0),
		       f.deleted_at IS NULL
		FROM topic_message_attachments a
		JOIN files f ON f.id = a.file_id AND f.workspace_id = a.workspace_id
		LEFT JOIN topic_messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		WHERE a.workspace_id = $1 AND a.message_id = ANY($2::uuid[]) AND a.status = 'attached'
		ORDER BY m.sequence, f.name`, workspaceID, messageIDs)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	for rows.Next() {
		var messageID string
		var ref attachmentRef
		if err := rows.Scan(&messageID, &ref.FileID, &ref.Name, &ref.MimeType, &ref.SizeBytes,
			&ref.Sequence, &ref.Available); err != nil {
			return nil, unavailable()
		}
		ref.MessageID = messageID
		out[messageID] = append(out[messageID], ref)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// pendingInputs returns inputs delivered to this run but not yet consumed, in watermark order.
func (s *Service) pendingInputs(ctx context.Context, workspaceID, runID string) ([]RunInput, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+inputColumns+` FROM run_inputs
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'delivered'
		ORDER BY watermark, created_at`, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]RunInput, 0)
	for rows.Next() {
		item, err := scanInput(rows)
		if err != nil {
			return nil, unavailable()
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// assembleContext assembles the stable prefix and the dynamic context.
//
// inputs are the items delivered to this run; the topic history is loaded up to the watermark.
func (s *Service) assembleContext(ctx context.Context, archiveQ sqlQueryer, workspaceID, topicID string, execution *agent.Execution,
	run Run, inputs []RunInput, plan *sessionPlan) (promptContext, error) {
	budget := s.opts.ContextBudgetTokens
	if run.AttemptCount >= 1 && strings.TrimSpace(run.FailureReason) == "context_overflow" && budget > 4000 {
		budget = budget / 2
		if budget < 4000 {
			budget = 4000
		}
	}
	topicRow, err := s.loadTopicPromptRow(ctx, workspaceID, topicID)
	if err != nil {
		return promptContext{}, err
	}

	history, err := s.loadPromptMessages(ctx, workspaceID, topicID, run.InputWatermark)
	if err != nil {
		return promptContext{}, err
	}

	inputMessageIDs := make([]string, 0, len(inputs))
	inputBodies := make([]string, 0, len(inputs))
	rawInputTexts := make([]string, 0, len(inputs))
	inputWatermarks := map[string]bool{}
	for _, input := range inputs {
		if input.MessageID != "" {
			inputMessageIDs = append(inputMessageIDs, input.MessageID)
			inputWatermarks[input.MessageID] = true
		}
	}
	if len(inputMessageIDs) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT id, body_format, body, blocks FROM topic_messages
			WHERE workspace_id = $1 AND topic_id = $2 AND id = ANY($3::uuid[]) AND withdrawn_at IS NULL`,
			workspaceID, topicID, inputMessageIDs)
		if err != nil {
			return promptContext{}, unavailable()
		}
		for rows.Next() {
			var id, format, body string
			var blocksRaw []byte
			if err := rows.Scan(&id, &format, &body, &blocksRaw); err != nil {
				rows.Close()
				return promptContext{}, unavailable()
			}
			inputBodies = append(inputBodies, formatPendingInput(id, format, body, blocksRaw))
			if raw := strings.TrimSpace(pendingInputContent(body, blocksRaw)); raw != "" {
				rawInputTexts = append(rawInputTexts, raw)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return promptContext{}, unavailable()
		}
		rows.Close()
	}

	firstRun, err := s.firstRunOnTopic(ctx, workspaceID, topicID)
	if err != nil {
		return promptContext{}, err
	}
	// The catalog is workspace data behind workspace.repo.read. The prompt shows it only when the
	// run's grant includes the point; without it the agent gets an explanation instead of a silent
	// gap, so it asks for the clone address rather than searching the machine.
	reposBlock := repositoryGrantHint()
	if hasPermissionPoint(execution.PermissionPoints, v1.PermRepoRead) {
		repositories, loadErr := s.loadPromptRepositories(ctx, workspaceID)
		if loadErr != nil {
			return promptContext{}, loadErr
		}
		reposBlock = repositoryRoster(repositories)
	}
	canPost := hasPermissionPoint(execution.PermissionPoints, v1.PermTopicMessage)
	intro := promptIntro(topicID, topicRow, run, firstRun, len(inputBodies), canPost)
	// Bot memory, associative recall, open todos, and wakeup provenance are injected strictly into
	// Dynamic so the stable Prefix and PrefixHash remain cacheable across memory/todo edits.
	recallCue := buildMemoryRecallCue(topicRow.Kind, topicRow.Title, rawInputTexts, history, inputWatermarks)
	botCtx, botErr := s.loadBotPromptContext(ctx, workspaceID, execution.AgentID, run.WorkItemID, recallCue)
	if botErr != nil {
		return promptContext{}, botErr
	}
	botEnabled := botCtx != nil && botCtx.Enabled
	prefix := buildPrefixFor(execution, budget, botEnabled)
	sum := sha256.Sum256([]byte(prefix))
	prefixHash := "sha256:" + hex.EncodeToString(sum[:])
	// Dynamic budget is the total budget minus the estimated prefix, with at least 400 tokens
	// left for messages and inputs.
	dynamicBudget := budget - estimateTokens(prefix)
	if dynamicBudget < 400 {
		dynamicBudget = 400
	}
	var latestArchiveEndSeq int64
	if topicRow.Kind == "bot_home" {
		if botCtx == nil {
			botCtx = &botPromptContext{MemoryMax: defaultBotMemoryMaxBytes}
		}
		botCtx.TopicID = topicID
		q := archiveQ
		if q == nil {
			q = s.pool
		}
		archives, archiveTotal, maxEndSeq, archErr := loadPromptArchives(ctx, q, workspaceID, execution.AgentID, topicID, recallCue)
		if archErr != nil {
			return promptContext{}, archErr
		}
		botCtx.Archives = archives
		botCtx.ArchiveTotal = archiveTotal
		latestArchiveEndSeq = maxEndSeq
	}
	botBlock := renderBotPromptSection(execution.AgentID, topicRow.Kind, botCtx)

	// Messages are added newest to oldest until the dynamic budget is exhausted; the newest one
	// is always kept. When bot_home has archived earlier session epochs, uncovered messages keep
	// full priority while already-archived history is capped to a small warm anchor tail so fresh
	// sessions stay compact.
	selected := make([]promptSource, 0, len(history))
	used := estimateTokens(topicRow.Background) + estimateTokens(topicRow.GroupPrompt) +
		estimateTokens(strings.Join(inputBodies, "\n")) +
		estimateTokens(intro) + estimateTokens(botBlock) + estimateTokens(reposBlock)
	var omitted, archivedOmitted int
	var omittedNewest, omittedOldest int64
	var archivedOldest, archivedNewest int64
	anchorCount := 0
	anchorTokens := 0
	for index, message := range history {
		if inputWatermarks[message.MessageID] {
			// Pending inputs are listed separately in full and not counted against the history budget.
			continue
		}
		cost := estimateTokens(message.Body) + 12
		if latestArchiveEndSeq > 0 && message.Sequence <= latestArchiveEndSeq && (len(selected) > 0 || len(inputBodies) > 0) {
			if anchorCount >= maxBotArchiveAnchorMessages || anchorTokens+cost > maxBotArchiveAnchorTokens || used+cost > dynamicBudget {
				archivedOmitted++
				if archivedNewest == 0 {
					archivedNewest = message.Sequence
				}
				archivedOldest = message.Sequence
				continue
			}
			anchorCount++
			anchorTokens += cost
			used += cost
			selected = append(selected, message)
			continue
		}
		if index > 0 && used+cost > dynamicBudget {
			omitted++
			if omittedNewest == 0 {
				omittedNewest = message.Sequence
			}
			omittedOldest = message.Sequence
			continue
		}
		if used+cost > dynamicBudget && index == 0 {
			// The newest message must stay visible: truncate to the remaining budget and mark it.
			remaining := dynamicBudget - used
			if remaining < 16 {
				remaining = 16
			}
			message.Body = truncateRunes(message.Body, remaining*3)
			message.Truncated = true
			cost = estimateTokens(message.Body)
		}
		if latestArchiveEndSeq > 0 && message.Sequence <= latestArchiveEndSeq {
			anchorCount++
			anchorTokens += cost
		}
		used += cost
		selected = append(selected, message)
	}
	// Emit in chronological order.
	sort.Slice(selected, func(i, j int) bool { return selected[i].Sequence < selected[j].Sequence })

	messageIDs := make([]string, 0, len(selected))
	sources := make([]v1.ContextSource, 0, len(selected))
	for _, message := range selected {
		messageIDs = append(messageIDs, message.MessageID)
		sources = append(sources, v1.ContextSource{
			MessageID: message.MessageID, Sequence: message.Sequence,
			AuthorKind: message.AuthorKind, AuthorID: message.AuthorID, Truncated: message.Truncated,
		})
	}
	participants, err := s.loadPromptParticipants(ctx, workspaceID, topicID)
	if err != nil {
		return promptContext{}, err
	}
	names := participantNames(participants)
	topicStateHash := hashTopicState(topicRow, participants, reposBlock)

	var deltaMessages []promptSource
	var deltaOmitted int
	var deltaOmittedOldest, deltaOmittedNewest int64
	var resumeAfterSeq int64
	if plan != nil && plan.CanResume {
		resumeAfterSeq = plan.ResumeAfterSequence
		deltaBudget := budget - estimateTokens(strings.Join(inputBodies, "\n")) - 256
		if plan.PrevTopicStateHash != "" && plan.PrevTopicStateHash != topicStateHash {
			deltaBudget -= estimateTokens(topicRow.Background) + estimateTokens(topicRow.GroupPrompt) + estimateTokens(reposBlock)
		}
		deltaMessages, deltaOmitted, deltaOmittedOldest, deltaOmittedNewest =
			selectDeltaMessages(history, resumeAfterSeq, inputWatermarks, deltaBudget)
	}

	// Attachments can be on history messages, delta messages, or pending inputs, so collect all.
	attachmentMessageIDs := append([]string{}, messageIDs...)
	seenMessage := map[string]bool{}
	for _, id := range messageIDs {
		seenMessage[id] = true
	}
	for _, msg := range deltaMessages {
		if msg.MessageID != "" && !seenMessage[msg.MessageID] {
			attachmentMessageIDs = append(attachmentMessageIDs, msg.MessageID)
			seenMessage[msg.MessageID] = true
		}
	}
	for _, id := range inputMessageIDs {
		if id != "" && !seenMessage[id] {
			attachmentMessageIDs = append(attachmentMessageIDs, id)
			seenMessage[id] = true
		}
	}
	attachments, err := s.loadAttachments(ctx, workspaceID, attachmentMessageIDs)
	if err != nil {
		return promptContext{}, err
	}
	orderedAttachments := flattenAttachments(attachments)

	var builder strings.Builder
	builder.WriteString(intro)
	if strings.TrimSpace(topicRow.Background) != "" {
		builder.WriteString("\n### 背景\n" + strings.TrimSpace(topicRow.Background) + "\n")
	}
	if strings.TrimSpace(topicRow.GroupPrompt) != "" {
		builder.WriteString("\n### 工作群约定（" + topicRow.GroupName + "）\n" + strings.TrimSpace(topicRow.GroupPrompt) + "\n")
	}
	builder.WriteString(routingPrompt(topicID, topicRow, participants))
	builder.WriteString(botBlock)
	builder.WriteString(reposBlock)
	builder.WriteString("\n## 成员\n")
	builder.WriteString(participantRoster(participants, execution.Name, execution.AgentID))
	if archivedOmitted > 0 {
		builder.WriteString(fmt.Sprintf("\n> 较早消息（序号 #%d–#%d，共 %d 条）已归档至上方阶段摘要，如需精确原文可用 `podgents topic message list %s --after-sequence %d --to-sequence %d` 回溯。\n",
			archivedOldest, archivedNewest, archivedOmitted, topicID, archivedOldest-1, archivedNewest))
	}
	if omitted > 0 {
		builder.WriteString(fmt.Sprintf("\n> 上下文按预算裁剪：省略 %d 条较早消息（序号 %d–%d）。需要时请明确说明信息不足。\n",
			omitted, omittedOldest, omittedNewest))
	}
	builder.WriteString("\n## 消息（按话题内序号）\n")
	for _, message := range selected {
		builder.WriteString(messageLine(message, names) + "\n")
		for _, ref := range attachments[message.MessageID] {
			state := "可读"
			if !ref.Available {
				state = "不可用（文件已删除，未读取）"
			}
			builder.WriteString(fmt.Sprintf("  - 附件 %s（%s，%s）%s\n", ref.Name, attachmentKind(ref.MimeType), shortID(ref.FileID), state))
		}
		if message.Truncated {
			builder.WriteString("  （该条消息因预算被截断）\n")
		}
	}
	if len(inputBodies) > 0 {
		builder.WriteString("\n## 已交付给本次运行的新输入（尚未处理）\n")
		builder.WriteString(strings.Join(inputBodies, "\n"))
		for _, ref := range orderedAttachments {
			if !inputWatermarks[ref.MessageID] {
				continue
			}
			// Input bodies are listed above; add their attachments here so bodies are not shown alone.
			builder.WriteString(fmt.Sprintf("  - 附件 %s（%s，来自 #%d）\n", ref.Name, attachmentKind(ref.MimeType), ref.Sequence))
		}
		builder.WriteString("\n")
	}
	if len(orderedAttachments) > 0 {
		// The executor fetches attachments into the working directory and appends their local
		// paths; this only explains that, since per-message lists already appear above.
		builder.WriteString("\n## 附件\n")
		builder.WriteString(fmt.Sprintf("本次上下文共 %d 个附件。执行端会把内容取到工作目录并给出本地路径；"+
			"图片按本地文件读取，不要凭文件名猜测内容。取不到的文件必须如实说明，不得假装已读取。\n",
			len(orderedAttachments)))
	}

	// Response rules go last: the parts above say what happened, this says how to respond.
	builder.WriteString("\n## 如何回应\n")
	builder.WriteString(respondingGuidelines(topicRow.Mode, run.Trigger, countAgentParticipants(participants)))
	if botCtx != nil && botCtx.Wakeup != nil && botCtx.Wakeup.isAutonomous() {
		builder.WriteString("- 本次为自主唤醒：若检查后无实质进展、无新发现且不需要人工介入，请勿发消息，仅输出 " + v1.NoReplyToken + " 保持静默。\n")
	}

	var resumePrompt string
	if plan != nil && plan.CanResume {
		if topicRow.Kind == "bot_home" {
			resumePrompt = buildBotResumePrompt(execution, run, prefixHash, plan, botCtx,
				deltaMessages, names, attachments, inputBodies, inputWatermarks,
				leaseAttachments(orderedAttachments), canPost)
		} else {
			resumePrompt = buildTopicResumePrompt(topicID, topicRow, execution, run, prefixHash,
				topicStateHash, plan, botCtx, participants, reposBlock,
				deltaMessages, names, attachments, inputBodies, inputWatermarks,
				leaseAttachments(orderedAttachments), deltaOmitted, deltaOmittedOldest, deltaOmittedNewest, canPost)
		}
	}

	return promptContext{
		TopicTitle:           topicRow.Title,
		TopicKind:            topicRow.Kind,
		BotEnabled:           botEnabled,
		Prefix:               prefix,
		PrefixHash:           prefixHash,
		TopicStateHash:       topicStateHash,
		Dynamic:              builder.String(),
		ResumePrompt:         resumePrompt,
		ResumeAfterSequence:  resumeAfterSeq,
		Sources:              sources,
		Attachments:          leaseAttachments(orderedAttachments),
		TrimmedMessages:      omitted,
		EstimatedTokens:      estimateTokens(prefix) + used,
		DeltaEstimatedTokens: estimateTokens(resumePrompt),
		BudgetTokens:         budget,
	}, nil
}

// firstRunOnTopic reports whether this is the topic's first run. Only that run names the topic;
// later renames would overwrite an existing name.
//
// Only committed runs are counted: this is called inside the dispatch transaction, so the
// current run is not visible yet, which is intended.
func (s *Service) firstRunOnTopic(ctx context.Context, workspaceID, topicID string) (bool, error) {
	var first bool
	err := s.pool.QueryRow(ctx, `
		SELECT NOT EXISTS (
			SELECT 1 FROM runs WHERE workspace_id = $1 AND topic_id = $2
		)`, workspaceID, topicID).Scan(&first)
	if err != nil {
		return false, unavailable()
	}
	return first, nil
}

// routingPrompt describes the group's ordered handoff rules and the exact command.
// It is generated from the snapshot so the agent never has to guess an outcome label.
func routingPrompt(topicID string, topic topicPromptRow, participants []promptParticipant) string {
	if strings.TrimSpace(topic.GroupName) == "" || len(topic.GroupRoutingRules) == 0 {
		return ""
	}
	names := make(map[string]string, len(participants))
	for _, participant := range participants {
		if participant.Kind == "agent" && participant.Name != "" {
			names[participant.ID] = participant.Name
		}
	}
	nameOf := func(agentID string) string {
		if name := names[agentID]; name != "" {
			return name
		}
		return shortID(agentID)
	}
	var builder strings.Builder
	builder.WriteString("\n### 工作群交接\n")
	builder.WriteString("按本群规则交接；需要交接时先声明结论，不要直接指定规则外的目标。\n")
	for _, rule := range topic.GroupRoutingRules {
		when := ""
		switch rule.When.Kind {
		case routing.WhenOutcome:
			when = "结论「" + rule.When.Value + "」"
		case routing.WhenJudge:
			when = "模型判断「" + rule.When.Condition + "」"
		case routing.WhenAlways:
			when = "其余"
		}
		if when == "" {
			continue
		}
		then := ""
		switch rule.Then.Action {
		case routing.ActionHandoff:
			if len(rule.Then.AgentIDs) == 1 {
				then = "交给 " + nameOf(rule.Then.AgentIDs[0])
			}
		case routing.ActionChoose:
			if len(rule.Then.AgentIDs) == 0 {
				then = "由当前 Agent 在名册内选择"
			} else {
				labels := make([]string, 0, len(rule.Then.AgentIDs))
				for _, agentID := range rule.Then.AgentIDs {
					labels = append(labels, nameOf(agentID))
				}
				then = "由当前 Agent 在 " + strings.Join(labels, "、") + " 中选择"
			}
		case routing.ActionEnd:
			then = "结束交接"
		case routing.ActionAutomation:
			then = "运行自动化"
		}
		if then == "" {
			continue
		}
		builder.WriteString("- " + when + " → " + then + "\n")
	}
	builder.WriteString("需要交接时用 `podgents topic handoff " + topicID +
		" --outcome <结论> --note-file ./handoff.md`；交接说明写清已完成的工作和下一步。\n")
	for _, rule := range topic.GroupRoutingRules {
		if rule.Then.Action == routing.ActionChoose {
			builder.WriteString("需要在名册内自行选择目标时，再加 `--to <agent-id>`。\n")
			break
		}
	}
	return builder.String()
}

// promptIntro opens the dynamic context with where this run is, why it is running now, and what
// it should do next. Stating the topic ID and next step here keeps the runtime from looking for
// its topic or its job in the environment, a topic listing, or the whole message history.
func promptIntro(topicID string, topic topicPromptRow, run Run, firstRun bool, inputs int, canPost bool) string {
	var builder strings.Builder
	builder.WriteString("## 话题\n")
	builder.WriteString("标题：" + topic.Title + "\n")
	builder.WriteString("ID：" + topicID + "\n")
	builder.WriteString("可见性：" + visibilityPrompt(topic.Visibility) + "\n")
	if topic.Kind == "bot_home" {
		builder.WriteString("模式：Bot 常驻主会话（直接发消息即可触发，无需 @）。\n")
	} else {
		builder.WriteString("模式：" + modePrompt(topic.Mode) + "\n")
	}
	builder.WriteString("状态：" + statusPrompt(topic.Status) + "\n")
	builder.WriteString(fmt.Sprintf("这轮轮到你：%s；消息已带到 #%d。\n", triggerPrompt(run.Trigger), run.InputWatermark))
	if inputs > 0 {
		builder.WriteString(fmt.Sprintf("这轮有 %d 条新输入，列在下面。\n", inputs))
	}
	builder.WriteString(nextStepPrompt(topic.Mode, firstRun && topic.Kind != "bot_home", topicID))
	builder.WriteString(topicStatusBlock(topicID))
	builder.WriteString(replyInstruction(topicID, canPost))
	return builder.String()
}

// replyInstruction says how this turn's words reach the topic. With collab.topic.message the agent
// posts the message itself, so the tool's final output is only a fallback; without the grant the
// final output is the message and no command is needed.
func replyInstruction(topicID string, canPost bool) string {
	if canPost {
		return "发言用 `podgents topic message post " + topicID + " --body-file ./reply.md`：" +
			"先把正文写进文件再发，发完删掉；发过之后最终输出只是兜底，不会再发一条。\n"
	}
	return "没有 collab.topic.message 权限时不用命令：这轮的最终输出就是话题消息，不要再另外发。\n"
}

// nextStepPrompt states this run's first action in one sentence. The first run names the topic
// before the work; later runs read the new messages and decide what this turn is for.
func nextStepPrompt(mode string, firstRun bool, topicID string) string {
	if firstRun {
		return "这是话题的第一次运行：读完下面的内容，先按你的理解把标题改成一个能说明这件事的名字——" +
			"`podgents topic update " + topicID + " --title \"...\"`（一句话，同语言，不加引号，不用句末标点，" +
			"不超过 20 字；已经说得清楚就不改；没有 collab.topic.manage 权限就跳过），再开工。\n"
	}
	if mode == "directed" {
		return "接下来：处理这件事，结果按下面的方式发出来。\n"
	}
	return "接下来：读下面的消息，判断该不该你接、要做什么。\n"
}

// topicStatusBlock tells the agent how to keep the business status aligned with the facts. The
// status does not control execution and does not move by itself, so only the agent that actually
// changes the work may move it, and only when this run changes the state of the task.
func topicStatusBlock(topicID string) string {
	return "改状态：事实变了才改，`podgents topic update " + topicID + " --status <值>`——" +
		"要动手改成 in_progress，等对方回答或确认改成 awaiting_feedback，做完改成 done；" +
		"已经是这个值就别重复写，这轮不改变任务状态就不动。" +
		"改之前现读一次现状（`podgents topic get " + topicID + "`）：已经是 done 或 cancelled 就不往回改，" +
		"可能是别人刚设的。没有 collab.topic.manage 权限就跳过。\n"
}

// statusPrompt names the business status in plain language and keeps the enum next to it: the
// agent needs the label to understand the state and the raw value to write it back.
func statusPrompt(status string) string {
	switch status {
	case "todo":
		return "待办（todo）"
	case "in_progress":
		return "进行中（in_progress）"
	case "awaiting_feedback":
		return "等对方回答或确认（awaiting_feedback）"
	case "done":
		return "已完成（done）"
	case "cancelled":
		return "已取消（cancelled）"
	default:
		return status
	}
}

// repositoryRoster lists the workspace repositories so the agent clones the right one instead of
// searching the machine for a source tree.
func repositoryRoster(repositories promptRepositoryList) string {
	if len(repositories.Items) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("\n## 仓库\n")
	builder.WriteString("工作空间登记过这些仓库，要动代码就 `git clone` 到当前目录：\n")
	for _, repository := range repositories.Items {
		branch := ""
		if repository.DefaultBranch != "" {
			branch = "（默认分支 " + repository.DefaultBranch + "）"
		}
		builder.WriteString(fmt.Sprintf("- %s — %s%s\n", repository.Name, repository.URL, branch))
	}
	if repositories.Total > len(repositories.Items) {
		builder.WriteString(fmt.Sprintf("（共 %d 个，这里只列前 %d 个；其余地址请向使用人要。）\n",
			repositories.Total, len(repositories.Items)))
	}
	return builder.String()
}

// repositoryGrantHint answers the one state the prompt cannot resolve on its own: without the grant
// it never reads the catalog, so it cannot say whether any repository exists. Assembly cannot tell
// whether a run will touch a repository, so every run without the grant carries this section; the
// sentence is scoped to cloning so it stays true for a run that never needs one.
func repositoryGrantHint() string {
	return "\n## 仓库\n本次授权没有 `workspace.repo.read`：要 clone 仓库时看不到空间登记的地址，" +
		"请向使用人要，或请其在 Agent 页授予 `workspace.repo.read`。\n"
}

// modePrompt turns the speaking mode into an actionable sentence instead of leaving the agent
// to guess the free/directed enum.
func modePrompt(mode string) string {
	switch mode {
	case "free":
		return "自由发言。和任何聊天室一样，每个人都会看到每条消息，有话想说的时候就说。"
	case "directed":
		return "指定发言。只有被 @ 的智能体才发言。"
	default:
		return mode
	}
}

// visibilityPrompt gives a human-readable visibility; public/private stay in the API only.
func visibilityPrompt(visibility string) string {
	switch visibility {
	case "public":
		return "公开（同空间成员可读）"
	case "private":
		return "私有（仅参与者可读）"
	default:
		return visibility
	}
}

// triggerPrompt states why this agent was triggered: facts only, no implication that it must speak.
func triggerPrompt(trigger string) string {
	switch trigger {
	case "mention":
		return "有人 @ 了你"
	case "free":
		return "自由发言，可自行判断是否回应"
	case "group_first":
		return "工作群的首条消息默认交给你"
	case "group_handoff":
		return "工作群里上一环节交接给你"
	case "automation":
		return "自动化流程把这项工作交给你"
	case "schedule":
		return "到达定时唤醒计划"
	case "start":
		return "子话题创建者启动了讨论"
	case "direct":
		return "明确指派给你"
	default:
		return trigger
	}
}

// participantRoster lists members and their kinds, so the agent knows this is a mixed human and
// agent discussion and it is one participant, not a single addressee. Agents also carry their
// duty so free-mode participants can judge whether a task belongs to them.
func participantRoster(participants []promptParticipant, selfName, selfAgentID string) string {
	var builder strings.Builder
	builder.WriteString("你是 " + selfName + "，是这个话题中的一员；话题里有人，也有其他智能体，每个人都会看到你写的内容。\n")
	if len(participants) == 0 {
		return builder.String()
	}
	builder.WriteString("\n")
	for _, item := range participants {
		name := item.Name
		if name == "" {
			name = shortID(item.ID)
		}
		kind := "人"
		if item.Kind == "agent" {
			if item.IsBot {
				kind = "Bot"
			} else {
				kind = "智能体"
			}
		}
		role := ""
		if duty := roleLine(item.Description); duty != "" {
			role = " · 职责：" + duty
		}
		switch {
		case item.Kind == "agent" && item.ID == selfAgentID:
			builder.WriteString(fmt.Sprintf("- %s（%s，你%s）\n", name, kind, role))
		case item.Role == "owner":
			builder.WriteString(fmt.Sprintf("- %s（%s，负责人%s）\n", name, kind, role))
		default:
			builder.WriteString(fmt.Sprintf("- %s（%s%s）\n", name, kind, role))
		}
	}
	return builder.String()
}

// roleLineMaxRunes caps one duty line in the roster: the roster is an index, not a resume.
const roleLineMaxRunes = 200

// roleLine flattens a duty summary into one roster segment: newlines would break the list and
// long text would drown out others.
func roleLine(description string) string {
	duty := strings.Join(strings.Fields(description), " ")
	if duty == "" {
		return ""
	}
	return truncateRunes(duty, roleLineMaxRunes)
}

// countAgentParticipants returns the number of agent members in the topic so free-mode
// guidelines can distinguish solo execution from multi-agent coordination.
func countAgentParticipants(participants []promptParticipant) int {
	count := 0
	for _, item := range participants {
		if item.Kind == "agent" {
			count++
		}
	}
	return count
}

// respondingGuidelines holds the speaking rules: in free mode decide whether and what to say,
// and stay silent without new content; in directed mode answer only the item assigned to it.
// Both modes allow at most one message per turn, with no repetition or agreement filler.
//
// Length is guidance, not a quota: the wording names a typical range per kind of turn so the agent
// sizes a chat reply like a person would, and hands anything longer over as a document.
func respondingGuidelines(mode, trigger string, agentCount int) string {
	var builder strings.Builder
	if mode == "directed" {
		// Directed mode is not only about @ mentions: group-first and handoff also land on one agent.
		switch trigger {
		case "group_first":
			builder.WriteString("- 这个话题的首条消息默认交给你，按工作群约定处理。\n")
		case "group_handoff":
			builder.WriteString("- 工作群里上一环节把工作交接给了你，接着做。\n")
		case "automation":
			builder.WriteString("- 自动化流程把这项工作交给你，按指令完成。\n")
		case "schedule":
			builder.WriteString("- 本次为自主定时唤醒，按唤醒指令检查并处理；若无实质进展则保持静默。\n")
		case "start":
			builder.WriteString("- 子话题创建者启动了讨论，先读启动前的内容，再决定如何接手。\n")
		case "direct":
			builder.WriteString("- 这项工作明确指派给你，处理它。\n")
		default:
			builder.WriteString("- 上面有人 @ 了你，回答别人问你的问题。\n")
		}
	} else {
		builder.WriteString("- 像话题里的一个人那样自己判断要不要发言：一个回答、一个观点、一个问题、一处纠正、" +
			"一个结果，或者别人正在等的回应，有话要说就说；有人 @ 你时回复。\n")
		builder.WriteString("- 如果你要说的话别人已经说过，就保持沉默，不要重复、附和、道谢或总结。\n")
		if agentCount <= 1 {
			// Solo agent in a free topic has no peer conflict, so clear instructions can execute directly.
			builder.WriteString("- 没有 @ 你的请求：指令明确且需要动手时直接执行；如果只是开放讨论或需求尚不明确，先给方案或确认后再动手。\n")
		} else {
			// Multi-agent topics combine ownership and execution into one guard: act when role and
			// intent are both unambiguous, otherwise advise or stay silent to avoid duplicate work.
			builder.WriteString("- 没有 @ 你的请求：职责明确归你、不会与其他成员冲突且指令清晰时，直接认领并执行；" +
				"如果归属不明确、多方职责重叠或只是探讨方案，先给建议、说明该由谁处理或保持沉默，不要擅自执行有副作用的操作（改代码或文件、发布、写入或删除数据）。\n")
		}
	}
	builder.WriteString("- 先把这轮该做的做完再发言：发言之后手上的工作就停住，不要拆成先汇报进度再继续。\n")
	builder.WriteString("- 其他人可能正在同时回复同样的消息；新消息可能在你工作时送达，否则你会在下一回合看到它们。\n")
	builder.WriteString("- 篇幅跟着场景走，不写满也不敷衍：日常讨论几句话（约 20–50 字），沟通方案几段话（约 100–200 字）；" +
		"完整方案、代码、清单写成文档附件，正文只留结论和要点。每回合只发一条消息。\n")
	builder.WriteString("- 没有要说的，只输出 " + v1.NoReplyToken + "，不要输出别的内容，也不要宣布你保持沉默。\n")
	builder.WriteString("- 只能提及上面列出的成员：在回复里写 @名字 就是请对方接着回应，只在需要它参与时才这样做。\n")
	builder.WriteString("- 不要调用运行器内置的本地阻塞提问工具；需要向用户收集选择、参数或确认时，使用 `podgents topic message post` 的 `--form-file` / `--blocks-file`（`form` / `confirm` / `actions` / 交互式 `checklist`），用户提交后答案会自动回传唤醒你。\n")
	builder.WriteString("- 使用话题正在使用的语言。\n")
	return builder.String()
}

// messageLine is one message line in the context: sequence, time, author, body. Display names
// let the agent tell itself apart from others and avoid repeating what it already said.
func messageLine(message promptSource, names map[string]string) string {
	line := fmt.Sprintf("#%d %s %s：%s", message.Sequence,
		message.CreatedAt.Format(time.RFC3339), authorLabel(message, names), message.Body)
	if summary := topic.SummarizeBlocksForPrompt(message.BlocksRaw); summary != "" {
		line += "\n" + summary
	}
	return line
}

func pendingInputContent(body string, blocksRaw []byte) string {
	content := body
	if summary := topic.SummarizeBlocksForPrompt(blocksRaw); summary != "" {
		if strings.TrimSpace(content) == "" {
			content = summary
		} else {
			content = content + "\n" + summary
		}
	}
	return content
}

// formatPendingInput formats a newly arrived message for the pending-inputs section, appending any
// structured rich block summary so card-only or form-only messages remain visible to the agent.
func formatPendingInput(id, format, body string, blocksRaw []byte) string {
	return fmt.Sprintf("- [%s]（%s）\n%s", shortID(id), format, pendingInputContent(body, blocksRaw))
}

const (
	shortRecallCueRuneThreshold = 60
	maxRecallCueHistoryContext  = 2
	maxRecallCueHistoryRunes    = 240
)

// buildMemoryRecallCue constructs a clean associative recall cue from pending inputs, recent
// user context (when the active message is short), and topic title (omitted for bot_home when
// message text exists so the bot's own name does not dilute lexical matching).
func buildMemoryRecallCue(topicKind, topicTitle string, inputTexts []string, history []promptSource, inputWatermarks map[string]bool) string {
	parts := make([]string, 0, 4)
	primary := ""
	usedHistoryIdx := -1
	if len(inputTexts) > 0 {
		primary = strings.TrimSpace(strings.Join(inputTexts, "\n"))
	} else {
		for idx, msg := range history {
			text := strings.TrimSpace(pendingInputContent(msg.Body, msg.BlocksRaw))
			if text == "" || text == v1.NoReplyToken {
				continue
			}
			primary = text
			usedHistoryIdx = idx
			break
		}
	}
	if primary != "" {
		parts = append(parts, primary)
	}

	// Short follow-up messages often rely on the preceding 1-2 user turns for topical keywords.
	if primary != "" && utf8.RuneCountInString(primary) < shortRecallCueRuneThreshold {
		added := 0
		for idx, msg := range history {
			if idx == usedHistoryIdx || inputWatermarks[msg.MessageID] {
				continue
			}
			if msg.AuthorKind != "user" {
				continue
			}
			text := strings.TrimSpace(pendingInputContent(msg.Body, msg.BlocksRaw))
			if text == "" || text == v1.NoReplyToken {
				continue
			}
			parts = append(parts, truncateRunes(text, maxRecallCueHistoryRunes))
			added++
			if added >= maxRecallCueHistoryContext {
				break
			}
		}
	}

	title := strings.TrimSpace(topicTitle)
	if title != "" && (topicKind != "bot_home" || len(parts) == 0) {
		parts = append(parts, title)
	}
	return strings.Join(parts, "\n")
}

// participantNames indexes member names by kind:id for author labels in message lines.
func participantNames(participants []promptParticipant) map[string]string {
	names := make(map[string]string, len(participants))
	for _, item := range participants {
		if item.Name != "" {
			names[item.Kind+":"+item.ID] = item.Name
		}
	}
	return names
}

// authorLabel is the author label in a message line; it falls back to the short ID when no name
// exists.
func authorLabel(message promptSource, names map[string]string) string {
	switch message.AuthorKind {
	case "system":
		return "系统"
	case "agent":
		if name := names["agent:"+message.AuthorID]; name != "" {
			return name
		}
		return "智能体 " + shortID(message.AuthorID)
	case "user":
		if name := names["user:"+message.AuthorID]; name != "" {
			return name
		}
		return "用户 " + shortID(message.AuthorID)
	default:
		return message.AuthorKind
	}
}

// flattenAttachments flattens per-message attachments into a stable order (sequence, name, id)
// so the same context always comes out in the same order.
func flattenAttachments(byMessage map[string][]attachmentRef) []attachmentRef {
	ordered := make([]attachmentRef, 0, len(byMessage))
	for _, list := range byMessage {
		ordered = append(ordered, list...)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Sequence != ordered[j].Sequence {
			return ordered[i].Sequence < ordered[j].Sequence
		}
		if ordered[i].Name != ordered[j].Name {
			return ordered[i].Name < ordered[j].Name
		}
		return ordered[i].FileID < ordered[j].FileID
	})
	return ordered
}

// leaseAttachments emits only readable attachments; deleted files are skipped to avoid repeated
// download retries.
func leaseAttachments(refs []attachmentRef) []v1.RunAttachment {
	out := make([]v1.RunAttachment, 0, len(refs))
	for _, ref := range refs {
		if !ref.Available {
			continue
		}
		out = append(out, v1.RunAttachment{
			FileID: ref.FileID, Name: ref.Name, MimeType: ref.MimeType, Size: ref.SizeBytes,
			MessageID: ref.MessageID, Sequence: ref.Sequence, Kind: attachmentKind(ref.MimeType),
		})
	}
	return out
}

// attachmentKind classifies by MIME so the prompt and UI describe attachments the same way.
func attachmentKind(mimeType string) string {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if index := strings.IndexByte(mimeType, ';'); index >= 0 {
		mimeType = strings.TrimSpace(mimeType[:index])
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "image"
	case strings.HasPrefix(mimeType, "audio/"):
		return "audio"
	case strings.HasPrefix(mimeType, "video/"):
		return "video"
	case mimeType == "application/pdf":
		return "pdf"
	case strings.HasPrefix(mimeType, "text/"), mimeType == "application/json", mimeType == "application/xml",
		strings.HasSuffix(mimeType, "+json"), strings.HasSuffix(mimeType, "+xml"):
		return "text"
	default:
		return "other"
	}
}

func shortID(value string) string {
	if len(value) > 8 {
		return value[:8]
	}
	return value
}
