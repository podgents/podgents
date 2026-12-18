package metrics

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang/snappy"
)

func TestPromPBRoundTripAndSize(t *testing.T) {
	req := WriteRequest{
		Timeseries: []TimeSeries{
			{
				Labels: []Label{
					{Name: "__name__", Value: "cpu_usage_active"},
					{Name: "cpu", Value: "cpu-total"},
					{Name: "host", Value: "node-1"},
				},
				Samples: []Sample{
					{Value: 42.75, Timestamp: 1734500000123},
					{Value: 0, Timestamp: 1734500015123},
				},
			},
			{
				Labels:  []Label{{Name: "__name__", Value: "mem_total"}},
				Samples: []Sample{{Value: -1.5, Timestamp: 1734500000000}},
			},
		},
	}

	raw, err := req.Marshal()
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if len(raw) != req.Size() {
		t.Fatalf("len(raw)=%d != Size()=%d", len(raw), req.Size())
	}

	var decoded WriteRequest
	if err := decoded.Unmarshal(raw); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}
	if len(decoded.Timeseries) != 2 {
		t.Fatalf("got %d series, want 2", len(decoded.Timeseries))
	}
	if decoded.Timeseries[0].Samples[0].Value != 42.75 || decoded.Timeseries[0].Samples[1].Value != 0 {
		t.Fatalf("unexpected decoded samples: %+v", decoded.Timeseries[0].Samples)
	}
	if decoded.Timeseries[1].Samples[0].Value != -1.5 {
		t.Fatalf("unexpected negative sample: %+v", decoded.Timeseries[1].Samples)
	}
}

func TestAll19PluginsConfigAndValidation(t *testing.T) {
	samples := map[string]string{
		"cpu":           "collect_per_cpu = true\n",
		"mem":           "collect_platform_fields = true\n",
		"disk":          "ignore_fs = ['tmpfs']\n",
		"diskio":        "devices = ['sd*']\n",
		"net":           "interfaces = ['en*', 'eth*']\n",
		"system":        "collect_user_number = false\n",
		"processes":     "force_ps = false\n",
		"procstat":      "[[instances]]\nsearch_exec_substring = 'go'\ngather_total = true\n",
		"prometheus":    "[[instances]]\nurls = ['http://127.0.0.1:9090/metrics']\n",
		"http_response": "[[instances]]\ntargets = ['http://127.0.0.1:8080/healthz']\nmethod = 'GET'\nresponse_timeout = '2s'\n",
		"net_response":  "[[instances]]\ntargets = ['127.0.0.1:6379']\nprotocol = 'tcp'\ntimeout = '2s'\n",
		"ping":          "[[instances]]\ntargets = ['127.0.0.1']\ncount = 1\n",
		"dns_query":     "[[instances]]\ndomains = ['example.com']\nservers = ['8.8.8.8']\nrecord_type = 'A'\n",
		"x509_cert":     "[[instances]]\ntargets = ['https://example.com:443']\ntimeout = '3s'\n",
		"redis":         "[[instances]]\naddress = '127.0.0.1:6379'\n",
		"postgresql":    "[[instances]]\naddress = 'postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable'\n",
		"mysql":         "[[instances]]\naddress = '127.0.0.1:3306'\nusername = 'exporter'\n",
		"nginx":         "[[instances]]\nurls = ['http://127.0.0.1/nginx_status']\n",
		"docker":        "[[instances]]\nendpoint = 'unix:///var/run/docker.sock'\ntimeout = '3s'\n",
	}
	if len(samples) != len(supportedInputs) {
		t.Fatalf("sample count %d != supportedInputs %d", len(samples), len(supportedInputs))
	}

	settings := categrafSettings{Precision: "ms", Hostname: "test-host"}
	for plugin, tomlText := range samples {
		job, err := buildCategrafJob(plugin, filepath.Join("input."+plugin, plugin+".toml"), []byte(tomlText), 15*time.Second, settings, nil)
		if err != nil {
			t.Fatalf("plugin %s failed to build: %v", plugin, err)
		}
		if job.name != "categraf."+plugin {
			t.Fatalf("plugin %s job name = %q", plugin, job.name)
		}
	}

	for _, badKey := range []string{"relabel_configs = []\n", "processor_enum = []\n", "debugmod = true\n", "metricsdropfilter = []\n", "metricspassfilter = []\n"} {
		if _, err := buildCategrafJob("mem", "input.mem/mem.toml", []byte(badKey), 15*time.Second, settings, nil); err == nil {
			t.Fatalf("expected forbidden directive %q to fail", badKey)
		}
	}
}

