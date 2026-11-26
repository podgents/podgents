package run

import "testing"

func TestBelowMinDaemonVersionHandlesRevision(t *testing.T) {
	cases := []struct {
		version string
		minimum string
		want    bool
	}{
		{"0.1.2", "0.1.2", false},
		{"0.1.2.0", "0.1.2", false},
		{"0.1.2.6", "0.1.2", false},
		{"0.1.2", "0.1.2.6", true},
		{"0.1.2.5", "0.1.2.6", true},
		{"0.2.0", "0.1.9", false},
		{"dev", "0.1.2", false},
	}
	for _, item := range cases {
		if got := BelowMinDaemonVersion(item.version, item.minimum); got != item.want {
			t.Fatalf("BelowMinDaemonVersion(%q,%q) = %v want %v", item.version, item.minimum, got, item.want)
		}
	}
}
