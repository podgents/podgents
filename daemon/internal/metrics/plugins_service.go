package metrics

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// redisPlugin queries Redis INFO over native RESP wire protocol.
type redisInstance struct {
	Labels             map[string]string `toml:"labels"`
	Address            string            `toml:"address"`
	Username           string            `toml:"username"`
	Password           string            `toml:"password"`
	PoolSize           int               `toml:"pool_size"`
	GatherSlowlog      bool              `toml:"gather_slowlog"`
	SlowlogMaxLen      int               `toml:"slowlog_max_len"`
	UseTLS             bool              `toml:"use_tls"`
	InsecureSkipVerify bool              `toml:"insecure_skip_verify"`
}

type redisPlugin struct {
	commonPluginConfig
	Instances []redisInstance `toml:"instances"`
}

func (p *redisPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildRedisPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &redisPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *redisPlugin) gather(out *sampleSink) error {
	for _, inst := range p.Instances {
		if inst.Address == "" {
			continue
		}
		lbl := map[string]string{"server": inst.Address}
		info, err := fetchRedisInfo(inst)
		if err != nil {
			out.add("redis_up", 0, lbl, inst.Labels)
			continue
		}
		out.add("redis_up", 1, lbl, inst.Labels)
		for _, line := range strings.Split(info, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			if strings.HasPrefix(k, "db") && strings.Contains(v, "keys=") {
				for _, part := range strings.Split(v, ",") {
					pk, pv, ok := strings.Cut(part, "=")
					if !ok {
						continue
					}
					if num, err := strconv.ParseFloat(pv, 64); err == nil {
						dbLbl := map[string]string{"server": inst.Address, "db": k}
						out.add("redis_db_"+pk, num, dbLbl, inst.Labels)
					}
				}
				continue
			}
			if num, err := strconv.ParseFloat(v, 64); err == nil {
				out.add("redis_"+k, num, lbl, inst.Labels)
			}
		}
	}
	return nil
}

const maxRESPBytes = 4 << 20

func fetchRedisInfo(inst redisInstance) (string, error) {
	timeout := 3 * time.Second
	var conn net.Conn
	var err error
	if inst.UseTLS {
		conn, err = tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", inst.Address, &tls.Config{InsecureSkipVerify: inst.InsecureSkipVerify})
	} else {
		conn, err = net.DialTimeout("tcp", inst.Address, timeout)
	}
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	rw := bufio.NewReadWriter(bufio.NewReader(io.LimitReader(conn, maxRESPBytes)), bufio.NewWriter(conn))
	if inst.Password != "" {
		var cmd []string
		if inst.Username != "" {
			cmd = []string{"AUTH", inst.Username, inst.Password}
		} else {
			cmd = []string{"AUTH", inst.Password}
		}
		if _, err := sendRESP(rw, cmd...); err != nil {
			return "", err
		}
	}
	return sendRESP(rw, "INFO", "ALL")
}

func sendRESP(rw *bufio.ReadWriter, args ...string) (string, error) {
	fmt.Fprintf(rw, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(rw, "$%d\r\n%s\r\n", len(arg), arg)
	}
	if err := rw.Flush(); err != nil {
		return "", err
	}
	line, err := rw.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if len(line) == 0 {
		return "", errors.New("empty RESP reply")
	}
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		return "", errors.New(line[1:])
	case '$':
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 0 || n > maxRESPBytes {
			return "", errors.New("invalid RESP bulk length")
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(rw, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	default:
		return line, nil
	}
}

// dockerPlugin queries the Docker Engine REST API over Unix socket or HTTP.
type dockerInstance struct {
	Labels                map[string]string `toml:"labels"`
	Endpoint              string            `toml:"endpoint"`
	Timeout               any               `toml:"timeout"`
	GatherServices        bool              `toml:"gather_services"`
	ContainerNameInclude  []string          `toml:"container_name_include"`
	ContainerNameExclude  []string          `toml:"container_name_exclude"`
	ContainerStateInclude []string          `toml:"container_state_include"`
	ContainerStateExclude []string          `toml:"container_state_exclude"`
	Total                 bool              `toml:"total"`
	PerDevice             bool              `toml:"perdevice"`

	includeFilter *globFilter
	excludeFilter *globFilter
	client        *http.Client
	baseURL       string
}

type dockerPlugin struct {
	commonPluginConfig
	Instances []dockerInstance `toml:"instances"`
}

func (p *dockerPlugin) common() *commonPluginConfig { return &p.commonPluginConfig }

func buildDockerPlugin(fileName string, raw []byte) (nativePlugin, error) {
	p := &dockerPlugin{}
	if err := decodeCategraf(configFile{name: fileName, data: raw}, p); err != nil {
		return nil, err
	}
	for i := range p.Instances {
		inst := &p.Instances[i]
		if inst.Endpoint == "" {
			inst.Endpoint = "unix:///var/run/docker.sock"
		}
		d, err := parseDurationField(inst.Timeout, 5*time.Second)
		if err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		if inst.includeFilter, err = compileGlobFilter(inst.ContainerNameInclude); err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		if inst.excludeFilter, err = compileGlobFilter(inst.ContainerNameExclude); err != nil {
			return nil, fmt.Errorf("Categraf %s: %w", fileName, err)
		}
		inst.client, inst.baseURL = buildDockerHTTPClient(inst.Endpoint, d)
	}
	return p, nil
}

func buildDockerHTTPClient(endpoint string, timeout time.Duration) (*http.Client, string) {
	if strings.HasPrefix(endpoint, "unix://") {
		sockPath := strings.TrimPrefix(endpoint, "unix://")
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		}
		return &http.Client{Transport: tr, Timeout: timeout}, "http://docker"
	}
	return &http.Client{Timeout: timeout}, strings.TrimRight(endpoint, "/")
}

func (p *dockerPlugin) gather(out *sampleSink) error {
	for i := range p.Instances {
		inst := &p.Instances[i]
		resp, err := inst.client.Get(inst.baseURL + "/info")
		if err != nil {
			continue
		}
		var info struct {
			Containers        int `json:"Containers"`
			ContainersRunning int `json:"ContainersRunning"`
			ContainersPaused  int `json:"ContainersPaused"`
			ContainersStopped int `json:"ContainersStopped"`
			Images            int `json:"Images"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info)
		_ = resp.Body.Close()
		if err != nil {
			continue
		}
		out.add("docker_n_containers", float64(info.Containers), nil, inst.Labels)
		out.add("docker_n_containers_running", float64(info.ContainersRunning), nil, inst.Labels)
		out.add("docker_n_containers_paused", float64(info.ContainersPaused), nil, inst.Labels)
		out.add("docker_n_containers_stopped", float64(info.ContainersStopped), nil, inst.Labels)
		out.add("docker_n_images", float64(info.Images), nil, inst.Labels)
	}
	return nil
}

func sliceToSet(items []string) map[string]bool {
	if len(items) == 0 {
		return nil
	}
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}
