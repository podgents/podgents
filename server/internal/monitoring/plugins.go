// Package monitoring provides Categraf plugin schemas, collection configuration management,
// control-plane cluster/container default metric collection, and PostgreSQL partitioned time-series storage.
package monitoring

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// PluginField defines one schema-driven form input for a Categraf plugin.
type PluginField struct {
	Key         string            `json:"key"`
	Type        string            `json:"type"` // string, number, boolean, string_list, select, key_value, duration, secret
	Required    bool              `json:"required,omitempty"`
	Default     any               `json:"default,omitempty"`
	Options     []string          `json:"options,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Label       map[string]string `json:"label"`
	Advanced    bool              `json:"advanced,omitempty"`
}

// PluginSchema describes a Categraf input plugin for dynamic UI form generation and validation.
type PluginSchema struct {
	ID                 string            `json:"id"`
	Category           string            `json:"category"` // host, probe, app, database, middleware, container, custom
	Name               map[string]string `json:"name"`
	DefaultEnabled     bool              `json:"default_enabled"`
	Scopes             []string          `json:"scopes"`
	InstanceWrapper    bool              `json:"instance_wrapper"`
	Fields             []PluginField     `json:"fields"`
	SampleTOML         string            `json:"sample_toml"`
	SupportsNativeTOML bool              `json:"supports_native_toml"`
}

// DefaultHostPlugins are collected automatically by every connected daemon.
var DefaultHostPlugins = []string{"cpu", "mem", "disk", "diskio", "net", "system", "processes"}

var forbiddenCategrafKeys = map[string]bool{
	"relabel_configs":   true,
	"processor_enum":    true,
	"debugmod":          true,
	"metricsdropfilter": true,
	"metricspassfilter": true,
}

var pluginRegistry = []PluginSchema{
	{
		ID:                 "prometheus",
		Category:           "app",
		Name:               map[string]string{"zh-CN": "Prometheus 指标", "en": "Prometheus Metrics"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "urls", Type: "string_list", Required: true, Placeholder: "http://127.0.0.1:9090/metrics", Label: map[string]string{"zh-CN": "指标地址", "en": "Endpoints"}},
			{Key: "url_label_key", Type: "string", Default: "instance", Placeholder: "instance", Label: map[string]string{"zh-CN": "实例标签键", "en": "Instance Label Key"}, Advanced: true},
			{Key: "bearer_token_string", Type: "secret", Placeholder: "", Label: map[string]string{"zh-CN": "Bearer Token", "en": "Bearer Token"}, Advanced: true},
			{Key: "username", Type: "string", Placeholder: "", Label: map[string]string{"zh-CN": "Basic Auth 用户名", "en": "Username"}, Advanced: true},
			{Key: "password", Type: "secret", Placeholder: "", Label: map[string]string{"zh-CN": "Basic Auth 密码", "en": "Password"}, Advanced: true},
			{Key: "headers", Type: "key_value", Label: map[string]string{"zh-CN": "请求头", "en": "HTTP Headers"}, Advanced: true},
			{Key: "insecure_skip_verify", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "跳过 TLS 校验", "en": "Skip TLS Verify"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\nurls = [\n  \"http://127.0.0.1:9090/metrics\",\n]\nurl_label_key = \"instance\"\n",
	},
	{
		ID:                 "http_response",
		Category:           "probe",
		Name:               map[string]string{"zh-CN": "HTTP 拨测", "en": "HTTP Probe"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "targets", Type: "string_list", Required: true, Placeholder: "https://api.example.com/healthz", Label: map[string]string{"zh-CN": "目标地址", "en": "Target URLs"}},
			{Key: "method", Type: "select", Default: "GET", Options: []string{"GET", "POST", "HEAD", "PUT"}, Label: map[string]string{"zh-CN": "请求方法", "en": "HTTP Method"}},
			{Key: "response_timeout", Type: "duration", Default: "5s", Placeholder: "5s", Label: map[string]string{"zh-CN": "超时时间", "en": "Timeout"}},
			{Key: "follow_redirects", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "跟随重定向", "en": "Follow Redirects"}, Advanced: true},
			{Key: "expect_response_status_code", Type: "number", Default: 200, Placeholder: "200", Label: map[string]string{"zh-CN": "期望状态码", "en": "Expected Status"}, Advanced: true},
			{Key: "insecure_skip_verify", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "跳过 TLS 校验", "en": "Skip TLS Verify"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\ntargets = [\n  \"https://example.com/healthz\",\n]\nmethod = \"GET\"\nresponse_timeout = \"5s\"\n",
	},
	{
		ID:                 "net_response",
		Category:           "probe",
		Name:               map[string]string{"zh-CN": "TCP/UDP 端口探测", "en": "TCP/UDP Port Probe"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "targets", Type: "string_list", Required: true, Placeholder: "127.0.0.1:6379", Label: map[string]string{"zh-CN": "探测目标 (host:port)", "en": "Targets (host:port)"}},
			{Key: "protocol", Type: "select", Default: "tcp", Options: []string{"tcp", "udp"}, Label: map[string]string{"zh-CN": "协议", "en": "Protocol"}},
			{Key: "timeout", Type: "duration", Default: "3s", Placeholder: "3s", Label: map[string]string{"zh-CN": "连接超时", "en": "Timeout"}},
			{Key: "read_timeout", Type: "duration", Default: "3s", Placeholder: "3s", Label: map[string]string{"zh-CN": "读取超时", "en": "Read Timeout"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\ntargets = [\n  \"127.0.0.1:5432\",\n]\nprotocol = \"tcp\"\ntimeout = \"3s\"\n",
	},
	{
		ID:                 "ping",
		Category:           "probe",
		Name:               map[string]string{"zh-CN": "Ping 连通性", "en": "ICMP Ping"},
		Scopes:             []string{"workspace", "machine", "cluster"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "targets", Type: "string_list", Required: true, Placeholder: "10.0.0.1", Label: map[string]string{"zh-CN": "目标主机", "en": "Target Hosts"}},
			{Key: "count", Type: "number", Default: 3, Placeholder: "3", Label: map[string]string{"zh-CN": "发包次数", "en": "Packet Count"}},
			{Key: "method", Type: "select", Default: "exec", Options: []string{"exec", "native"}, Label: map[string]string{"zh-CN": "执行方式", "en": "Method"}, Advanced: true},
		},
		SampleTOML: "interval = 30\n\n[[instances]]\ntargets = [\n  \"127.0.0.1\",\n]\ncount = 3\nmethod = \"exec\"\n",
	},
	{
		ID:                 "dns_query",
		Category:           "probe",
		Name:               map[string]string{"zh-CN": "DNS 解析探测", "en": "DNS Query"},
		Scopes:             []string{"workspace", "machine", "cluster"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "domains", Type: "string_list", Required: true, Placeholder: "example.com", Label: map[string]string{"zh-CN": "域名列表", "en": "Domains"}},
			{Key: "servers", Type: "string_list", Placeholder: "8.8.8.8", Label: map[string]string{"zh-CN": "DNS 服务器", "en": "DNS Servers"}},
			{Key: "record_type", Type: "select", Default: "A", Options: []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS"}, Label: map[string]string{"zh-CN": "记录类型", "en": "Record Type"}},
			{Key: "port", Type: "number", Default: 53, Label: map[string]string{"zh-CN": "端口", "en": "Port"}, Advanced: true},
			{Key: "timeout", Type: "number", Default: 2, Label: map[string]string{"zh-CN": "超时 (秒)", "en": "Timeout (s)"}, Advanced: true},
		},
		SampleTOML: "interval = 30\n\n[[instances]]\ndomains = [\"example.com\"]\nservers = [\"8.8.8.8\"]\nrecord_type = \"A\"\n",
	},
	{
		ID:                 "x509_cert",
		Category:           "probe",
		Name:               map[string]string{"zh-CN": "TLS 证书到期", "en": "TLS Certificate"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "targets", Type: "string_list", Required: true, Placeholder: "https://example.com:443", Label: map[string]string{"zh-CN": "证书地址", "en": "Targets"}},
			{Key: "timeout", Type: "duration", Default: "5s", Placeholder: "5s", Label: map[string]string{"zh-CN": "超时时间", "en": "Timeout"}},
			{Key: "exclude_root_certs", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "忽略根证书", "en": "Exclude Root Certs"}, Advanced: true},
		},
		SampleTOML: "interval = 300\n\n[[instances]]\ntargets = [\"https://example.com:443\"]\ntimeout = \"5s\"\n",
	},
	{
		ID:                 "postgresql",
		Category:           "database",
		Name:               map[string]string{"zh-CN": "PostgreSQL", "en": "PostgreSQL"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "address", Type: "secret", Required: true, Placeholder: "postgres://user:pass@127.0.0.1:5432/postgres?sslmode=disable", Label: map[string]string{"zh-CN": "连接地址 (DSN)", "en": "Connection DSN"}},
			{Key: "outputaddress", Type: "string", Placeholder: "pg-primary", Label: map[string]string{"zh-CN": "实例标识", "en": "Output Address"}},
			{Key: "databases", Type: "string_list", Placeholder: "app_db", Label: map[string]string{"zh-CN": "指定数据库", "en": "Databases"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\naddress = \"postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable\"\noutputaddress = \"pg-primary\"\n",
	},
	{
		ID:                 "mysql",
		Category:           "database",
		Name:               map[string]string{"zh-CN": "MySQL", "en": "MySQL"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "address", Type: "string", Required: true, Placeholder: "127.0.0.1:3306", Label: map[string]string{"zh-CN": "地址 (host:port)", "en": "Address"}},
			{Key: "username", Type: "string", Required: true, Placeholder: "exporter", Label: map[string]string{"zh-CN": "用户名", "en": "Username"}},
			{Key: "password", Type: "secret", Placeholder: "", Label: map[string]string{"zh-CN": "密码", "en": "Password"}},
			{Key: "parameters", Type: "string", Default: "tls=false", Placeholder: "tls=false", Label: map[string]string{"zh-CN": "连接参数", "en": "Parameters"}, Advanced: true},
			{Key: "extra_status_metrics", Type: "boolean", Default: true, Label: map[string]string{"zh-CN": "扩展状态指标", "en": "Extra Status Metrics"}, Advanced: true},
			{Key: "extra_innodb_metrics", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "InnoDB 扩展指标", "en": "Extra InnoDB Metrics"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\naddress = \"127.0.0.1:3306\"\nusername = \"exporter\"\npassword = \"\"\nparameters = \"tls=false\"\nextra_status_metrics = true\n",
	},
	{
		ID:                 "redis",
		Category:           "database",
		Name:               map[string]string{"zh-CN": "Redis", "en": "Redis"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "address", Type: "string", Required: true, Placeholder: "127.0.0.1:6379", Label: map[string]string{"zh-CN": "地址 (host:port)", "en": "Address"}},
			{Key: "username", Type: "string", Placeholder: "", Label: map[string]string{"zh-CN": "用户名", "en": "Username"}, Advanced: true},
			{Key: "password", Type: "secret", Placeholder: "", Label: map[string]string{"zh-CN": "密码", "en": "Password"}},
			{Key: "gather_slowlog", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "采集慢查询", "en": "Gather Slowlog"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\naddress = \"127.0.0.1:6379\"\npassword = \"\"\n",
	},
	{
		ID:                 "nginx",
		Category:           "middleware",
		Name:               map[string]string{"zh-CN": "Nginx", "en": "Nginx"},
		Scopes:             []string{"workspace", "machine", "cluster", "app"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "urls", Type: "string_list", Required: true, Placeholder: "http://127.0.0.1/nginx_status", Label: map[string]string{"zh-CN": "状态页地址", "en": "Status URLs"}},
			{Key: "response_timeout", Type: "duration", Default: "5s", Placeholder: "5s", Label: map[string]string{"zh-CN": "超时时间", "en": "Timeout"}},
			{Key: "username", Type: "string", Label: map[string]string{"zh-CN": "用户名", "en": "Username"}, Advanced: true},
			{Key: "password", Type: "secret", Label: map[string]string{"zh-CN": "密码", "en": "Password"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\nurls = [\"http://127.0.0.1/nginx_status\"]\nresponse_timeout = \"5s\"\n",
	},
	{
		ID:                 "docker",
		Category:           "container",
		Name:               map[string]string{"zh-CN": "Docker 容器", "en": "Docker Containers"},
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "endpoint", Type: "string", Default: "unix:///var/run/docker.sock", Placeholder: "unix:///var/run/docker.sock", Label: map[string]string{"zh-CN": "Docker 地址", "en": "Docker Endpoint"}},
			{Key: "timeout", Type: "duration", Default: "5s", Placeholder: "5s", Label: map[string]string{"zh-CN": "超时时间", "en": "Timeout"}},
			{Key: "gather_services", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "采集 Swarm Services", "en": "Gather Services"}, Advanced: true},
			{Key: "container_name_include", Type: "string_list", Placeholder: "web-*", Label: map[string]string{"zh-CN": "包含容器名", "en": "Include Containers"}, Advanced: true},
			{Key: "container_name_exclude", Type: "string_list", Placeholder: "tmp-*", Label: map[string]string{"zh-CN": "排除容器名", "en": "Exclude Containers"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\nendpoint = \"unix:///var/run/docker.sock\"\ntimeout = \"5s\"\n",
	},
	{
		ID:                 "procstat",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "进程监控", "en": "Process Monitor"},
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    true,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "search_exec_substring", Type: "string", Placeholder: "nginx", Label: map[string]string{"zh-CN": "进程名匹配", "en": "Executable Substring"}},
			{Key: "search_cmdline_substring", Type: "string", Placeholder: "node server.js", Label: map[string]string{"zh-CN": "命令行匹配", "en": "Cmdline Substring"}},
			{Key: "search_user", Type: "string", Placeholder: "", Label: map[string]string{"zh-CN": "运行用户", "en": "User"}, Advanced: true},
			{Key: "gather_total", Type: "boolean", Default: true, Label: map[string]string{"zh-CN": "聚合统计", "en": "Gather Total"}, Advanced: true},
			{Key: "gather_per_pid", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "按 PID 上报", "en": "Per PID"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n\n[[instances]]\nsearch_exec_substring = \"nginx\"\ngather_total = true\n",
	},
	{
		ID:                 "cpu",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "CPU 指标", "en": "CPU"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "collect_per_cpu", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "采集单核指标", "en": "Per-CPU Metrics"}},
		},
		SampleTOML: "interval = 15\ncollect_per_cpu = false\n",
	},
	{
		ID:                 "mem",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "内存指标", "en": "Memory"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "collect_platform_fields", Type: "boolean", Default: true, Label: map[string]string{"zh-CN": "平台扩展字段", "en": "Platform Fields"}},
		},
		SampleTOML: "interval = 15\ncollect_platform_fields = true\n",
	},
	{
		ID:                 "disk",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "磁盘容量", "en": "Disk Usage"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "mount_points", Type: "string_list", Placeholder: "/", Label: map[string]string{"zh-CN": "指定挂载点", "en": "Mount Points"}},
			{Key: "ignore_fs", Type: "string_list", Default: []string{"tmpfs", "devtmpfs", "devfs", "overlay", "squashfs"}, Label: map[string]string{"zh-CN": "忽略文件系统", "en": "Ignore Filesystems"}, Advanced: true},
		},
		SampleTOML: "interval = 30\nignore_fs = [\"tmpfs\", \"devtmpfs\", \"devfs\", \"overlay\", \"squashfs\"]\n",
	},
	{
		ID:                 "diskio",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "磁盘 I/O", "en": "Disk I/O"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "devices", Type: "string_list", Placeholder: "sda", Label: map[string]string{"zh-CN": "指定设备", "en": "Devices"}},
		},
		SampleTOML: "interval = 15\n",
	},
	{
		ID:                 "net",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "网络流量", "en": "Network"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "interfaces", Type: "string_list", Placeholder: "eth0", Label: map[string]string{"zh-CN": "指定网卡", "en": "Interfaces"}},
			{Key: "collect_protocol_stats", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "协议栈统计", "en": "Protocol Stats"}, Advanced: true},
		},
		SampleTOML: "interval = 15\ncollect_protocol_stats = false\n",
	},
	{
		ID:                 "system",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "系统负载", "en": "System Load"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "collect_user_number", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "在线用户数", "en": "Logged-in Users"}},
		},
		SampleTOML: "interval = 15\ncollect_user_number = false\n",
	},
	{
		ID:                 "processes",
		Category:           "host",
		Name:               map[string]string{"zh-CN": "系统进程数", "en": "Processes"},
		DefaultEnabled:     true,
		Scopes:             []string{"workspace", "machine"},
		InstanceWrapper:    false,
		SupportsNativeTOML: true,
		Fields: []PluginField{
			{Key: "force_ps", Type: "boolean", Default: false, Label: map[string]string{"zh-CN": "使用 ps 命令", "en": "Force ps"}, Advanced: true},
		},
		SampleTOML: "interval = 15\n",
	},
}

// ListPlugins returns the full Categraf plugin schema catalog.
func ListPlugins() []PluginSchema {
	out := make([]PluginSchema, len(pluginRegistry))
	copy(out, pluginRegistry)
	return out
}

// PluginByID looks up a registered Categraf plugin schema by ID.
func PluginByID(id string) (PluginSchema, bool) {
	for _, p := range pluginRegistry {
		if p.ID == id {
			return p, true
		}
	}
	return PluginSchema{}, false
}

// IsHostPlugin reports whether a plugin collects machine-local host or container runtime metrics
// rather than performing remote network probes or scrapes.
func IsHostPlugin(id string) bool {
	schema, ok := PluginByID(id)
	if !ok {
		return false
	}
	return schema.Category == "host" || schema.Category == "container"
}

// SecretMask is the redaction placeholder returned by API reads for secret fields.
const SecretMask = "••••••••"

// SecretFieldKeys returns the set of secret-typed field keys declared by a plugin.
func SecretFieldKeys(plugin string) map[string]bool {
	out := map[string]bool{}
	schema, ok := PluginByID(plugin)
	if !ok {
		return out
	}
	for _, f := range schema.Fields {
		if f.Type == "secret" {
			out[f.Key] = true
		}
	}
	return out
}

// FormContainsSecrets reports whether any secret-typed field in formValues holds a non-empty value.
func FormContainsSecrets(plugin string, values map[string]any) bool {
	keys := SecretFieldKeys(plugin)
	for k := range keys {
		if raw, ok := values[k]; ok && raw != nil {
			if s := strings.TrimSpace(fmt.Sprint(raw)); s != "" {
				return true
			}
		}
	}
	return false
}

// MaskFormValues returns a copy of formValues with non-empty secret fields replaced by SecretMask.
func MaskFormValues(plugin string, values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	keys := SecretFieldKeys(plugin)
	for k, v := range values {
		if keys[k] && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
			out[k] = SecretMask
		} else {
			out[k] = v
		}
	}
	return out
}

var sensitiveTOMLKeys = map[string]bool{
	"password":            true,
	"bearer_token_string": true,
	"token":               true,
	"secret":              true,
	"api_key":             true,
}

func isSensitiveTOMLAssignment(secretKeys map[string]bool, key, val string) bool {
	if sensitiveTOMLKeys[strings.ToLower(key)] || secretKeys[key] {
		return true
	}
	return strings.EqualFold(key, "address") && (strings.Contains(val, "password=") || strings.Contains(val, "@"))
}

// TOMLContainsSecrets reports whether a raw Categraf TOML snippet contains secret keys or credential-bearing DSNs.
func TOMLContainsSecrets(plugin, raw string) bool {
	secretKeys := SecretFieldKeys(plugin)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := strings.TrimSpace(strings.Trim(val, `"'`))
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			return true
		}
	}
	return false
}

func unquoteTOMLValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if uq, err := strconv.Unquote(trimmed); err == nil {
		return uq
	}
	return strings.TrimSpace(strings.Trim(trimmed, `"'`))
}

func lineContainsSecretMask(line string) bool {
	if strings.Contains(line, SecretMask) {
		return true
	}
	_, val, ok := strings.Cut(line, "=")
	return ok && strings.Contains(unquoteTOMLValue(val), SecretMask)
}

// RedactTOML replaces sensitive TOML values with SecretMask so API reads never echo credentials.
func RedactTOML(plugin, raw string) string {
	secretKeys := SecretFieldKeys(plugin)
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			lines[i] = strings.TrimRight(key, " \t") + " = " + strconv.QuoteToGraphic(SecretMask)
		}
	}
	return strings.Join(lines, "\n")
}

// RestoreMaskedTOMLSecrets substitutes masked secret lines in incoming raw TOML with their
// corresponding plaintext assignments from existingPlain. Returns an error if any mask placeholder
// cannot be matched to an existing secret assignment.
func RestoreMaskedTOMLSecrets(plugin, incoming, existingPlain string) (string, error) {
	lines := strings.Split(incoming, "\n")
	hasMask := false
	for _, line := range lines {
		if lineContainsSecretMask(line) {
			hasMask = true
			break
		}
	}
	if !hasMask {
		return incoming, nil
	}
	secretKeys := SecretFieldKeys(plugin)
	origByKey := map[string][]string{}
	for _, line := range strings.Split(existingPlain, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		if v == "" {
			continue
		}
		if isSensitiveTOMLAssignment(secretKeys, k, v) {
			lk := strings.ToLower(k)
			origByKey[lk] = append(origByKey[lk], strings.TrimSpace(val))
		}
	}

	for i, line := range lines {
		if !lineContainsSecretMask(line) {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return "", fmt.Errorf("unresolved masked secret placeholder")
		}
		k := strings.TrimSpace(strings.Trim(key, `"'`))
		v := unquoteTOMLValue(val)
		lk := strings.ToLower(k)
		if v != SecretMask || len(origByKey[lk]) == 0 {
			return "", fmt.Errorf("unresolved masked secret placeholder for key %q", k)
		}
		origVal := origByKey[lk][0]
		origByKey[lk] = origByKey[lk][1:]
		lines[i] = strings.TrimRight(key, " \t") + " = " + origVal
	}
	return strings.Join(lines, "\n"), nil
}

