package release

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const maxLogBytes = 1 << 20

var (
	dnsLabelPattern     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	dnsSubdomainPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// LogQuery specifies parameters for fetching or following instance logs.
type LogQuery struct {
	ClusterID string
	Pod       string
	Container string
	Tail      int
	Since     string
	Keyword   string
	Follow    bool
}

// LogLine is one kubelet log entry with an optional RFC3339Nano timestamp.
type LogLine struct {
	Timestamp string `json:"timestamp,omitempty"`
	Text      string `json:"text"`
}

// LogPage is the result of a single log query.
type LogPage struct {
	Pod           string    `json:"pod"`
	ClusterID     string    `json:"cluster_id"`
	Namespace     string    `json:"namespace"`
	Container     string    `json:"container"`
	Lines         []LogLine `json:"lines"`
	Returned      int       `json:"returned"`
	Truncated     bool      `json:"truncated"`
	NextSince     string    `json:"next_since,omitempty"`
	RetentionNote string    `json:"retention_note"`
	ObservedAt    time.Time `json:"observed_at"`
}

// Stable reason codes for instance log read/stream failures.
const (
	LogReasonForbidden          = "log_forbidden"
	LogReasonTimeout            = "log_stream_timeout"
	LogReasonCanceled           = "log_stream_canceled"
	LogReasonTruncated          = "log_stream_truncated"
	LogReasonBroken             = "log_stream_broken"
	LogReasonUnavailable        = "log_unavailable"
	LogReasonClusterUnreachable = "cluster_unreachable"
)

func (s *Service) resolveLogTarget(ctx context.Context, workspaceID, appID, environmentID string,
	q LogQuery) (selectedTarget, string, error) {
	if !dnsSubdomainPattern.MatchString(q.Pod) || len(q.Pod) > 253 {
		return selectedTarget{}, "", errInvalid("pod", "must_be_dns1123_subdomain")
	}
	container := firstNonEmpty(q.Container, "app")
	if !dnsLabelPattern.MatchString(container) || len(container) > 63 {
		return selectedTarget{}, "", errInvalid("container", "must_be_dns1123_label")
	}
	targets, err := s.selectTargets(ctx, workspaceID, appID, environmentID, nil)
	if err != nil {
		return selectedTarget{}, "", err
	}
	if q.ClusterID != "" {
		for _, target := range targets {
			if target.ClusterID == q.ClusterID {
				return target, container, nil
			}
		}
		return selectedTarget{}, "", errNotFound("cluster_not_a_target")
	}
	if len(targets) != 1 {
		return selectedTarget{}, "", v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"reason":  "cluster_id_required",
			"detail":  "该应用环境有多个部署目标，查询实例日志必须指定 cluster_id",
			"targets": clusterIDsOfSelected(targets),
		})
	}
	return targets[0], container, nil
}

func logPath(namespace, pod, container string, q LogQuery, tail int) string {
	query := url.Values{}
	query.Set("container", container)
	query.Set("timestamps", "true")
	if tail > 0 {
		query.Set("tailLines", strconv.Itoa(tail))
	}
	if q.Since != "" {
		query.Set("sinceTime", q.Since)
	}
	if q.Follow {
		query.Set("follow", "true")
	}
	return "/api/v1/namespaces/" + namespace + "/pods/" + pod + "/log?" + query.Encode()
}

func logTimeoutOrCanceled(err error) (error, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": LogReasonCanceled, "detail": "日志读取已被调用方取消",
		}), true
	case isTimeoutError(err):
		return v1.NewAPIError(v1.ErrTimeout, map[string]any{
			"reason": LogReasonTimeout, "detail": "读取实例日志超时，请稍后重试",
		}), true
	}
	return nil, false
}

// isTimeoutError detects context deadlines and HTTP body read timeouts via the Timeout() interface.
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}

func logOpenError(err error) error {
	if mapped, ok := logTimeoutOrCanceled(err); ok {
		return mapped
	}
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
		"reason": LogReasonClusterUnreachable, "detail": "读取实例日志失败",
	})
}

func logReadError(err error) error {
	if mapped, ok := logTimeoutOrCanceled(err); ok {
		return mapped
	}
	return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
		"reason": LogReasonBroken, "detail": "日志跟随已断开，请重新连接",
	})
}

func logStatusError(status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{
			"reason":      LogReasonForbidden,
			"detail":      fmt.Sprintf("集群拒绝读取实例日志（HTTP %d）；请确认集群 RBAC 允许 pods/log", status),
			"http_status": status,
		})
	case status == http.StatusNotFound:
		return errNotFound("pod_or_container_not_found")
	default:
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason":      LogReasonUnavailable,
			"detail":      fmt.Sprintf("读取实例日志返回 HTTP %d", status),
			"http_status": status,
		})
	}
}

