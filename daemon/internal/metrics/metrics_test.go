package metrics

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
)

func writeTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	temp := name + ".tmp"
	if err := os.WriteFile(temp, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, name); err != nil {
		t.Fatal(err)
	}
}

func TestCategrafCollectorWritesAndKeepsLastValidRevision(t *testing.T) {
	dir := t.TempDir()
	opt := Options{CategrafDir: filepath.Join(dir, "categraf"), TokenFile: filepath.Join(dir, "token"), HostID: "test-machine"}
	writeTestFile(t, filepath.Join(opt.CategrafDir, "config.toml"), "[global]\ninterval = 1\nomit_hostname = true\n[global.labels]\nzone = 'global'\n")
	writeTestFile(t, filepath.Join(opt.CategrafDir, "input.mem", "mem.toml"), "metrics_pass = ['mem_total']\n[labels]\nzone = 'categraf'\n")
	writeTestFile(t, opt.TokenFile, "fixture-token\n")
	type sample struct{ collector, zone string }
	got := make(chan sample, 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/write" || r.Header.Get("Content-Type") != "application/x-protobuf" || r.Header.Get("Content-Encoding") != "snappy" || r.Header.Get("X-Prometheus-Remote-Write-Version") != "0.1.0" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("invalid Remote Write request")
			w.WriteHeader(400)
			return
		}
		encoded, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		data, err := snappy.Decode(nil, encoded)
		if err != nil {
			t.Error(err)
			return
		}
		var req prompb.WriteRequest
		if err := req.Unmarshal(data); err != nil {
			t.Error(err)
			return
		}
		if len(req.Timeseries) != 1 {
			t.Errorf("got %d series, want filtered mem_total", len(req.Timeseries))
			return
		}
		ts := req.Timeseries[0]
		tags := map[string]string{}
		for _, l := range ts.Labels {
			tags[l.Name] = l.Value
		}
		if tags["podgents_host_id"] != "test-machine" || tags["__name__"] != "mem_total" || len(ts.Samples) != 1 || ts.Samples[0].Value <= 0 || ts.Samples[0].Timestamp <= 0 {
			t.Errorf("invalid memory metric: %v", ts)
			return
		}
		select {
		case got <- sample{tags["podgents_collector"], tags["zone"]}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	opt.WriteURL = srv.URL + "/api/v1/write"
	rejected := make(chan struct{}, 1)
	runner, err := New(opt, slog.New(slog.NewTextHandler(signalRejection{rejected}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	runner.pollInterval = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); runner.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("collector failed to stop")
		}
	}()
	waitFor := func(expect sample) {
		t.Helper()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case s := <-got:
				if s == expect {
					return
				}
			case <-timeout.C:
				t.Fatalf("missing sample %+v", expect)
			}
		}
	}
	waitFor(sample{"categraf.mem", "categraf"})

	invalidNet := filepath.Join(opt.CategrafDir, "input.net", "net.toml")
	writeTestFile(t, invalidNet, "interfaces = ['[']\n")
	select {
	case <-rejected:
	case <-time.After(3 * time.Second):
		t.Fatal("plugin initialization failure not rejected")
	}
	for len(got) > 0 {
		<-got
	}
	waitFor(sample{"categraf.mem", "categraf"})

	if err := os.RemoveAll(filepath.Dir(invalidNet)); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(opt.CategrafDir, "input.mem", "mem.toml"), "metrics_pass = ['mem_total']\n[labels]\nzone = 'updated'\n")
	waitFor(sample{"categraf.mem", "updated"})
}

type signalRejection struct{ ch chan struct{} }

func (s signalRejection) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "metrics_config_rejected") {
		select {
		case s.ch <- struct{}{}:
		default:
		}
	}
	return len(b), nil
}

func TestWriterDoesNotFollowRedirect(t *testing.T) {
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/write" {
			t.Error("unexpected redirected request")
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	writer, err := newWriter(redirect.URL+"/write", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.write(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("unexpected status: %v", err)
	}
	if _, err := newWriter("http://metrics.example.test/write", ""); err == nil {
		t.Fatal("non-local plaintext writer accepted")
	}
}

func TestControlPlaneWriterSendsGzipJSON(t *testing.T) {
	var received []controlPlaneSample
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/machines/metrics/write" || r.Header.Get("Authorization") != "Bearer mt_test" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Errorf("unexpected headers/path: %s %v", r.URL.Path, r.Header)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		defer gz.Close()
		var body struct {
			Samples []controlPlaneSample `json:"samples"`
		}
		if err := json.NewDecoder(gz).Decode(&body); err != nil {
			t.Fatal(err)
		}
		received = body.Samples
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	w := newControlPlaneWriter(srv.URL, "mt_test", "machine-1")
	err := w.write(context.Background(), []prompb.TimeSeries{
		{
			Labels: []prompb.Label{
				{Name: "__name__", Value: "cpu_usage_active"},
				{Name: "podgents_plugin", Value: "cpu"},
				{Name: "cpu", Value: "cpu-total"},
			},
			Samples: []prompb.Sample{{Value: 42.5, Timestamp: time.Now().UnixMilli()}},
		},
	})
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if len(received) != 1 || received[0].MetricName != "cpu_usage_active" || received[0].TargetID != "machine-1" || received[0].Value != 42.5 {
		t.Fatalf("unexpected samples: %+v", received)
	}
}

func TestCategrafRejectsUnexpectedKey(t *testing.T) {
	_, err := prepareCategraf([]configFile{
		{name: "config.toml", data: []byte("[global]\ninterval=1\n")},
		{name: filepath.Join("input.mem", "mem.toml"), data: []byte("unexpected=true\n")},
	})
	if err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("unexpected error: %v", err)
	}
}