// ContainsUnresolvedSecretMask reports whether a config input still contains the redaction placeholder.
func ContainsUnresolvedSecretMask(plugin, mode string, formValues map[string]any, effectiveTOML string) bool {
	if mode == "form" {
		for k := range SecretFieldKeys(plugin) {
			if raw, ok := formValues[k]; ok && raw != nil && strings.Contains(fmt.Sprint(raw), SecretMask) {
				return true
			}
		}
	}
	for _, line := range strings.Split(effectiveTOML, "\n") {
		if lineContainsSecretMask(line) {
			return true
		}
	}
	return false
}

// RenderTOML compiles structured plugin form values into native Categraf TOML.
func RenderTOML(plugin string, interval int, labels map[string]string, values map[string]any) (string, error) {
	schema, ok := PluginByID(plugin)
	if !ok {
		return "", fmt.Errorf("unsupported plugin %q", plugin)
	}
	if interval < 5 || interval > 3600 {
		return "", fmt.Errorf("interval must be between 5 and 3600 seconds")
	}
	if values == nil {
		values = map[string]any{}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "interval = %d\n", interval)

	if !schema.InstanceWrapper {
		if err := writeFieldsTOML(&b, schema.Fields, values); err != nil {
			return "", err
		}
		writeLabelsTable(&b, "labels", labels)
		return b.String(), nil
	}

	b.WriteString("\n[[instances]]\n")
	if err := writeFieldsTOML(&b, schema.Fields, values); err != nil {
		return "", err
	}
	writeLabelsTable(&b, "instances.labels", labels)
	return b.String(), nil
}

