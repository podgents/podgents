package skill

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

var (
	defaultHTTPClient = newSafeHTTPClient(validateFetchURL)
	customHTTPClient  = newSafeHTTPClient(validateCustomFetchURL)
)

func newSafeHTTPClient(validate func(string) (*url.URL, error)) *http.Client {
	return &http.Client{
		Timeout: repoFetchTimeout,
		Transport: &http.Transport{
			DialContext: safeDialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRepoRedirects {
				return errors.New("too many redirects")
			}
			if _, err := validate(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func validateCustomFetchURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" {
		return nil, errors.New("non-https url is not allowed")
	}
	if parsed.User != nil {
		return nil, errors.New("url userinfo is not allowed")
	}
	if parsed.Host == "" {
		return nil, errors.New("empty host")
	}
	return parsed, nil
}

// validateFetchURL enforces HTTPS and the host allowlist on every request hop.
func validateFetchURL(rawURL string) (*url.URL, error) {
	parsed, err := validateCustomFetchURL(rawURL)
	if err != nil {
		return nil, err
	}
	if !isAllowedRepoHost(parsed.Host) {
		return nil, errors.New("fetch host is not allowed")
	}
	return parsed, nil
}

// isBlockedIP reports whether an IP address belongs to loopback, private, link-local, multicast, or CGNAT space.
func isBlockedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	return addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr)
}

// safeDialContext resolves hostnames once, rejects private/internal IPs, and dials the verified IP directly.
func safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(ip) {
			return nil, errors.New("refused connection to blocked ip")
		}
		return (&net.Dialer{Timeout: repoFetchTimeout}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	var allowed []string
	for _, item := range addrs {
		ip, ok := netip.AddrFromSlice(item.IP)
		if !ok || isBlockedIP(ip) {
			return nil, errors.New("resolved ip is blocked")
		}
		allowed = append(allowed, ip.Unmap().String())
	}
	if len(allowed) == 0 {
		return nil, errors.New("no resolved addresses")
	}
	dialer := &net.Dialer{Timeout: repoFetchTimeout}
	var lastErr error
	for _, targetIP := range allowed {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(targetIP, port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	return nil, lastErr
}

func (s *Service) importFromSource(ctx context.Context, rawURL string, allowCustom bool) (importContent, error) {
	spec, err := resolveSourceTarget(rawURL, allowCustom)
	if err != nil {
		return importContent{}, err
	}
	var body []byte
	var upstreamVersion string
	if spec.npmPkg != "" && s.fetcher == nil {
		body, upstreamVersion, err = fetchNPMSkill(ctx, spec.npmPkg)
	} else {
		body, err = s.fetchCandidates(ctx, spec.candidates, spec.custom)
	}
	if err != nil {
		return importContent{}, err
	}
	name, description, parsedVersion, content := parseSkillFileDetailed(body, originNameHint(rawURL))
	if content == "" {
		return importContent{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	if upstreamVersion == "" {
		upstreamVersion = parsedVersion
	}
	return importContent{
		write:           Write{Name: name, Description: description, Content: content},
		origin:          spec.origin,
		upstreamVersion: upstreamVersion,
	}, nil
}

func (s *Service) fetchCandidates(ctx context.Context, candidates []string, allowCustom bool) ([]byte, error) {
	var lastErr error
	for _, target := range candidates {
		body, err := s.fetchWithPolicy(ctx, target, allowCustom)
		if err == nil {
			return body, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
}

func (s *Service) fetchWithPolicy(ctx context.Context, rawURL string, allowCustom bool) ([]byte, error) {
	fetcher := s.fetcher
	if fetcher == nil {
		if allowCustom {
			fetcher = customFetch
		} else {
			fetcher = defaultFetch
		}
	}
	body, err := fetcher(ctx, rawURL)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	if len(body) > maxImportBytes {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_too_large"})
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
	}
	return body, nil
}

func defaultFetch(ctx context.Context, rawURL string) ([]byte, error) {
	return fetchURLWithClient(ctx, defaultHTTPClient, validateFetchURL, rawURL)
}

func customFetch(ctx context.Context, rawURL string) ([]byte, error) {
	return fetchURLWithClient(ctx, customHTTPClient, validateCustomFetchURL, rawURL)
}

func fetchURLWithClient(ctx context.Context, client *http.Client, validate func(string) (*url.URL, error), rawURL string) ([]byte, error) {
	parsed, err := validate(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain, text/markdown, application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxImportBytes+1))
}

func fetchNPMSkill(ctx context.Context, pkg string) ([]byte, string, error) {
	segments := strings.Split(pkg, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	metaURL := "https://registry.npmjs.org/" + strings.Join(segments, "/") + "/latest"
	metaBytes, err := defaultFetch(ctx, metaURL)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	var meta struct {
		Version string `json:"version"`
		Dist    struct {
			Tarball string `json:"tarball"`
		} `json:"dist"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil || strings.TrimSpace(meta.Dist.Tarball) == "" {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	tarURL, err := validateFetchURL(meta.Dist.Tarball)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "url_host_unsupported"})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tarURL.String(), nil)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	resp, err := defaultHTTPClient.Do(req)
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	tarBytes, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	gz, err := gzip.NewReader(bytes.NewReader(tarBytes))
	if err != nil {
		return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var fallback []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if clean == "package/SKILL.md" {
			data, err := io.ReadAll(io.LimitReader(tr, maxImportBytes+1))
			if err != nil {
				return nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "repo_fetch_failed"})
			}
			if len(data) > maxImportBytes {
				return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_too_large"})
			}
			return data, strings.TrimSpace(meta.Version), nil
		}
		if strings.HasSuffix(clean, "/SKILL.md") && fallback == nil {
			data, err := io.ReadAll(io.LimitReader(tr, maxImportBytes+1))
			if err == nil && len(data) <= maxImportBytes {
				fallback = data
			}
		}
	}
	if len(fallback) > 0 {
		return fallback, strings.TrimSpace(meta.Version), nil
	}
	return nil, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "skill_content_empty"})
}
