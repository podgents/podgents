package metrics

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang/snappy"
)

const maxSeriesPerGather = 10000
const maxWriteBytes = 4 << 20

// labelSeries tags samples with collector source and host identity while rejecting duplicate labels.
func labelSeries(series []TimeSeries, source, hostID string) error {
	for i := range series {
		ts := &series[i]
		hasCollector := false
		hasHostID := false
		for _, l := range ts.Labels {
			if l.Name == "podgents_collector" {
				hasCollector = true
			} else if l.Name == "podgents_host_id" {
				hasHostID = true
			}
		}
		if !hasCollector {
			ts.Labels = append(ts.Labels, Label{Name: "podgents_collector", Value: source})
		}
		if hostID != "" && !hasHostID {
			ts.Labels = append(ts.Labels, Label{Name: "podgents_host_id", Value: hostID})
		}
		slices.SortFunc(ts.Labels, func(a, b Label) int { return cmp.Compare(a.Name, b.Name) })
		for n := 1; n < len(ts.Labels); n++ {
			if ts.Labels[n-1].Name == ts.Labels[n].Name {
				return fmt.Errorf("duplicate label %q", ts.Labels[n].Name)
			}
		}
	}
	return nil
}

type writer struct {
	url       string
	tokenFile string
	client    *http.Client
}

func newWriter(address, tokenFile string) (*writer, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Path == "" || u.Path == "/" {
		return nil, errors.New("metrics write URL must include an endpoint path and no credentials, query or fragment")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("metrics write URL requires HTTPS outside loopback")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &writer{url: u.String(), tokenFile: tokenFile, client: client}, nil
}

func (w *writer) write(ctx context.Context, series []TimeSeries) error {
	if len(series) > maxSeriesPerGather {
		return errors.New("metrics input exceeded the series limit")
	}
	batch := WriteRequest{Timeseries: series}
	rawSize := batch.Size()
	if rawSize > maxWriteBytes {
		return errors.New("metrics input exceeded the write size limit")
	}
	protoBuf := getPooledBytes(&protoBufPool, rawSize)
	defer putPooledBytes(&protoBufPool, protoBuf)
	*protoBuf = batch.AppendTo((*protoBuf)[:0])

	snappyBuf := getPooledBytes(&snappyBufPool, snappy.MaxEncodedLen(len(*protoBuf)))
	returnSnappyBuf := true
	defer func() {
		if returnSnappyBuf {
			putPooledBytes(&snappyBufPool, snappyBuf)
		}
	}()
	*snappyBuf = snappy.Encode((*snappyBuf)[:cap(*snappyBuf)], *protoBuf)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(*snappyBuf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	req.Header.Set("User-Agent", "podgents-daemon")
	if w.tokenFile != "" {
		token, err := readLocal(w.tokenFile)
		value := strings.TrimSpace(string(token))
		if err != nil || value == "" || len(value) > 8192 || strings.ContainsAny(value, " \r\n\t") {
			return errors.New("could not read a valid metrics bearer token")
		}
		req.Header.Set("Authorization", "Bearer "+value)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		// Transport may still be draining req.Body asynchronously after cancellation/timeout.
		returnSnappyBuf = false
		return errors.New("metrics write request failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("metrics endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type controlPlaneSample struct {
	MetricName string            `json:"metric_name"`
	TargetKind string            `json:"target_kind,omitempty"`
	TargetID   string            `json:"target_id,omitempty"`
	Plugin     string            `json:"plugin,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Timestamp  time.Time         `json:"ts"`
	Value      float64           `json:"value"`
}

// controlPlaneWriter posts Categraf samples directly to the PodGents control plane ingest API.
type controlPlaneWriter struct {
	endpoint  string
	token     string
	machineID string
	transport *http.Transport
	client    *http.Client
	gzipPool  sync.Pool
	bufPool   sync.Pool
}

func newControlPlaneWriter(baseURL, machineToken, machineID string) *controlPlaneWriter {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/api/v1/machines/metrics/write"
	transport := http.DefaultTransport.(*http.Transport).Clone()
	client := &http.Client{
		Transport:     transport,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &controlPlaneWriter{
		endpoint:  endpoint,
		token:     strings.TrimSpace(machineToken),
		machineID: strings.TrimSpace(machineID),
		transport: transport,
		client:    client,
		gzipPool: sync.Pool{
			New: func() any { return gzip.NewWriter(io.Discard) },
		},
		bufPool: sync.Pool{
			New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
		},
	}
}

func (w *controlPlaneWriter) close() {
	if w != nil && w.transport != nil {
		w.transport.CloseIdleConnections()
	}
}

func (w *controlPlaneWriter) write(ctx context.Context, series []TimeSeries) error {
	if len(series) == 0 {
		return nil
	}
	samples := make([]controlPlaneSample, 0, len(series))
	now := time.Now().UTC()
	for _, ts := range series {
		var metricName, targetKind, targetID, plugin string
		labels := make(map[string]string, len(ts.Labels))
		for _, l := range ts.Labels {
			switch l.Name {
			case "__name__":
				metricName = l.Value
			case "podgents_target_kind":
				targetKind = l.Value
			case "podgents_target_id":
				targetID = l.Value
			case "podgents_plugin":
				plugin = l.Value
			default:
				labels[l.Name] = l.Value
			}
		}
		if metricName == "" {
			continue
		}
		if targetKind == "" {
			targetKind = "machine"
		}
		if targetID == "" {
			targetID = w.machineID
		}
		if plugin == "" {
			plugin = strings.TrimPrefix(labels["podgents_collector"], "categraf.")
		}
		if targetKind != "machine" && !isHostInputPlugin(plugin) {
			delete(labels, "podgents_host_id")
			delete(labels, "agent_hostname")
		}
		for _, pt := range ts.Samples {
			sampleTS := now
			if pt.Timestamp > 0 {
				sampleTS = time.UnixMilli(pt.Timestamp).UTC()
			}
			samples = append(samples, controlPlaneSample{
				MetricName: metricName,
				TargetKind: targetKind,
				TargetID:   targetID,
				Plugin:     plugin,
				Labels:     labels,
				Timestamp:  sampleTS,
				Value:      pt.Value,
			})
		}
	}
	if len(samples) == 0 {
		return nil
	}

	buf, _ := w.bufPool.Get().(*bytes.Buffer)
	if buf == nil {
		buf = bytes.NewBuffer(make([]byte, 0, 4096))
	} else {
		buf.Reset()
	}
	returnBuf := true
	defer func() {
		if returnBuf && buf.Cap() <= maxPooledBufBytes {
			buf.Reset()
			w.bufPool.Put(buf)
		}
	}()
	gz, _ := w.gzipPool.Get().(*gzip.Writer)
	if gz == nil {
		gz = gzip.NewWriter(buf)
	} else {
		gz.Reset(buf)
	}
	encErr := json.NewEncoder(gz).Encode(struct {
		Samples []controlPlaneSample `json:"samples"`
	}{Samples: samples})
	closeErr := gz.Close()
	gz.Reset(io.Discard)
	w.gzipPool.Put(gz)
	if encErr != nil {
		return encErr
	}
	if closeErr != nil {
		return closeErr
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("User-Agent", "podgents-daemon")
	if w.token != "" {
		req.Header.Set("Authorization", "Bearer "+w.token)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		// Transport may still be draining req.Body asynchronously after cancellation/timeout.
		returnBuf = false
		return errors.New("control-plane metrics write failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("control-plane metrics write returned HTTP %d", resp.StatusCode)
	}
	return nil
}