// ClassifyLogStreamError classifies a log stream interruption as (stable reason, error code, retryable).
func ClassifyLogStreamError(err error) (string, v1.ErrorCode, bool) {
	if err == nil {
		return "", v1.ErrUnavailable, false
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.Code
		if code == "" {
			code = v1.ErrUnavailable
		}
		if reason, ok := apiErr.Details["reason"].(string); ok && reason != "" {
			return reason, code, v1.Retryable(code)
		}
		return string(code), code, v1.Retryable(code)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return LogReasonCanceled, v1.ErrUnavailable, false
	case isTimeoutError(err):
		return LogReasonTimeout, v1.ErrTimeout, v1.Retryable(v1.ErrTimeout)
	}
	return LogReasonBroken, v1.ErrUnavailable, v1.Retryable(v1.ErrUnavailable)
}

// Logs reads logs once (no follow), applies keyword filtering, and reports retention and truncation notes.
func (s *Service) Logs(ctx context.Context, workspaceID, appID, environmentID string, q LogQuery) (LogPage, error) {
	target, container, err := s.resolveLogTarget(ctx, workspaceID, appID, environmentID, q)
	if err != nil {
		return LogPage{}, err
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return LogPage{}, err
	}
	tail := q.Tail
	if tail <= 0 || tail > s.opts.MaxLogLines {
		tail = s.opts.MaxLogLines
	}
	callCtx, cancel := context.WithTimeout(ctx, client.Timeout())
	defer cancel()
	body, status, err := client.Stream(callCtx, logPath(target.Namespace, q.Pod, container, q, tail))
	if err != nil {
		return LogPage{}, logOpenError(err)
	}
	defer func() {
		if body != nil {
			_ = body.Close()
		}
	}()
	if status < 200 || status >= 300 {
		return LogPage{}, logStatusError(status)
	}
	page := LogPage{
		Pod: q.Pod, ClusterID: target.ClusterID, Namespace: target.Namespace, Container: container,
		RetentionNote: s.opts.LogRetentionNote, ObservedAt: s.now(),
	}
	lines, truncated, err := readLogLines(body, s.opts.MaxLogLines, q.Keyword)
	if err != nil {
		if mapped, ok := logTimeoutOrCanceled(err); ok {
			return LogPage{}, mapped
		}
		return LogPage{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": LogReasonBroken, "detail": "日志读取中断，已返回部分内容",
			"returned": len(lines),
		})
	}
	page.Lines = lines
	page.Returned = len(lines)
	page.Truncated = truncated
	if len(lines) > 0 {
		page.NextSince = lines[len(lines)-1].Timestamp
	}
	return page, nil
}

func readLogLines(reader io.Reader, maxLines int, keyword string) ([]LogLine, bool, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLogBytes)
	lines := make([]LogLine, 0, 64)
	lowerKeyword := strings.ToLower(keyword)
	truncated := false
	for scanner.Scan() {
		parsed := parseLogLine(scanner.Text())
		if keyword != "" && !strings.Contains(strings.ToLower(parsed.Text), lowerKeyword) {
			continue
		}
		if len(lines) >= maxLines {
			truncated = true
			continue
		}
		lines = append(lines, parsed)
	}
	if err := scanner.Err(); err != nil {
		return lines, truncated, err
	}
	return lines, truncated, nil
}

func parseLogLine(line string) LogLine {
	index := strings.IndexByte(line, ' ')
	if index <= 0 {
		return LogLine{Text: line}
	}
	candidate := line[:index]
	if _, err := time.Parse(time.RFC3339Nano, candidate); err != nil {
		return LogLine{Text: line}
	}
	return LogLine{Timestamp: candidate, Text: line[index+1:]}
}

// StreamLogs follows instance logs line by line and maps interruptions to stable reason codes.
func (s *Service) StreamLogs(ctx context.Context, workspaceID, appID, environmentID string, q LogQuery,
	emit func(LogLine) error) error {
	target, container, err := s.resolveLogTarget(ctx, workspaceID, appID, environmentID, q)
	if err != nil {
		return err
	}
	client, err := s.infra.ClusterClientFor(ctx, workspaceID, target.ClusterID)
	if err != nil {
		return err
	}
	body, status, err := client.Stream(ctx, logPath(target.Namespace, q.Pod, container, q, 200))
	if err != nil {
		return logOpenError(err)
	}
	defer func() {
		if body != nil {
			_ = body.Close()
		}
	}()
	if status < 200 || status >= 300 {
		return logStatusError(status)
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), maxLogBytes)
	count := 0
	lowerKeyword := strings.ToLower(q.Keyword)
	for scanner.Scan() {
		parsed := parseLogLine(scanner.Text())
		if q.Keyword != "" && !strings.Contains(strings.ToLower(parsed.Text), lowerKeyword) {
			continue
		}
		count++
		if count > s.opts.MaxLogLines {
			return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
				"reason": LogReasonTruncated,
				"detail": fmt.Sprintf("跟随日志超过 %d 行上限；请缩小时间窗或关键词后重新跟随", s.opts.MaxLogLines),
			})
		}
		if err := emit(parsed); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return logReadError(err)
		}
	}
	if err := scanner.Err(); err != nil {
		return logReadError(err)
	}
	if err := ctx.Err(); err != nil {
		return logReadError(err)
	}
	return nil
}

// RetentionNote returns the configured instance-local log retention note.
func (s *Service) RetentionNote() string { return s.opts.LogRetentionNote }
