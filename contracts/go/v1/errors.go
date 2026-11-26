package v1

import (
	"fmt"
	"net/http"
	"sort"
)

// ErrorCode is a stable error code shared across the API, CLI, tool proxy, and UI.
// The UI resolves localized copy by MessageKey and never translates the code itself;
// raw third-party diagnostics pass through unchanged.
type ErrorCode string

const (
	// Identity, workspace, and authorization
	ErrUnauthorized       ErrorCode = "unauthorized"
	ErrInvalidCredentials ErrorCode = "invalid_credentials"
	ErrSessionExpired     ErrorCode = "session_expired"
	ErrForbidden          ErrorCode = "forbidden"
	ErrInvitationInvalid  ErrorCode = "invitation_invalid"
	ErrDeleteBlocked      ErrorCode = "workspace_delete_blocked"
	ErrWorkspaceScope     ErrorCode = "workspace_scope_mismatch"
	ErrRoleRequired       ErrorCode = "role_required"
	ErrAppNotAuthorized   ErrorCode = "app_not_authorized"
	ErrAgentUsageDenied   ErrorCode = "agent_usage_denied"

	// Generic request semantics
	ErrInvalidArgument   ErrorCode = "invalid_argument"
	ErrNotFound          ErrorCode = "not_found"
	ErrConflict          ErrorCode = "conflict"
	ErrPrecondition      ErrorCode = "precondition_failed"
	ErrUnsupported       ErrorCode = "unsupported"
	ErrIdempotencyReuse  ErrorCode = "idempotency_key_reused"
	ErrRateLimited       ErrorCode = "rate_limited"
	ErrOperationInFlight ErrorCode = "operation_in_progress"

	// One-time elevation
	ErrElevationRequired ErrorCode = "elevation_required"
	ErrElevationDenied   ErrorCode = "elevation_denied"
	ErrElevationExpired  ErrorCode = "elevation_expired"
	ErrOperationVoided   ErrorCode = "operation_voided"
	ErrResultUnknown     ErrorCode = "operation_result_unknown"

	// Execution and recovery
	ErrMachineOffline         ErrorCode = "machine_offline"
	ErrToolNotInstalled       ErrorCode = "tool_not_installed"
	ErrToolNotAuthenticated   ErrorCode = "tool_not_authenticated"
	ErrToolVersionUnsupported ErrorCode = "tool_version_unsupported"
	ErrInputQueued            ErrorCode = "input_queued"
	ErrSessionUnavailable     ErrorCode = "session_unavailable"
	ErrWorkspaceDirMissing    ErrorCode = "workspace_dir_missing"
	ErrContextBudget          ErrorCode = "context_budget_exceeded"
	ErrLeaseLost              ErrorCode = "lease_lost"
	ErrAttemptSuperseded      ErrorCode = "attempt_superseded"

	// Application delivery and infrastructure
	ErrPrecheckFailed       ErrorCode = "precheck_failed"
	ErrTargetFailed         ErrorCode = "target_failed"
	ErrPartialSuccess       ErrorCode = "partial_success"
	ErrSecretRefUnavailable ErrorCode = "secret_ref_unavailable"
	ErrTargetGone           ErrorCode = "target_gone"
	ErrConfigNotEffective   ErrorCode = "config_not_effective"
	ErrClusterUnreachable   ErrorCode = "cluster_unreachable"
	ErrClusterCapability    ErrorCode = "cluster_capability_missing"
	ErrCertExpired          ErrorCode = "cert_expired"
	ErrDNSUnresolved        ErrorCode = "dns_unresolved"
	ErrIngressNotReady      ErrorCode = "ingress_not_ready"
	ErrCollectorStale       ErrorCode = "sample_stale"

	// Service itself
	ErrInternal    ErrorCode = "internal_error"
	ErrUnavailable ErrorCode = "unavailable"
	ErrTimeout     ErrorCode = "timeout"
)

// ErrorSpec is the contract definition of an error code.
type ErrorSpec struct {
	Code       ErrorCode `json:"code"`
	HTTPStatus int       `json:"http_status"`
	// Retryable means the same request can be safely retried once conditions improve, not that external actions may be blindly replayed.
	Retryable bool `json:"retryable"`
	// MessageKey is the localization key in the form error.<code>; both language resources must be complete.
	MessageKey string `json:"message_key"`
	// Description documents the semantics for developers and review; it is not shown to end users.
	Description string `json:"description"`
}

