package infra

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// clientFor builds an HTTP client trusting only caPEM when provided, for one-shot requests.
func (p *kubeProber) clientFor(caPEM string) (HTTPDoer, error) {
	if strings.TrimSpace(caPEM) == "" {
		return p.client, nil
	}
	transport, err := p.transportFor(caPEM)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: transport, Timeout: p.timeout}, nil
}

// transportFor clones the instance transport and configures CA verification.
func (p *kubeProber) transportFor(caPEM string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if base, ok := p.client.(*http.Client); ok {
		if existing, ok := base.Transport.(*http.Transport); ok {
			transport = existing.Clone()
		}
	}
	if strings.TrimSpace(caPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, errors.New("invalid CA PEM")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return transport, nil
}

// streamClientFor builds an HTTP client without a whole-request timeout for streaming body reads.
func (p *kubeProber) streamClientFor(caPEM string) (HTTPDoer, error) {
	base, ok := p.client.(*http.Client)
	if !ok {
		return p.client, nil
	}
	var roundTripper http.RoundTripper
	switch existing := base.Transport.(type) {
	case *http.Transport:
		roundTripper = existing.Clone()
	case nil:
		roundTripper = http.DefaultTransport.(*http.Transport).Clone()
	default:
		roundTripper = existing
	}
	if transport, ok := roundTripper.(*http.Transport); ok {
		if err := p.applyStreamTransport(transport, caPEM); err != nil {
			return nil, err
		}
	}
	return &http.Client{
		Transport:     roundTripper,
		CheckRedirect: base.CheckRedirect,
		Jar:           base.Jar,
	}, nil
}

// applyStreamTransport configures CA trust and bounds the response-header wait for streaming requests.
func (p *kubeProber) applyStreamTransport(transport *http.Transport, caPEM string) error {
	if strings.TrimSpace(caPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return errors.New("invalid CA PEM")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	if transport.ResponseHeaderTimeout <= 0 {
		transport.ResponseHeaderTimeout = p.timeout
	}
	return nil
}

type kubeVersionResponse struct {
	GitVersion string `json:"gitVersion"`
}

type kubeNodeList struct {
	Items []struct {
		Metadata struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"metadata"`
		Spec struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
			Capacity map[string]string `json:"capacity"`
			NodeInfo struct {
				KubeletVersion string `json:"kubeletVersion"`
			} `json:"nodeInfo"`
		} `json:"status"`
	} `json:"items"`
}

type ssarResponse struct {
	Status struct {
		Allowed bool   `json:"allowed"`
		Reason  string `json:"reason"`
	} `json:"status"`
}

func parseMinor(version string) int {
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	parts := strings.SplitN(trimmed, ".", 3)
	if len(parts) < 2 {
		return 0
	}
	minor, err := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err != nil {
		return 0
	}
	return minor
}

func distributionOf(version string) string {
	lower := strings.ToLower(version)
	switch {
	case strings.Contains(lower, "+k3s"):
		return "k3s"
	case strings.Contains(lower, "+rke2"):
		return "rke2"
	case strings.Contains(lower, "+eks"):
		return "eks"
	case strings.Contains(lower, "+gke"):
		return "gke"
	case strings.Contains(lower, "+aks"):
		return "aks"
	case strings.Contains(lower, "-eks"):
		return "eks"
	default:
		return "kubernetes"
	}
}

// parseCPU converts a Kubernetes CPU quantity to millicores.
func parseCPU(value string) int {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	if strings.HasSuffix(trimmed, "m") {
		if millis, err := strconv.Atoi(strings.TrimSuffix(trimmed, "m")); err == nil {
			return millis
		}
		return 0
	}
	cores, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0
	}
	return int(cores * 1000)
}

// parseMemory converts a Kubernetes memory quantity to bytes.
func parseMemory(value string) int64 {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0
	}
	multipliers := []struct {
		suffix string
		factor float64
	}{
		{"Ki", 1024},
		{"Mi", 1024 * 1024},
		{"Gi", 1024 * 1024 * 1024},
		{"Ti", 1024 * 1024 * 1024 * 1024},
		{"Pi", 1024 * 1024 * 1024 * 1024 * 1024},
		{"Ei", 1024 * 1024 * 1024 * 1024 * 1024 * 1024},
		{"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}, {"E", 1e18},
	}
	for _, item := range multipliers {
		if strings.HasSuffix(trimmed, item.suffix) {
			number, err := strconv.ParseFloat(strings.TrimSuffix(trimmed, item.suffix), 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
				return 0
			}
			scaled := number * item.factor
			if scaled >= float64(math.MaxInt64) {
				return math.MaxInt64
			}
			return int64(scaled)
		}
	}
	if bytes, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if bytes < 0 {
			return 0
		}
		return bytes
	}
	if number, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) && number >= 0 {
		if number >= float64(math.MaxInt64) {
			return math.MaxInt64
		}
		return int64(number)
	}
	return 0
}