func TestNativeProbesGather(t *testing.T) {
	settings := categrafSettings{Precision: "ms", Hostname: "probe-host"}

	// Prometheus + Nginx + HTTP + Docker mock HTTP server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metrics":
			_, _ = w.Write([]byte("# HELP demo_requests Total requests\ndemo_requests{method=\"GET\",code=\"200\"} 42\n"))
		case "/nginx_status":
			_, _ = w.Write([]byte("Active connections: 12\nserver accepts handled requests\n 100 100 250\nReading: 1 Writing: 3 Waiting: 8\n"))
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case "/info":
			_, _ = w.Write([]byte(`{"Containers":5,"ContainersRunning":3,"ContainersPaused":0,"ContainersStopped":2,"Images":10}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Mock Redis RESP server.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for i := 0; i < 3; i++ {
					_, _ = r.ReadString('\n')
				}
				payload := "used_memory:1048576\r\nconnected_clients:7\r\ndb0:keys=10,expires=2,avg_ttl=0\r\n"
				fmt.Fprintf(c, "$%d\r\n%s\r\n", len(payload), payload)
			}(conn)
		}
	}()

	cases := []struct {
		plugin string
		toml   string
		want   string
	}{
		{"prometheus", fmt.Sprintf("[[instances]]\nurls = [%q]\n", srv.URL+"/metrics"), "demo_requests"},
		{"nginx", fmt.Sprintf("[[instances]]\nurls = [%q]\n", srv.URL+"/nginx_status"), "nginx_active"},
		{"http_response", fmt.Sprintf("[[instances]]\ntargets = [%q]\nexpect_response_status_code = 200\n", srv.URL+"/healthz"), "http_response_response_code"},
		{"docker", fmt.Sprintf("[[instances]]\nendpoint = %q\n", srv.URL), "docker_n_containers_running"},
		{"net_response", fmt.Sprintf("[[instances]]\ntargets = [%q]\nprotocol = 'tcp'\n", ln.Addr().String()), "net_response_result_code"},
		{"redis", fmt.Sprintf("[[instances]]\naddress = %q\n", ln.Addr().String()), "redis_used_memory"},
	}

	for _, tc := range cases {
		job, err := buildCategrafJob(tc.plugin, "input."+tc.plugin+"/t.toml", []byte(tc.toml), 15*time.Second, settings, nil)
		if err != nil {
			t.Fatalf("build %s: %v", tc.plugin, err)
		}
		series, err := job.gather()
		if err != nil {
			t.Fatalf("gather %s: %v", tc.plugin, err)
		}
		found := false
		for _, ts := range series {
			for _, l := range ts.Labels {
				if l.Name == "__name__" && l.Value == tc.want {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("plugin %s did not emit %s (got %d series)", tc.plugin, tc.want, len(series))
		}
	}
}

func TestDefaultHostPluginsGatherFast(t *testing.T) {
	settings := categrafSettings{Precision: "ms", Hostname: "local-host"}
	for _, plugin := range defaultHostInputs {
		job, err := buildCategrafJob(plugin, "input."+plugin+"/"+plugin+".toml", nil, 15*time.Second, settings, nil)
		if err != nil {
			t.Fatalf("build %s: %v", plugin, err)
		}
		series, err := job.gather()
		if err != nil {
			t.Fatalf("gather %s: %v", plugin, err)
		}
		if len(series) == 0 && plugin != "diskio" {
			t.Fatalf("host plugin %s returned 0 series", plugin)
		}
	}
}

func BenchmarkPromPBMarshalSnappy(b *testing.B) {
	tsNow := time.Now().UnixMilli()
	series := make([]TimeSeries, 64)
	for i := range series {
		series[i] = TimeSeries{
			Labels: []Label{
				{Name: "__name__", Value: fmt.Sprintf("cpu_usage_metric_%d", i)},
				{Name: "agent_hostname", Value: "worker-01"},
				{Name: "cpu", Value: "cpu-total"},
				{Name: "podgents_collector", Value: "categraf.cpu"},
				{Name: "podgents_host_id", Value: "machine-12345"},
			},
			Samples: []Sample{{Value: float64(i) * 1.25, Timestamp: tsNow}},
		}
	}
	req := WriteRequest{Timeseries: series}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pb := getPooledBytes(&protoBufPool, req.Size())
		*pb = req.AppendTo((*pb)[:0])
		sb := getPooledBytes(&snappyBufPool, snappy.MaxEncodedLen(len(*pb)))
		*sb = snappy.Encode((*sb)[:cap(*sb)], *pb)
		if len(*sb) == 0 {
			b.Fatal("empty snappy output")
		}
		putPooledBytes(&snappyBufPool, sb)
		putPooledBytes(&protoBufPool, pb)
	}
}

func BenchmarkLabelSeries(b *testing.B) {
	base := make([]TimeSeries, 32)
	for i := range base {
		base[i] = TimeSeries{
			Labels: []Label{
				{Name: "__name__", Value: "mem_used_percent"},
				{Name: "zone", Value: strings.Repeat("a", 8)},
			},
			Samples: []Sample{{Value: 55.2, Timestamp: 1734500000000}},
		}
	}
	work := make([]TimeSeries, len(base))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range base {
			work[j].Labels = append(work[j].Labels[:0], base[j].Labels...)
			work[j].Samples = base[j].Samples
		}
		if err := labelSeries(work, "categraf.mem", "host-1"); err != nil {
			b.Fatal(err)
		}
	}
}