// ErrorCodeEntry is the published error code catalog entry: an ErrorSpec plus details conventions.
type ErrorCodeEntry struct {
	ErrorSpec
	// DetailsKeys are the structured details keys the code must carry under any sub-reason;
	// clients use them to distinguish sub-reasons instead of parsing human-readable text. Empty means details are optional or free-form.
	DetailsKeys []string `json:"details_keys,omitempty"`
	// DetailsReasonValues lists the allowed details.reason values (machine-enumerable).
	DetailsReasonValues []string `json:"details_reason_values,omitempty"`
	// DetailsReasonKeys adds required keys per details.reason.
	// For example unsupported needs phase only for not_implemented; environment cases (e.g. streaming_unsupported)
	// only need operation_id and must not fake a phase.
	DetailsReasonKeys map[string][]string `json:"details_reason_keys,omitempty"`
}

// details.reason values for unsupported.
const (
	// DetailsReasonNotImplemented means the endpoint is not implemented; details.phase is also required.
	DetailsReasonNotImplemented = "not_implemented"
	// DetailsReasonStreamingUnsupported means the transport/proxy does not support streaming (an environment capability issue).
	DetailsReasonStreamingUnsupported = "streaming_unsupported"
	// DetailsReasonEmailNotConfigured means the instance has no mail channel configured, so invitation/reset emails cannot be sent.
	DetailsReasonEmailNotConfigured = "email_not_configured"
	// DetailsReasonProviderNotConfigured means this login method has no client credentials configured on the instance.
	DetailsReasonProviderNotConfigured = "provider_not_configured"
	// DetailsReasonToolNotInstalled means the selected machine does not have the tool installed/detected (pre-save check).
	DetailsReasonToolNotInstalled = "tool_not_installed"
	// DetailsReasonToolVersionUnsupported means the tool version is below the supported minimum.
	DetailsReasonToolVersionUnsupported = "tool_version_unsupported"
	// DetailsReasonToolCapabilityUnsupported means the selected tool explicitly does not support this advanced item (Skills/MCP/model).
	DetailsReasonToolCapabilityUnsupported = "tool_capability_unsupported"
	// DetailsReasonToolCapabilityUnverified means the tool did not report a verification result for this capability, which is not treated as supported.
	DetailsReasonToolCapabilityUnverified = "tool_capability_unverified"
)

