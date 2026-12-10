// Package vdesktop manages an optional, isolated Linux virtual desktop across native Xvfb,
// BoxLite microVM, and Docker container backends without interfering with the host desktop.
package vdesktop

import (
	"fmt"
	"strconv"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// DefaultImageRepository aligns with the official PodGents GHCR image namespace.
	DefaultImageRepository = "ghcr.io/podgents/podgents-vdesktop"
	// DefaultImageTag matches versions.env VDESKTOP_IMAGE_TAG.
	DefaultImageTag = "0.1.0.1"
	// DefaultImage is the default multi-architecture OCI virtual desktop image.
	DefaultImage = DefaultImageRepository + ":" + DefaultImageTag
	// DefaultBoxLiteVersion matches versions.env BOXLITE_VERSION.
	DefaultBoxLiteVersion = "0.16.2"

	DefaultResolution       = "1280x800"
	DefaultProfile          = "standard"
	DefaultIdleSleepMinutes = 30
	DefaultGuestStreamPort  = 17890
	DefaultGuestDisplay     = ":99"
)

// Profile constants control CPU and memory limits for VM and container backends.
const (
	ProfileLight    = "light"
	ProfileStandard = "standard"
	ProfilePlus     = "plus"
)

// AllowedResolutions enumerates supported desktop canvas dimensions.
var AllowedResolutions = []string{
	"1024x768",
	"1280x800",
	"1440x900",
	"1920x1080",
}

// Config configures the optional per-machine Linux virtual desktop in daemon.yaml.
type Config struct {
	Enabled          bool   `yaml:"enabled,omitempty" json:"enabled"`
	Backend          string `yaml:"backend,omitempty" json:"backend"`
	Resolution       string `yaml:"resolution,omitempty" json:"resolution"`
	Profile          string `yaml:"profile,omitempty" json:"profile"`
	IdleSleepMinutes *int   `yaml:"idle_sleep_minutes,omitempty" json:"idle_sleep_minutes"`
	MountWorkspace   *bool  `yaml:"mount_workspace,omitempty" json:"mount_workspace"`
	Image            string `yaml:"image,omitempty" json:"image"`
	BoxLiteVersion   string `yaml:"boxlite_version,omitempty" json:"boxlite_version,omitempty"`
}

// Spec is the normalized, validated runtime configuration derived from Config.
type Spec struct {
	Enabled          bool   `json:"enabled"`
	PreferredBackend string `json:"backend"`
	Resolution       string `json:"resolution"`
	Width            int    `json:"width"`
	Height           int    `json:"height"`
	Profile          string `json:"profile"`
	CPUs             int    `json:"cpus"`
	MemoryMiB        int    `json:"memory_mib"`
	ShmSizeMiB       int    `json:"shm_size_mib,omitempty"`
	PidsLimit        int    `json:"pids_limit,omitempty"`
	IdleSleepMinutes int    `json:"idle_sleep_minutes"`
	MountWorkspace   bool   `json:"mount_workspace"`
	Image            string `json:"image"`
	ForcePull        bool   `json:"force_pull,omitempty"`
	BoxLiteVersion   string `json:"boxlite_version"`
}

// DefaultConfig returns a disabled virtual desktop configuration with safe defaults.
func DefaultConfig() Config {
	idle := DefaultIdleSleepMinutes
	mount := true
	return Config{
		Enabled:          false,
		Backend:          v1.VirtualDesktopBackendAuto,
		Resolution:       DefaultResolution,
		Profile:          DefaultProfile,
		IdleSleepMinutes: &idle,
		MountWorkspace:   &mount,
		Image:            DefaultImage,
		BoxLiteVersion:   DefaultBoxLiteVersion,
	}
}

