package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Context assembly splits prompts into a stable cacheable Prefix (role prompt, skill names/versions,
// tool rules) and a Dynamic turn context (topic background, ordered messages, attachments, pending
// inputs, and trigger source). Budget trimming applies only to dynamic messages.
type promptSource struct {
	MessageID       string
	Sequence        int64
	AuthorKind      string
	AuthorID        string
	Body            string
	BlocksRaw       []byte
	ReplyToSequence int64
	CreatedAt       time.Time
	Truncated       bool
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
	TopicTitle           string
	TopicKind            string
	BotEnabled           bool
	Prefix               string
	PrefixHash           string
	TopicStateHash       string
	Dynamic              string
	ResumePrompt         string
	ResumeAfterSequence  int64
	Sources              []v1.ContextSource
	Attachments          []v1.RunAttachment
	TrimmedMessages      int
	EstimatedTokens      int
	DeltaEstimatedTokens int
	BudgetTokens         int
}

// estimateTokens is a deterministic rough estimate (~3 characters per token) for budget trimming.
func estimateTokens(text string) int {
	runes := utf8.RuneCountInString(text)
	if runes == 0 {
		return 0
	}
	return (runes + 2) / 3
}

// truncateRunes slices value to at most limit runes and appends an ellipsis if truncated.
func truncateRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	count := 0
	for i := range value {
		if count == limit {
			return value[:i] + "…"
		}
		count++
	}
	return value
}

// hasPermissionPoint reports whether the run's grant snapshot includes point.
func hasPermissionPoint(points []string, point v1.PermissionPoint) bool {
	target := string(point)
	for _, item := range points {
		if strings.TrimSpace(item) == target {
			return true
		}
	}
	return false
}

func shortID(value string) string {
	if len(value) > 8 {
		return value[:8]
	}
	return value
}