var errorSpecs = map[ErrorCode]ErrorSpec{
	ErrUnauthorized:       {ErrUnauthorized, http.StatusUnauthorized, false, "error.unauthorized", "缺少或无法识别凭据"},
	ErrInvalidCredentials: {ErrInvalidCredentials, http.StatusUnauthorized, false, "error.invalid_credentials", "邮箱或密码不正确（不区分账号是否存在）"},
	ErrSessionExpired:     {ErrSessionExpired, http.StatusUnauthorized, false, "error.session_expired", "会话过期或已撤销，需要重新登录"},
	ErrForbidden:          {ErrForbidden, http.StatusForbidden, false, "error.forbidden", "已认证但无权执行该操作"},
	ErrInvitationInvalid:  {ErrInvitationInvalid, http.StatusGone, false, "error.invitation_invalid", "邀请已过期、已撤销或已使用"},
	ErrDeleteBlocked:      {ErrDeleteBlocked, http.StatusConflict, false, "error.workspace_delete_blocked", "空间仍有在途操作或未收口的外部资源"},
	ErrWorkspaceScope:     {ErrWorkspaceScope, http.StatusForbidden, false, "error.workspace_scope_mismatch", "目标资源不属于当前工作空间"},
	ErrRoleRequired:       {ErrRoleRequired, http.StatusForbidden, false, "error.role_required", "当前空间角色不足"},
	ErrAppNotAuthorized:   {ErrAppNotAuthorized, http.StatusForbidden, false, "error.app_not_authorized", "成员未获得该应用授权"},
	ErrAgentUsageDenied:   {ErrAgentUsageDenied, http.StatusForbidden, false, "error.agent_usage_denied", "私有 Agent 仅创建者可触发"},

	ErrInvalidArgument:   {ErrInvalidArgument, http.StatusBadRequest, false, "error.invalid_argument", "请求字段缺失、格式或范围错误"},
	ErrNotFound:          {ErrNotFound, http.StatusNotFound, false, "error.not_found", "资源不存在或对当前主体不可见"},
	ErrConflict:          {ErrConflict, http.StatusConflict, false, "error.conflict", "资源当前状态与请求冲突"},
	ErrPrecondition:      {ErrPrecondition, http.StatusPreconditionFailed, false, "error.precondition_failed", "前置条件不满足，例如版本过期"},
	ErrUnsupported:       {ErrUnsupported, http.StatusUnprocessableEntity, false, "error.unsupported", "目标环境或工具不支持该能力（details.reason=streaming_unsupported 等），或端点尚未实现（details.reason=not_implemented，见 details.phase）"},
	ErrIdempotencyReuse:  {ErrIdempotencyReuse, http.StatusConflict, false, "error.idempotency_key_reused", "同一幂等键用于了不同的请求体"},
	ErrRateLimited:       {ErrRateLimited, http.StatusTooManyRequests, true, "error.rate_limited", "超出速率限制"},
	ErrOperationInFlight: {ErrOperationInFlight, http.StatusConflict, true, "error.operation_in_progress", "同一逻辑操作正在执行"},

	ErrElevationRequired: {ErrElevationRequired, http.StatusForbidden, false, "error.elevation_required", "Agent 缺少权限点，需要单次提权"},
	ErrElevationDenied:   {ErrElevationDenied, http.StatusForbidden, false, "error.elevation_denied", "提权被拒绝或批准人不具备资格"},
	ErrElevationExpired:  {ErrElevationExpired, http.StatusGone, false, "error.elevation_expired", "提权申请已失效，晚到批准不能复活"},
	ErrOperationVoided:   {ErrOperationVoided, http.StatusGone, false, "error.operation_voided", "操作已因运行结束、参数变化或撤权作废"},
	ErrResultUnknown:     {ErrResultUnknown, http.StatusConflict, false, "error.operation_result_unknown", "外部结果不明，需先核验再决定是否重试"},

	ErrMachineOffline:         {ErrMachineOffline, http.StatusConflict, true, "error.machine_offline", "执行机器离线，等待恢复，不迁移机器"},
	ErrToolNotInstalled:       {ErrToolNotInstalled, http.StatusUnprocessableEntity, false, "error.tool_not_installed", "机器上未安装该工具"},
	ErrToolNotAuthenticated:   {ErrToolNotAuthenticated, http.StatusUnprocessableEntity, false, "error.tool_not_authenticated", "工具未登录"},
	ErrToolVersionUnsupported: {ErrToolVersionUnsupported, http.StatusUnprocessableEntity, false, "error.tool_version_unsupported", "工具版本低于支持下限"},
	ErrInputQueued:            {ErrInputQueued, http.StatusAccepted, false, "error.input_queued", "已入队，将在当前执行结束后续接"},
	ErrSessionUnavailable:     {ErrSessionUnavailable, http.StatusConflict, false, "error.session_unavailable", "会话不可用，需重建背景"},
	ErrWorkspaceDirMissing:    {ErrWorkspaceDirMissing, http.StatusConflict, false, "error.workspace_dir_missing", "工作目录缺失，已按策略重建"},
	ErrContextBudget:          {ErrContextBudget, http.StatusUnprocessableEntity, false, "error.context_budget_exceeded", "上下文超出预算，已裁剪并保留来源"},
	ErrLeaseLost:              {ErrLeaseLost, http.StatusConflict, true, "error.lease_lost", "租约已失效，需要重新领取"},
	ErrAttemptSuperseded:      {ErrAttemptSuperseded, http.StatusConflict, false, "error.attempt_superseded", "迟到的旧尝试回报，不覆盖新尝试"},

	ErrPrecheckFailed:       {ErrPrecheckFailed, http.StatusUnprocessableEntity, false, "error.precheck_failed", "发布预校验不满足"},
	ErrTargetFailed:         {ErrTargetFailed, http.StatusConflict, false, "error.target_failed", "某个部署目标失败"},
	ErrPartialSuccess:       {ErrPartialSuccess, http.StatusConflict, false, "error.partial_success", "部分目标成功，整体不成功"},
	ErrSecretRefUnavailable: {ErrSecretRefUnavailable, http.StatusConflict, false, "error.secret_ref_unavailable", "快照引用的敏感版本不可用"},
	ErrTargetGone:           {ErrTargetGone, http.StatusConflict, false, "error.target_gone", "目标集群或环境已不存在"},
	ErrConfigNotEffective:   {ErrConfigNotEffective, http.StatusConflict, false, "error.config_not_effective", "配置已保存但未生效"},
	ErrClusterUnreachable:   {ErrClusterUnreachable, http.StatusConflict, true, "error.cluster_unreachable", "集群不可达"},
	ErrClusterCapability:    {ErrClusterCapability, http.StatusUnprocessableEntity, false, "error.cluster_capability_missing", "集群缺少所需能力"},
	ErrCertExpired:          {ErrCertExpired, http.StatusConflict, false, "error.cert_expired", "证书已过期"},
	ErrDNSUnresolved:        {ErrDNSUnresolved, http.StatusConflict, true, "error.dns_unresolved", "域名未解析到目标入口"},
	ErrIngressNotReady:      {ErrIngressNotReady, http.StatusConflict, true, "error.ingress_not_ready", "入口未就绪"},
	ErrCollectorStale:       {ErrCollectorStale, http.StatusOK, true, "error.sample_stale", "采集样本过期，不当作零值"},

	ErrInternal:    {ErrInternal, http.StatusInternalServerError, true, "error.internal_error", "服务内部错误"},
	ErrUnavailable: {ErrUnavailable, http.StatusServiceUnavailable, true, "error.unavailable", "服务暂不可用"},
	ErrTimeout:     {ErrTimeout, http.StatusGatewayTimeout, true, "error.timeout", "上游或操作超时"},
}

