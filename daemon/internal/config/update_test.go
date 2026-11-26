package config

import (
	"testing"
	"time"
)

func TestNormalizeUpdateDefaultsAndEnv(t *testing.T) {
	cfg := normalizeUpdate(Update{}, func(string) string { return "" })
	if cfg.Mode != UpdateModeNotify || cfg.MaxDefer != 24*time.Hour || cfg.KeepVersions != 3 {
		t.Fatalf("defaults = %+v", cfg)
	}
	env := map[string]string{"PODGENTS_DAEMON_UPDATE_MODE": "AUTO", "PODGENTS_DAEMON_UPDATE_WINDOW": "02:00-05:00"}
	cfg = normalizeUpdate(Update{Mode: UpdateModeOff}, func(key string) string { return env[key] })
	if cfg.Mode != UpdateModeAuto || cfg.Window != "02:00-05:00" {
		t.Fatalf("env override = %+v", cfg)
	}
}

func TestValidateUpdateRejectsUnknownMode(t *testing.T) {
	base := Default()
	base.Update = normalizeUpdate(Update{Mode: "sometimes"}, func(string) string { return "" })
	if err := base.ValidateUpdate(); err == nil {
		t.Fatal("unknown mode must fail closed instead of silently falling back")
	}
}

func TestUpdateWindow(t *testing.T) {
	update := Update{Window: "02:00-05:00"}
	inside := time.Date(2026, 11, 6, 3, 30, 0, 0, time.UTC)
	outside := time.Date(2026, 11, 6, 6, 0, 0, 0, time.UTC)
	if !update.WithinUpdateWindow(inside) || update.WithinUpdateWindow(outside) {
		t.Fatal("plain window comparison failed")
	}
	crossing := Update{Window: "22:00-06:00"}
	if !crossing.WithinUpdateWindow(time.Date(2026, 11, 6, 23, 0, 0, 0, time.UTC)) {
		t.Fatal("cross-midnight window must include the evening")
	}
	if !crossing.WithinUpdateWindow(time.Date(2026, 11, 6, 5, 0, 0, 0, time.UTC)) {
		t.Fatal("cross-midnight window must include the early morning")
	}
	if crossing.WithinUpdateWindow(time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("cross-midnight window must exclude midday")
	}
	if !(Update{}).WithinUpdateWindow(time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("empty window means any time")
	}
	base := Default()
	base.Update.Window = "25:00-26:00"
	if err := base.ValidateUpdate(); err == nil {
		t.Fatal("invalid window must be rejected at load time")
	}
}
