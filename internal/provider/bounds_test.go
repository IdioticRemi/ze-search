package provider

import (
	"errors"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func TestParseAndNormalizeBounds(t *testing.T) {
	b, err := ParseBounds("3.711234,51.041234,3.751234,51.061234")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := api.MapBounds{West: 3.71123, South: 51.04123, East: 3.75124, North: 51.06124}
	if b != want {
		t.Fatalf("got %+v, want %+v", b, want)
	}
	// Normalization must be idempotent.
	formatted := FormatBounds(b)
	b2, err := ParseBounds(formatted)
	if err != nil || b2 != b {
		t.Fatalf("round-trip %q -> %+v, err=%v", formatted, b2, err)
	}
	// Negative zero normalizes to positive zero.
	z, err := ParseBounds("-0.000000,0,1,1")
	if err != nil || FormatBounds(z) != "0,0,1,1" {
		t.Fatalf("zero cleanup failed: %+v (%q) err=%v", z, FormatBounds(z), err)
	}

	// IEEE-754 edge cases must stay idempotent across repeated passes.
	for _, raw := range []string{
		"0.00014,51.04,0.00028,51.06",
		"0.00015,51.04,0.00029,51.06",
		"-73.99997,40.7,-73.95,40.75",
		"-80.65032,28.5,-80.6,28.6",
	} {
		t.Run("idempotent/"+raw, func(t *testing.T) {
			first, err := ParseBounds(raw)
			if err != nil {
				t.Fatalf("ParseBounds(%q) err=%v", raw, err)
			}
			formatted := FormatBounds(first)
			if formatted != raw {
				t.Fatalf("FormatBounds(ParseBounds(%q)) = %q, want exact match", raw, formatted)
			}
			second, err := ParseBounds(formatted)
			if err != nil || second != first {
				t.Fatalf("second pass drifted: %+v -> %+v (err=%v)", first, second, err)
			}
		})
	}

	invalid := []string{
		"",
		"1,2,3",
		"1,2,3,4,5",
		" 1,2,3,4",
		"1e1,2,3,4",
		"NaN,0,1,1",
		"0,Inf,1,1",
		"-181,0,0,1",
		"0,0,181,1",
		"0,-91,1,0",
		"0,0,1,91",
		"5,0,5,1",  // degenerate lon
		"0,5,1,5",  // degenerate lat
		"0,10,1,5", // inverted lat
	}
	for _, raw := range invalid {
		t.Run("invalid/"+raw, func(t *testing.T) {
			if _, err := ParseBounds(raw); !errors.Is(err, ErrInvalidBounds) {
				t.Fatalf("ParseBounds(%q) err=%v, want ErrInvalidBounds", raw, err)
			}
		})
	}

	for _, raw := range []string{"170,10,-170,20", "179.9,-10,-179.9,10"} {
		t.Run("dateline/"+raw, func(t *testing.T) {
			if _, err := ParseBounds(raw); !errors.Is(err, ErrDatelineBounds) {
				t.Fatalf("ParseBounds(%q) err=%v, want ErrDatelineBounds", raw, err)
			}
		})
	}
}