// errorDetailsKeys declares structured details keys required under any sub-reason.
// Kept separate to avoid positional arguments for every error code.
var errorDetailsKeys = map[ErrorCode][]string{
	ErrUnsupported:       {"operation_id"},
	ErrElevationRequired: {"operation_id"},
}

// errorDetailsReasons declares the allowed details.reason values per error code.
var errorDetailsReasons = map[ErrorCode][]string{
	ErrUnsupported: {
		DetailsReasonNotImplemented, DetailsReasonStreamingUnsupported,
		DetailsReasonEmailNotConfigured, DetailsReasonProviderNotConfigured,
		DetailsReasonToolNotInstalled, DetailsReasonToolVersionUnsupported,
		DetailsReasonToolCapabilityUnsupported, DetailsReasonToolCapabilityUnverified,
	},
}

// errorDetailsReasonKeys declares keys additionally required for a specific reason.
// "Environment unsupported" and "not implemented" share the unsupported code, but the former must not fake a phase.
var errorDetailsReasonKeys = map[ErrorCode]map[string][]string{
	ErrUnsupported: {
		DetailsReasonNotImplemented: {"phase"},
	},
}

// ErrorSpecs returns all error code definitions sorted by Code, for doc/schema generation and frontend use.
func ErrorSpecs() []ErrorCodeEntry {
	out := make([]ErrorCodeEntry, 0, len(errorSpecs))
	for _, spec := range errorSpecs {
		out = append(out, ErrorCodeEntry{
			ErrorSpec:           spec,
			DetailsKeys:         errorDetailsKeys[spec.Code],
			DetailsReasonValues: errorDetailsReasons[spec.Code],
			DetailsReasonKeys:   errorDetailsReasonKeys[spec.Code],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Spec returns the error code definition. Unregistered codes return false; controllers must not return unregistered codes.
func Spec(code ErrorCode) (ErrorSpec, bool) {
	spec, ok := errorSpecs[code]
	return spec, ok
}

// DetailsKeysFor returns the structured details keys required for the code.
func DetailsKeysFor(code ErrorCode) []string {
	return errorDetailsKeys[code]
}

// DetailsReasonValues returns the allowed details.reason values for the code.
func DetailsReasonValues(code ErrorCode) []string {
	return errorDetailsReasons[code]
}

// DetailsReasonKeys returns the details keys additionally required for a specific reason.
func DetailsReasonKeys(code ErrorCode, reason string) []string {
	return errorDetailsReasonKeys[code][reason]
}

// Retryable reports whether the code allows a safe retry of the same request.
func Retryable(code ErrorCode) bool {
	spec, ok := errorSpecs[code]
	return ok && spec.Retryable
}

// APIError is the single structure for all API error responses (ErrorResponse.error in OpenAPI).
type APIError struct {
	Code          ErrorCode      `json:"code"`
	MessageKey    string         `json:"message_key"`
	Message       string         `json:"message,omitempty"`
	SchemaVersion string         `json:"schema_version"`
	Retryable     bool           `json:"retryable"`
	Details       map[string]any `json:"details,omitempty"`
	RequestID     string         `json:"request_id,omitempty"`
	TraceID       string         `json:"trace_id,omitempty"`
}

// NewAPIError builds the response body for an error code. details holds only safely displayable structured info
// and must not contain secrets, credentials, or other workspace content.
func NewAPIError(code ErrorCode, details map[string]any) APIError {
	spec, ok := errorSpecs[code]
	if !ok {
		spec = errorSpecs[ErrInternal]
	}
	return APIError{
		Code:          spec.Code,
		MessageKey:    spec.MessageKey,
		Retryable:     spec.Retryable,
		SchemaVersion: SchemaVersion,
		Details:       details,
	}
}

// Error makes APIError implement error for internal server-side propagation.
func (e APIError) Error() string {
	return fmt.Sprintf("api error %s (%s)", e.Code, e.MessageKey)
}
