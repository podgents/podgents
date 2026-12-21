package metrics

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func buildProbeHTTPClient(timeout time.Duration, insecure, followRedirects bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
	if !followRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return client
}

func applyHeaderPairs(req *http.Request, pairs []string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if k := strings.TrimSpace(pairs[i]); k != "" {
			req.Header.Add(k, pairs[i+1])
		}
	}
}

// prometheusPlugin scrapes Prometheus text exposition endpoints.
type prometheusInstance struct {
	Labels                  map[string]string `toml:"labels"`
	URLs                    []string          `toml:"urls"`
	URLLabelKey             string            `toml:"url_label_key"`
	BearerTokenString       string            `toml:"bearer_token_string"`
	BearerTokenFile         string            `toml:"bearer_token_file"`
	Username                string            `toml:"username"`
	Password                string            `toml:"password"`
	Headers                 []string          `toml:"headers"`
	InsecureSkipVerify      bool              `toml:"insecure_skip_verify"`
	Timeout                 any               `toml:"timeout"`
	IgnoreMetricsUnderNames []string          `toml:"ignore_metrics_under_names"`
	IgnoreLabelKeys         []string          `toml:"ignore_label_keys"`
	MetricVersion           int               `toml:"metric_version"`

	client *http.Client
}

type prometheusPlugin struct {
	commonPluginConfig
	Instances []prometheusInstance `toml:"instances"`
}

func (p *prometheusPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildPrometheusPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &prometheusPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		inst := &p.Instances[i]
		d, err := parseDurationField(inst.Timeout, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		inst.client = buildProbeHTTPClient(d, inst.InsecureSkipVerify, true)
		if inst.URLLabelKey == "" {
			inst.URLLabelKey = "instance"
		}
	}
	return p, nil
}

func (p *prometheusPlugin) gather(out *sampleSink) error {
	for i := range p.Instances {
		inst := &p.Instances[i]
		ignoreLabels := make(map[string]bool, len(inst.IgnoreLabelKeys))
		for _, k := range inst.IgnoreLabelKeys {
			ignoreLabels[k] = true
		}
		for _, endpoint := range inst.URLs {
			req, err := http.NewRequest(http.MethodGet, endpoint, nil)
			if err != nil {
				continue
			}
			applyHeaderPairs(req, inst.Headers)
			if inst.BearerTokenString != "" {
				req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(inst.BearerTokenString))
			} else if inst.BearerTokenFile != "" {
				if tok, err := readLocal(inst.BearerTokenFile); err == nil {
					req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(tok)))
				}
			}
			if inst.Username != "" {
				req.SetBasicAuth(inst.Username, inst.Password)
			}
			resp, err := inst.client.Do(req)
			if err != nil {
				continue
			}
			parsePromText(io.LimitReader(resp.Body, 4<<20), inst.URLLabelKey, endpoint, ignoreLabels, inst.Labels, out)
			_ = resp.Body.Close()
		}
	}
	return nil
}

// parsePromText parses Prometheus 0.0.4 text exposition lines into sampleSink.
func parsePromText(r io.Reader, urlKey, endpoint string, ignoreLabels map[string]bool, instLabels map[string]string, out *sampleSink) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		name, labels, rest, ok := splitPromMetricLine(line)
		if !ok || name == "" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		val, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		if labels == nil {
			labels = map[string]string{}
		}
		for k := range ignoreLabels {
			delete(labels, k)
		}
		if urlKey != "" {
			if _, exists := labels[urlKey]; !exists {
				labels[urlKey] = endpoint
			}
		}
		out.add(name, val, labels, instLabels)
	}
}