// Normalize fills omitted fields with defaults and validates every field.
func (c Config) Normalize() (Spec, error) {
	backend := strings.ToLower(strings.TrimSpace(c.Backend))
	if backend == "" {
		backend = v1.VirtualDesktopBackendAuto
	}
	switch backend {
	case v1.VirtualDesktopBackendAuto,
		v1.VirtualDesktopBackendXvfb,
		v1.VirtualDesktopBackendBoxLite,
		v1.VirtualDesktopBackendDocker:
	default:
		return Spec{}, fmt.Errorf("invalid virtual_desktop.backend %q", c.Backend)
	}

	res := strings.ToLower(strings.TrimSpace(c.Resolution))
	if res == "" {
		res = DefaultResolution
	}
	w, h, err := ParseResolution(res)
	if err != nil {
		return Spec{}, err
	}

	profile := strings.ToLower(strings.TrimSpace(c.Profile))
	if profile == "" {
		profile = DefaultProfile
	}
	cpus, memMiB, err := ProfileResources(profile)
	if err != nil {
		return Spec{}, err
	}

	idle := DefaultIdleSleepMinutes
	if c.IdleSleepMinutes != nil {
		idle = *c.IdleSleepMinutes
	}
	if idle < 0 || idle > 24*60 {
		return Spec{}, fmt.Errorf("invalid virtual_desktop.idle_sleep_minutes %d", idle)
	}

	mount := true
	if c.MountWorkspace != nil {
		mount = *c.MountWorkspace
	}

	image := strings.TrimSpace(c.Image)
	if image == "" {
		image = DefaultImage
	}
	if _, err := v1.ValidateVirtualDesktopImage(image); err != nil {
		return Spec{}, fmt.Errorf("invalid virtual_desktop.image %q", c.Image)
	}

	boxVer := strings.TrimPrefix(strings.TrimSpace(c.BoxLiteVersion), "v")
	if boxVer == "" {
		boxVer = DefaultBoxLiteVersion
	}

	return Spec{
		Enabled:          c.Enabled,
		PreferredBackend: backend,
		Resolution:       fmt.Sprintf("%dx%d", w, h),
		Width:            w,
		Height:           h,
		Profile:          profile,
		CPUs:             cpus,
		MemoryMiB:        memMiB,
		ShmSizeMiB:       v1.DefaultVirtualDesktopShmSizeMiB,
		IdleSleepMinutes: idle,
		MountWorkspace:   mount,
		Image:            image,
		BoxLiteVersion:   boxVer,
	}, nil
}

// ToConfig converts a normalized Spec back into a YAML-serializable Config.
func (s Spec) ToConfig() Config {
	idle := s.IdleSleepMinutes
	mount := s.MountWorkspace
	return Config{
		Enabled:          s.Enabled,
		Backend:          s.PreferredBackend,
		Resolution:       s.Resolution,
		Profile:          s.Profile,
		IdleSleepMinutes: &idle,
		MountWorkspace:   &mount,
		Image:            s.Image,
		BoxLiteVersion:   s.BoxLiteVersion,
	}
}

// ParseResolution validates a WxH string within safe virtual display bounds.
func ParseResolution(raw string) (int, int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(raw)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid resolution %q (expected WxH)", raw)
	}
	w, errW := strconv.Atoi(parts[0])
	h, errH := strconv.Atoi(parts[1])
	if errW != nil || errH != nil || w < 640 || w > 3840 || h < 480 || h > 2160 {
		return 0, 0, fmt.Errorf("resolution %q out of range (640x480..3840x2160)", raw)
	}
	return w, h, nil
}

// ProfileResources returns the CPU count and memory MiB ceiling for a resource tier.
func ProfileResources(profile string) (cpus int, memoryMiB int, err error) {
	switch profile {
	case ProfileLight:
		return 1, 1024, nil
	case ProfileStandard:
		return 2, 2048, nil
	case ProfilePlus:
		return 4, 4096, nil
	default:
		return 0, 0, fmt.Errorf("invalid virtual_desktop.profile %q (expected light, standard, or plus)", profile)
	}
}
