package install

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Artifact is the download response metadata for one target.
type Artifact struct {
	Body    io.ReadCloser
	Size    int64
	SHA256  string
	Version string
	Name    string
	ModTime time.Time
}

// ArtifactTarget is the artifact verification info for a platform at the pinned
// release, used by registered machines for updates.
type ArtifactTarget struct {
	Version string
	SHA256  string
	Size    int64
}

// Manifest exchanges a connect token for the pinned-version manifest.
func (s *Service) Manifest(ctx context.Context, plainToken string) (Manifest, error) {
	if !s.Configured() {
		return Manifest{}, errSourceUnconfigured
	}
	if _, err := s.authorizeToken(ctx, plainToken, tokenMustBeUnused, false); err != nil {
		return Manifest{}, err
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.Version != s.opts.Version {
		return Manifest{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_manifest_version_mismatch",
		})
	}
	if err := verifyComponentVersions(manifest, s.opts); err != nil {
		return Manifest{}, err
	}
	if err := manifest.Validate(s.opts.Targets); err != nil {
		s.opts.Logger.Error("install_manifest_invalid", "error", err.Error())
		return Manifest{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "artifact_manifest_invalid"})
	}
	if s.opts.MinDaemonVersion != "" {
		manifest.MinDaemonVersion = s.opts.MinDaemonVersion
	}
	return manifest, nil
}

// Artifact downloads an allowlisted artifact using a connect token.
func (s *Service) Artifact(ctx context.Context, plainToken, osName, arch string) (Artifact, error) {
	if !s.Configured() {
		return Artifact{}, errSourceUnconfigured
	}
	if _, err := s.authorizeToken(ctx, plainToken, tokenMustBeUnused, false); err != nil {
		return Artifact{}, err
	}
	if !allowedTarget(s.opts.Targets, osName, arch) {
		return Artifact{}, errArtifactUnavailable()
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Artifact{}, err
	}
	target, ok := manifest.Target(osName, arch)
	if !ok {
		return Artifact{}, errArtifactUnavailable()
	}
	return s.openArtifact(ctx, manifest, target, osName, arch)
}

// Target returns the artifact verification info for a platform at the pinned release.
func (s *Service) Target(ctx context.Context, osName, arch string) (ArtifactTarget, error) {
	manifest, target, err := s.resolveTarget(ctx, osName, arch)
	if err != nil {
		return ArtifactTarget{}, err
	}
	return ArtifactTarget{Version: manifest.Version, SHA256: target.SHA256, Size: target.Size}, nil
}

// ArtifactForUpdate streams the artifact for the pinned release; the caller has
// already verified machine credentials.
func (s *Service) ArtifactForUpdate(ctx context.Context, osName, arch string) (Artifact, error) {
	manifest, target, err := s.resolveTarget(ctx, osName, arch)
	if err != nil {
		return Artifact{}, err
	}
	return s.openArtifact(ctx, manifest, target, osName, arch)
}

func (s *Service) openArtifact(ctx context.Context, manifest Manifest, target ManifestTarget, osName, arch string) (Artifact, error) {
	body, err := s.source.Open(ctx, target)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{
		Body: body, Size: target.Size, SHA256: target.SHA256,
		Version: manifest.Version, Name: ArtifactName(manifest.Version, osName, arch),
		ModTime: readerModTime(body),
	}, nil
}

func (s *Service) resolveTarget(ctx context.Context, osName, arch string) (Manifest, ManifestTarget, error) {
	if !s.Configured() {
		return Manifest{}, ManifestTarget{}, errSourceUnconfigured
	}
	if !allowedTarget(s.opts.Targets, osName, arch) {
		return Manifest{}, ManifestTarget{}, errArtifactUnavailable()
	}
	manifest, err := s.source.Manifest(ctx)
	if err != nil {
		return Manifest{}, ManifestTarget{}, err
	}
	if manifest.Version != s.opts.Version {
		return Manifest{}, ManifestTarget{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason": "artifact_manifest_version_mismatch",
		})
	}
	if err := verifyComponentVersions(manifest, s.opts); err != nil {
		return Manifest{}, ManifestTarget{}, err
	}
	target, ok := manifest.Target(osName, arch)
	if !ok {
		return Manifest{}, ManifestTarget{}, errArtifactUnavailable()
	}
	return manifest, target, nil
}

type componentVersionCheck struct {
	component, declared, configured string
}

// componentVersions pairs each non-Daemon artifact with its manifest and configured versions.
func componentVersions(manifest Manifest, opts Options) [3]componentVersionCheck {
	return [3]componentVersionCheck{
		{"controlplane", manifest.ControlplaneVersion, opts.ControlplaneVersion},
		{"web", manifest.WebVersion, opts.WebVersion},
		{"desktop", manifest.DesktopVersion, opts.DesktopVersion},
	}
}

// verifyComponentVersions fails closed when the release manifest and the configured versions
// disagree for an artifact other than the Daemon.
func verifyComponentVersions(manifest Manifest, opts Options) error {
	for _, check := range componentVersions(manifest, opts) {
		if check.configured == "" || check.declared == check.configured {
			continue
		}
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{
			"reason":     "artifact_manifest_component_mismatch",
			"component":  check.component,
			"manifest":   check.declared,
			"configured": check.configured,
		})
	}
	return nil
}

// unsetComponentVersions reports artifacts the local release manifest declares while the config
// leaves the version empty.
func unsetComponentVersions(opts Options) []string {
	dir := strings.TrimSpace(opts.LocalDir)
	if dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return nil
	}
	var unset []string
	for _, check := range componentVersions(manifest, opts) {
		if check.declared != "" && check.configured == "" {
			unset = append(unset, check.component)
		}
	}
	return unset
}

func allowedTarget(targets []string, osName, arch string) bool {
	key := TargetKey(osName, arch)
	for _, target := range targets {
		if target == key {
			return true
		}
	}
	return false
}

func readerModTime(body io.ReadCloser) time.Time {
	file, ok := body.(*os.File)
	if !ok {
		return time.Time{}
	}
	info, err := file.Stat()
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