func splitPromMetricLine(line string) (string, map[string]string, string, bool) {
	brace := strings.IndexByte(line, '{')
	space := strings.IndexAny(line, " \t")
	if brace == -1 || (space != -1 && space < brace) {
		if space == -1 {
			return "", nil, "", false
		}
		return line[:space], nil, strings.TrimSpace(line[space+1:]), true
	}
	name := strings.TrimSpace(line[:brace])
	labels := map[string]string{}
	i := brace + 1
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == ',') {
			i++
		}
		if i < len(line) && line[i] == '}' {
			return name, labels, strings.TrimSpace(line[i+1:]), true
		}
		eq := strings.IndexByte(line[i:], '=')
		if eq < 0 {
			return "", nil, "", false
		}
		key := strings.TrimSpace(line[i : i+eq])
		i += eq + 1
		if i >= len(line) || line[i] != '"' {
			return "", nil, "", false
		}
		i++
		var vb strings.Builder
		for i < len(line) && line[i] != '"' {
			if line[i] == '\\' && i+1 < len(line) {
				i++
				switch line[i] {
				case 'n':
					vb.WriteByte('\n')
				case '\\', '"':
					vb.WriteByte(line[i])
				default:
					vb.WriteByte('\\')
					vb.WriteByte(line[i])
				}
			} else {
				vb.WriteByte(line[i])
			}
			i++
		}
		if i >= len(line) || line[i] != '"' {
			return "", nil, "", false
		}
		i++
		labels[key] = vb.String()
	}
	return "", nil, "", false
}

// httpResponsePlugin probes HTTP/HTTPS targets for status code and latency.
type httpResponseInstance struct {
	Labels                   map[string]string `toml:"labels"`
	Targets                  []string          `toml:"targets"`
	Method                   string            `toml:"method"`
	ResponseTimeout          any               `toml:"response_timeout"`
	FollowRedirects          bool              `toml:"follow_redirects"`
	ExpectResponseStatusCode int               `toml:"expect_response_status_code"`
	ExpectResponseSubstring  string            `toml:"expect_response_substring"`
	InsecureSkipVerify       bool              `toml:"insecure_skip_verify"`
	Headers                  []string          `toml:"headers"`
	Body                     string            `toml:"body"`
	Username                 string            `toml:"username"`
	Password                 string            `toml:"password"`
	Interface                string            `toml:"interface"`
	HTTPProxy                string            `toml:"http_proxy"`

	client *http.Client
}

type httpResponsePlugin struct {
	commonPluginConfig
	Instances []httpResponseInstance `toml:"instances"`
}

func (p *httpResponsePlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildHTTPResponsePlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &httpResponsePlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		inst := &p.Instances[i]
		if inst.Method == "" {
			inst.Method = http.MethodGet
		}
		d, err := parseDurationField(inst.ResponseTimeout, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		inst.client = buildProbeHTTPClient(d, inst.InsecureSkipVerify, inst.FollowRedirects)
	}
	return p, nil
}

func (p *httpResponsePlugin) gather(out *sampleSink) error {
	for i := range p.Instances {
		inst := &p.Instances[i]
		for _, target := range inst.Targets {
			var bodyReader io.Reader
			if inst.Body != "" {
				bodyReader = strings.NewReader(inst.Body)
			}
			req, err := http.NewRequest(inst.Method, target, bodyReader)
			if err != nil {
				out.add("http_response_result_code", 3, map[string]string{"target": target, "method": inst.Method, "result": "connection_failed"}, inst.Labels)
				continue
			}
			applyHeaderPairs(req, inst.Headers)
			if inst.Username != "" {
				req.SetBasicAuth(inst.Username, inst.Password)
			}
			start := time.Now()
			resp, err := inst.client.Do(req)
			elapsed := time.Since(start).Seconds()
			lbl := map[string]string{"target": target, "method": inst.Method}
			if err != nil {
				code, res := 3.0, "connection_failed"
				var netErr net.Error
				if errors.As(err, &netErr) && netErr.Timeout() {
					code, res = 4.0, "timeout"
				}
				lbl["result"] = res
				out.add("http_response_result_code", code, lbl, inst.Labels)
				out.add("http_response_response_time", elapsed, lbl, inst.Labels)
				continue
			}
			bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			code, res := 0.0, "success"
			if readErr != nil {
				code, res = 2.0, "body_read_error"
			} else if inst.ExpectResponseStatusCode > 0 && resp.StatusCode != inst.ExpectResponseStatusCode {
				code, res = 6.0, "response_status_code_mismatch"
			} else if inst.ExpectResponseSubstring != "" && !strings.Contains(string(bodyBytes), inst.ExpectResponseSubstring) {
				code, res = 1.0, "response_string_mismatch"
			}
			lbl["result"] = res
			out.add("http_response_result_code", code, lbl, inst.Labels)
			out.add("http_response_response_code", float64(resp.StatusCode), lbl, inst.Labels)
			out.add("http_response_response_time", elapsed, lbl, inst.Labels)
			out.add("http_response_content_length", float64(len(bodyBytes)), lbl, inst.Labels)
		}
	}
	return nil
}