// assembleContext assembles the stable prefix, dynamic context, and optional delta resume prompt.
func (s *Service) assembleContext(ctx context.Context, q pgx.Tx, workspaceID, topicID string, execution *agent.Execution,
	run Run, inputs []RunInput, plan *sessionPlan) (promptContext, error) {
	budget := s.opts.ContextBudgetTokens
	if run.AttemptCount >= 1 && strings.TrimSpace(run.FailureReason) == "context_overflow" && budget > 4000 {
		budget = budget / 2
		if budget < 4000 {
			budget = 4000
		}
	}
	topicRow, err := s.loadTopicPromptRow(ctx, q, workspaceID, topicID)
	if err != nil {
		return promptContext{}, err
	}
	projectBlock, err := s.loadProjectPromptBlock(ctx, q, workspaceID, topicID, topicRow)
	if err != nil {
		return promptContext{}, err
	}
	topicRow.ProjectContext = projectBlock

	history, err := s.loadPromptMessages(ctx, q, workspaceID, topicID, run.InputWatermark)
	if err != nil {
		return promptContext{}, err
	}

	inputMessageIDs := make([]string, 0, len(inputs))
	inputWatermarks := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		if input.MessageID != "" {
			inputMessageIDs = append(inputMessageIDs, input.MessageID)
			inputWatermarks[input.MessageID] = true
		}
	}
	inputBodies, rawInputTexts, err := s.loadPendingInputMessages(ctx, q, workspaceID, topicID, inputMessageIDs)
	if err != nil {
		return promptContext{}, err
	}
	joinedInputs := strings.Join(inputBodies, "\n")
	inputsTokens := estimateTokens(joinedInputs)

	firstRun := false
	if run.AttemptCount == 0 {
		firstRun, err = s.firstRunOnTopic(ctx, q, workspaceID, topicID, run.ID)
		if err != nil {
			return promptContext{}, err
		}
	}
	reposBlock := repositoryGrantHint()
	if hasPermissionPoint(execution.PermissionPoints, v1.PermRepoRead) {
		repositories, loadErr := s.loadPromptRepositories(ctx, q, workspaceID)
		if loadErr != nil {
			return promptContext{}, loadErr
		}
		reposBlock = repositoryRoster(repositories)
	}
	canPost := hasPermissionPoint(execution.PermissionPoints, v1.PermTopicMessage)
	intro := promptIntro(topicID, topicRow, run, firstRun, len(inputBodies), canPost)

	recallCue := buildMemoryRecallCue(topicRow.Kind, topicRow.Title, rawInputTexts, history, inputWatermarks)
	botCtx, botErr := s.loadBotPromptContext(ctx, q, workspaceID, execution.AgentID, run.WorkItemID, recallCue)
	if botErr != nil {
		return promptContext{}, botErr
	}
	botEnabled := botCtx != nil && botCtx.Enabled
	prefix := buildPrefixFor(execution, budget, botEnabled)
	sum := sha256.Sum256([]byte(prefix))
	prefixHash := "sha256:" + hex.EncodeToString(sum[:])
	prefixTokens := estimateTokens(prefix)

	dynamicBudget := budget - prefixTokens
	if dynamicBudget < 400 {
		dynamicBudget = 400
	}
	var latestArchiveEndSeq int64
	if topicRow.Kind == "bot_home" {
		if botCtx == nil {
			botCtx = &botPromptContext{MemoryMax: defaultBotMemoryMaxBytes}
		}
		botCtx.TopicID = topicID
		archives, archiveTotal, maxEndSeq, archErr := loadPromptArchives(ctx, q, workspaceID, execution.AgentID, topicID, recallCue)
		if archErr != nil {
			return promptContext{}, archErr
		}
		botCtx.Archives = archives
		botCtx.ArchiveTotal = archiveTotal
		latestArchiveEndSeq = maxEndSeq
	}
	botBlock := renderBotPromptSection(execution.AgentID, topicID, topicRow.Kind, botCtx)

	// Select history newest-to-oldest within dynamicBudget, capping archived bot_home tail to a warm anchor.
	selected := make([]promptSource, 0, len(history))
	used := estimateTokens(topicRow.Background) + estimateTokens(topicRow.GroupPrompt) +
		estimateTokens(topicRow.ProjectContext) +
		inputsTokens + estimateTokens(intro) + estimateTokens(botBlock) + estimateTokens(reposBlock)
	var omitted, archivedOmitted int
	var omittedNewest, omittedOldest int64
	var archivedOldest, archivedNewest int64
	anchorCount := 0
	anchorTokens := 0
	for index, message := range history {
		if inputWatermarks[message.MessageID] {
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
	participants, err := s.loadPromptParticipants(ctx, q, workspaceID, topicID)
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
		deltaBudget := budget - inputsTokens - 256
		if plan.PrevTopicStateHash != "" && plan.PrevTopicStateHash != topicStateHash {
			deltaBudget -= estimateTokens(topicRow.Background) + estimateTokens(topicRow.GroupPrompt) +
				estimateTokens(topicRow.ProjectContext) + estimateTokens(reposBlock)
		}
		deltaMessages, deltaOmitted, deltaOmittedOldest, deltaOmittedNewest =
			selectDeltaMessages(history, resumeAfterSeq, inputWatermarks, deltaBudget)
	}

	rawAttachmentIDs := make([]string, 0, len(messageIDs)+len(deltaMessages)+len(inputMessageIDs))
	rawAttachmentIDs = append(rawAttachmentIDs, messageIDs...)
	for _, msg := range deltaMessages {
		rawAttachmentIDs = append(rawAttachmentIDs, msg.MessageID)
	}
	rawAttachmentIDs = append(rawAttachmentIDs, inputMessageIDs...)
	attachmentMessageIDs := sqlkit.UniqueNonEmpty(rawAttachmentIDs)

	attachments, err := s.loadAttachments(ctx, q, workspaceID, attachmentMessageIDs)
	if err != nil {
		return promptContext{}, err
	}
	orderedAttachments := flattenAttachments(attachments)
	leaseAtts := leaseAttachments(orderedAttachments)

	var builder strings.Builder
	builder.WriteString(intro)
	if bg := strings.TrimSpace(topicRow.Background); bg != "" {
		builder.WriteString("\n### 背景\n")
		builder.WriteString(bg)
		builder.WriteByte('\n')
	}
	if gp := strings.TrimSpace(topicRow.GroupPrompt); gp != "" {
		builder.WriteString("\n### 工作群约定（")
		builder.WriteString(topicRow.GroupName)
		builder.WriteString("）\n")
		builder.WriteString(gp)
		builder.WriteByte('\n')
	}
	builder.WriteString(routingPrompt(topicID, topicRow, participants))
	builder.WriteString(topicRow.ProjectContext)
	builder.WriteString(botBlock)
	builder.WriteString(reposBlock)
	builder.WriteString("\n## 成员\n")
	builder.WriteString(participantRoster(participants, execution.Name, execution.AgentID))
	if archivedOmitted > 0 {
		fmt.Fprintf(&builder, "\n> 较早消息（序号 #%d–#%d，共 %d 条）已归档至上方阶段摘要，如需精确原文可用 `podgents topic message list %s --after-sequence %d --to-sequence %d` 回溯。\n",
			archivedOldest, archivedNewest, archivedOmitted, topicID, archivedOldest-1, archivedNewest)
	}
	if omitted > 0 {
		fmt.Fprintf(&builder, "\n> 上下文按预算裁剪：省略 %d 条较早消息（序号 %d–%d）。需要时请明确说明信息不足。\n",
			omitted, omittedOldest, omittedNewest)
	}
	builder.WriteString("\n## 消息（按话题内序号）\n")
	for _, message := range selected {
		builder.WriteString(messageLine(message, names))
		builder.WriteByte('\n')
		for _, ref := range attachments[message.MessageID] {
			state := "可读"
			if !ref.Available {
				state = "不可用（文件已删除，未读取）"
			}
			fmt.Fprintf(&builder, "  - 附件 %s（%s，%s）%s\n", ref.Name, attachmentKind(ref.MimeType), shortID(ref.FileID), state)
		}
		if message.Truncated {
			builder.WriteString("  （该条消息因预算被截断）\n")
		}
	}
	if len(inputBodies) > 0 {
		builder.WriteString("\n## 已交付给本次运行的新输入（尚未处理）\n")
		builder.WriteString(joinedInputs)
		for _, ref := range orderedAttachments {
			if !inputWatermarks[ref.MessageID] {
				continue
			}
			fmt.Fprintf(&builder, "  - 附件 %s（%s，来自 #%d）\n", ref.Name, attachmentKind(ref.MimeType), ref.Sequence)
		}
		builder.WriteByte('\n')
	}
	if len(orderedAttachments) > 0 {
		builder.WriteString("\n## 附件\n")
		fmt.Fprintf(&builder, "本次上下文共 %d 个附件。执行端会把内容取到工作目录并给出本地路径；"+
			"图片按本地文件读取，不要凭文件名猜测内容。取不到的文件必须如实说明，不得假装已读取。\n",
			len(orderedAttachments))
	}

	builder.WriteString("\n## 如何回应\n")
	builder.WriteString(respondingGuidelinesForKind(topicRow.Kind, topicRow.Mode, run.Trigger, countAgentParticipants(participants)))
	if botCtx != nil && botCtx.Wakeup != nil && botCtx.Wakeup.isAutonomous() {
		builder.WriteString("- 本次为自主唤醒：若检查后无实质进展、无新发现且不需要人工介入，请勿发消息，仅输出 " + v1.NoReplyToken + " 保持静默。\n")
	}

	var resumePrompt string
	if plan != nil && plan.CanResume {
		if topicRow.Kind == "bot_home" {
			resumePrompt = buildBotResumePrompt(execution, run, prefixHash, plan, botCtx,
				deltaMessages, names, attachments, inputBodies, inputWatermarks, leaseAtts, canPost)
		} else {
			resumePrompt = buildTopicResumePrompt(topicID, topicRow, execution, run, prefixHash,
				topicStateHash, plan, botCtx, participants, reposBlock,
				deltaMessages, names, attachments, inputBodies, inputWatermarks,
				leaseAtts, deltaOmitted, deltaOmittedOldest, deltaOmittedNewest, canPost)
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
		Attachments:          leaseAtts,
		TrimmedMessages:      omitted,
		EstimatedTokens:      prefixTokens + used,
		DeltaEstimatedTokens: estimateTokens(resumePrompt),
		BudgetTokens:         budget,
	}, nil
}
