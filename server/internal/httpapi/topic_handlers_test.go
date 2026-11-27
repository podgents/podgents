package httpapi

import (
	"errors"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// TestQueryOptionalBool verifies parsing of optional boolean query parameters for topic listing.
func TestQueryOptionalBool(t *testing.T) {
	if got, err := queryOptionalBool("archived", ""); err != nil || got != nil {
		t.Fatalf("empty input = (%v, %v), want (nil, nil)", got, err)
	}
	for _, raw := range []string{"true", "TRUE", "1", " true "} {
		got, err := queryOptionalBool("archived", raw)
		if err != nil || got == nil || !*got {
			t.Fatalf("input %q = (%v, %v), want (true, nil)", raw, got, err)
		}
	}
	for _, raw := range []string{"false", "FALSE", "0", " false "} {
		got, err := queryOptionalBool("archived", raw)
		if err != nil || got == nil || *got {
			t.Fatalf("input %q = (%v, %v), want (false, nil)", raw, got, err)
		}
	}
	if _, err := queryOptionalBool("archived", "maybe"); err == nil {
		t.Fatal("invalid boolean must return an error")
	} else {
		var apiErr v1.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != v1.ErrInvalidArgument {
			t.Fatalf("expected invalid_argument, got %v", err)
		}
	}
}