// nginxPlugin parses Nginx stub_status pages.
type nginxInstance struct {
	Labels             map[string]string `toml:"labels"`
	URLs               []string          `toml:"urls"`
	ResponseTimeout    any               `toml:"response_timeout"`
	Username           string            `toml:"username"`
	Password           string            `toml:"password"`
	Headers            []string          `toml:"headers"`
	InsecureSkipVerify bool              `toml:"insecure_skip_verify"`

	client *http.Client
}

type nginxPlugin struct {
	commonPluginConfig
	Instances []nginxInstance `toml:"instances"`
}

func (p *nginxPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildNginxPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &nginxPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		d, err := parseDurationField(p.Instances[i].ResponseTimeout, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		p.Instances[i].client = buildProbeHTTPClient(d, p.Instances[i].InsecureSkipVerify, false)
	}
	return p, nil
}

func (p *nginxPlugin) gather(out *sampleSink) error {
	for i := range p.Instances {
		inst := &p.Instances[i]
		for _, endpoint := range inst.URLs {
			lbl := map[string]string{"server": endpoint}
			req, err := http.NewRequest(http.MethodGet, endpoint, nil)
			if err != nil {
				out.add("nginx_up", 0, lbl, inst.Labels)
				continue
			}
			applyHeaderPairs(req, inst.Headers)
			if inst.Username != "" {
				req.SetBasicAuth(inst.Username, inst.Password)
			}
			resp, err := inst.client.Do(req)
			if err != nil {
				out.add("nginx_up", 0, lbl, inst.Labels)
				continue
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				out.add("nginx_up", 0, lbl, inst.Labels)
				continue
			}
			active, accepts, handled, requests, reading, writing, waiting, ok := parseNginxStubStatus(string(body))
			if !ok {
				out.add("nginx_up", 0, lbl, inst.Labels)
				continue
			}
			out.add("nginx_up", 1, lbl, inst.Labels)
			out.add("nginx_active", float64(active), lbl, inst.Labels)
			out.add("nginx_accepts", float64(accepts), lbl, inst.Labels)
			out.add("nginx_handled", float64(handled), lbl, inst.Labels)
			out.add("nginx_requests", float64(requests), lbl, inst.Labels)
			out.add("nginx_reading", float64(reading), lbl, inst.Labels)
			out.add("nginx_writing", float64(writing), lbl, inst.Labels)
			out.add("nginx_waiting", float64(waiting), lbl, inst.Labels)
		}
	}
	return nil
}

func parseNginxStubStatus(body string) (active, accepts, handled, requests, reading, writing, waiting uint64, ok bool) {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) < 4 {
		return
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(lines[0]), "Active connections: %d", &active); err != nil {
		return
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(lines[2]), "%d %d %d", &accepts, &handled, &requests); err != nil {
		return
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(lines[3]), "Reading: %d Writing: %d Waiting: %d", &reading, &writing, &waiting); err != nil {
		return
	}
	ok = true
	return
}