func writeFieldsTOML(b *strings.Builder, fields []PluginField, values map[string]any) error {
	for _, field := range fields {
		raw, present := values[field.Key]
		if !present || raw == nil {
			raw = field.Default
		}
		switch field.Type {
		case "string", "select", "duration", "secret":
			s := strings.TrimSpace(fmt.Sprint(raw))
			if raw == nil || s == "" {
				if field.Required {
					return fmt.Errorf("field %s is required", field.Key)
				}
				continue
			}
			if field.Type == "duration" {
				if _, err := time.ParseDuration(s); err != nil {
					return fmt.Errorf("field %s must be a valid duration: %w", field.Key, err)
				}
			}
			if field.Type == "select" && len(field.Options) > 0 && !containsStr(field.Options, s) {
				return fmt.Errorf("field %s must be one of %v", field.Key, field.Options)
			}
			fmt.Fprintf(b, "%s = %s\n", field.Key, strconv.Quote(s))
		case "number":
			if raw == nil || raw == "" {
				if field.Required {
					return fmt.Errorf("field %s is required", field.Key)
				}
				continue
			}
			num, ok := toNumber(raw)
			if !ok {
				return fmt.Errorf("field %s must be a number", field.Key)
			}
			if num == float64(int64(num)) {
				fmt.Fprintf(b, "%s = %d\n", field.Key, int64(num))
			} else {
				fmt.Fprintf(b, "%s = %g\n", field.Key, num)
			}
		case "boolean":
			if raw == nil {
				continue
			}
			boolVal, ok := toBool(raw)
			if !ok {
				return fmt.Errorf("field %s must be a boolean", field.Key)
			}
			fmt.Fprintf(b, "%s = %t\n", field.Key, boolVal)
		case "string_list":
			items := toStringSlice(raw)
			if len(items) == 0 {
				if field.Required {
					return fmt.Errorf("field %s requires at least one entry", field.Key)
				}
				continue
			}
			quoted := make([]string, len(items))
			for i, item := range items {
				quoted[i] = strconv.Quote(item)
			}
			fmt.Fprintf(b, "%s = [%s]\n", field.Key, strings.Join(quoted, ", "))
		case "key_value":
			kv := toStringMap(raw)
			if len(kv) == 0 {
				if field.Required {
					return fmt.Errorf("field %s requires at least one entry", field.Key)
				}
				continue
			}
			keys := make([]string, 0, len(kv))
			for k := range kv {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			// Categraf HTTP headers use alternating [key, value, ...] string slices.
			pairs := make([]string, 0, len(keys)*2)
			for _, k := range keys {
				pairs = append(pairs, strconv.Quote(k), strconv.Quote(kv[k]))
			}
			fmt.Fprintf(b, "%s = [%s]\n", field.Key, strings.Join(pairs, ", "))
		}
	}
	return nil
}

func writeLabelsTable(b *strings.Builder, table string, labels map[string]string) {
	if len(labels) == 0 {
		return
	}
	keys := make([]string, 0, len(labels))
	for k, v := range labels {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	sort.Strings(keys)
	fmt.Fprintf(b, "\n[%s]\n", table)
	for _, k := range keys {
		fmt.Fprintf(b, "%s = %s\n", strconv.Quote(k), strconv.Quote(labels[k]))
	}
}

// ValidateConfig validates either a schema-driven form configuration or a native Categraf TOML document.
// Returns the effective Categraf TOML text ready for daemon execution.
func ValidateConfig(plugin, mode string, interval int, labels map[string]string, formValues map[string]any, rawTOML string) (string, error) {
	plugin = strings.TrimSpace(plugin)
	if plugin == "" {
		return "", fmt.Errorf("plugin is required")
	}
	if _, ok := PluginByID(plugin); !ok {
		return "", fmt.Errorf("unsupported Categraf plugin %q", plugin)
	}
	if interval < 5 || interval > 3600 {
		return "", fmt.Errorf("interval_seconds must be between 5 and 3600")
	}
	if mode == "" {
		mode = "form"
	}
	if mode != "form" && mode != "raw" {
		return "", fmt.Errorf("mode must be form or raw")
	}

	effective := rawTOML
	if mode == "form" {
		rendered, err := RenderTOML(plugin, interval, labels, formValues)
		if err != nil {
			return "", err
		}
		effective = rendered
	} else {
		effective = strings.TrimSpace(rawTOML)
		if effective == "" {
			return "", fmt.Errorf("raw_toml is required in raw mode")
		}
		if len(effective) > 64*1024 {
			return "", fmt.Errorf("raw_toml exceeds 64KB limit")
		}
	}

	var parsed map[string]any
	if _, err := toml.Decode(effective, &parsed); err != nil {
		return "", fmt.Errorf("invalid TOML syntax: %w", err)
	}
	for k := range parsed {
		if forbiddenCategrafKeys[strings.ToLower(k)] {
			return "", fmt.Errorf("unsupported Categraf directive %q", k)
		}
	}
	return effective, nil
}

func containsStr(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func toNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func toBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(b))
		return parsed, err == nil
	default:
		return false, false
	}
}

func toStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	switch s := v.(type) {
	case []string:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if trimmed := strings.TrimSpace(fmt.Sprint(item)); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case string:
		lines := strings.Split(s, "\n")
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			for _, part := range strings.Split(line, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func toStringMap(v any) map[string]string {
	out := map[string]string{}
	if v == nil {
		return out
	}
	switch m := v.(type) {
	case map[string]string:
		for k, val := range m {
			if strings.TrimSpace(k) != "" {
				out[strings.TrimSpace(k)] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for k, val := range m {
			if strings.TrimSpace(k) != "" && val != nil {
				out[strings.TrimSpace(k)] = strings.TrimSpace(fmt.Sprint(val))
			}
		}
	}
	return out
}
