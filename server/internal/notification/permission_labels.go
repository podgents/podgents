package notification

import (
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// permissionLabelByKey mirrors the localized permission labels in web/src/lib/messages.ts,
// keyed by each contract permission spec's LabelKey.
var permissionLabelByKey = map[string][2]string{
	"perm.collab.topic_create":         {"创建话题", "Create topics"},
	"perm.collab.topic_message":        {"发言与回复", "Post and reply"},
	"perm.collab.topic_manage":         {"修改话题状态", "Manage topic status"},
	"perm.collab.subtopic_create":      {"创建子话题", "Create subtopics"},
	"perm.collab.file_upload":          {"上传附件与成果", "Upload files and results"},
	"perm.collab.file_download":        {"下载附件", "Download attachments"},
	"perm.collab.project_read":         {"查看项目", "View projects"},
	"perm.collab.project_manage":       {"管理项目与关联应用", "Manage projects and linked apps"},
	"perm.collab.work_group_manage":    {"管理工作群", "Manage work groups"},
	"perm.collab.automation_manage":    {"管理自动化", "Manage automations"},
	"perm.collab.event_read":           {"查看事件流", "View event stream"},
	"perm.collab.stats_read":           {"查看统计", "View statistics"},
	"perm.app.read":                    {"查看应用与版本", "View apps and versions"},
	"perm.app.create":                  {"创建应用", "Create apps"},
	"perm.app.build":                   {"触发构建", "Trigger builds"},
	"perm.app.config_save":             {"保存环境配置", "Save environment config"},
	"perm.app.release":                 {"发布应用", "Release apps"},
	"perm.app.rollback":                {"回滚发布", "Roll back releases"},
	"perm.app.retry_failed":            {"仅重试失败目标", "Retry failed targets"},
	"perm.app.restart":                 {"重启实例", "Restart instances"},
	"perm.app.scale":                   {"调整副本数", "Scale replicas"},
	"perm.app.logs":                    {"查看实例日志", "View instance logs"},
	"perm.app.metrics":                 {"查看 CPU 与内存", "View CPU and memory"},
	"perm.infra.runtime_local":         {"启用本地运行时", "Turn on the local runtime"},
	"perm.infra.machine_connect":       {"接入机器", "Connect machines"},
	"perm.infra.machine_rename":        {"重命名机器", "Rename machines"},
	"perm.infra.machine_collector":     {"配置机器指标采集", "Configure machine metrics collection"},
	"perm.infra.machine_vdesktop":      {"配置机器虚拟桌面池", "Configure machine virtual desktop pool"},
	"perm.infra.machine_revoke":        {"解除机器纳管", "Revoke machines"},
	"perm.infra.machine_update":        {"推送 Daemon 版本", "Push daemon versions"},
	"perm.infra.machine_shell":         {"机器终端", "Machine terminal"},
	"perm.infra.cluster.pod_exec":      {"Pod 终端", "Pod terminal"},
	"perm.infra.cluster_adopt":         {"纳管已有集群", "Adopt clusters"},
	"perm.infra.cluster_create":        {"创建集群", "Create clusters"},
	"perm.infra.cluster_detach":        {"移出集群", "Detach clusters"},
	"perm.infra.cluster_destroy":       {"销毁集群", "Destroy clusters"},
	"perm.infra.node_manage":           {"加入与移出节点", "Manage nodes"},
	"perm.infra.environment_manage":    {"管理环境", "Manage environments"},
	"perm.infra.ingress_manage":        {"管理入口", "Manage ingress"},
	"perm.infra.cert_manage":           {"管理证书", "Manage certificates"},
	"perm.infra.alert_manage":          {"管理告警规则", "Manage alert rules"},
	"perm.infra.alert_respond":         {"处置告警事件", "Respond to alert events"},
	"perm.infra.read":                  {"查看集群与节点", "View clusters and nodes"},
	"perm.workspace.settings":          {"修改空间设置", "Change workspace settings"},
	"perm.workspace.repo_read":         {"查看工作空间仓库", "View workspace repositories"},
	"perm.workspace.member_invite":     {"邀请成员", "Invite members"},
	"perm.workspace.member_remove":     {"移除成员", "Remove members"},
	"perm.workspace.member_grant_app":  {"授予应用授权", "Grant app access"},
	"perm.workspace.member_role":       {"分配成员角色", "Assign member roles"},
	"perm.workspace.role_manage":       {"管理角色", "Manage roles"},
	"perm.workspace.role_transfer":     {"转交超管", "Transfer superadmin"},
	"perm.workspace.delete":            {"删除空间", "Delete workspace"},
	"perm.workspace.connection_manage": {"管理公共连接", "Manage connections"},
	"perm.workspace.agent_manage_any":  {"管理全部智能体", "Manage all agents"},
	"perm.workspace.skill_manage":      {"管理技能目录", "Manage skills"},
	"perm.workspace.field_define":      {"管理扩展字段", "Define custom fields"},
	"perm.workspace.audit_read":        {"查看审计日志", "View audit logs"},
}

// LocalizedPermissionLabel resolves a contract permission point to a localized, user-friendly
// name via v1.PermissionSpecFor, falling back cleanly without exposing raw permission IDs.
func LocalizedPermissionLabel(locale, point, fallback string) string {
	zh := normalizeLocale(locale) == "zh-CN"
	if spec, ok := v1.PermissionSpecFor(v1.PermissionPoint(strings.TrimSpace(point))); ok {
		if pair, found := permissionLabelByKey[spec.LabelKey]; found {
			if zh {
				return pair[0]
			}
			return pair[1]
		}
	}
	return fallbackName(fallback, "运维操作", "Operation", locale)
}
