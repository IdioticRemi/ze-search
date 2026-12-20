package provider

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
)

const (
	boundsPrecision = 1e5
	// Epsilon guards exact 5-decimal values whose IEEE-754 product is 1 ULP
	// off an integer (e.g. 0.00015*1e5, -73.99997*1e5) so NormalizeBounds is
	// strictly idempotent across repeated passes.
	boundsGridEps = 1e-9
)

var (
	// ErrInvalidBounds reports malformed, out-of-range, degenerate, or
	// dateline-crossing bounding-box coordinates.
	ErrInvalidBounds = errors.New("invalid map bounds")

	// ErrDatelineBounds reports a bounding box whose west longitude exceeds its
	// east longitude (crossing the antimeridian).
	ErrDatelineBounds = errors.New("dateline-crossing map bounds are not supported")

	decimalCoordRe = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
)

// ParseBounds parses and validates a "west,south,east,north" bounding-box
// string (RFC 7946 / Leaflet toBBoxString order) and returns normalized bounds.
// Coordinates must be finite decimal numbers in WGS84 range with south < north
// and west < east.
func ParseBounds(raw string) (api.MapBounds, error) {
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return api.MapBounds{}, ErrInvalidBounds
	}
	var vals [4]float64
	for i, part := range parts {
		if !decimalCoordRe.MatchString(part) {
			return api.MapBounds{}, ErrInvalidBounds
		}
		v, err := strconv.ParseFloat(part, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return api.MapBounds{}, ErrInvalidBounds
		}
		vals[i] = v
	}
	return NormalizeBounds(api.MapBounds{
		West:  vals[0],
		South: vals[1],
		East:  vals[2],
		North: vals[3],
	})
}

// ValidateBounds checks that b has finite WGS84 coordinates, is non-degenerate,
// and does not cross the antimeridian.
func ValidateBounds(b api.MapBounds) error {
	for _, v := range []float64{b.West, b.South, b.East, b.North} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return ErrInvalidBounds
		}
	}
	if b.West < -180 || b.West > 180 || b.East < -180 || b.East > 180 ||
		b.South < -90 || b.South > 90 || b.North < -90 || b.North > 90 {
		return ErrInvalidBounds
	}
	if b.West > b.East {
		return ErrDatelineBounds
	}
	if b.West == b.East || b.South >= b.North {
		return ErrInvalidBounds
	}
	return nil
}

// NormalizeBounds validates b and snaps outward to 5 decimal places (~1.1 m at
// the equator) so small floating-point jitter shares cache identity while a
// valid non-empty box never collapses to zero width or height.
func NormalizeBounds(b api.MapBounds) (api.MapBounds, error) {
	if err := ValidateBounds(b); err != nil {
		return api.MapBounds{}, err
	}
	norm := api.MapBounds{
		West:  cleanZero(math.Floor(b.West*boundsPrecision+boundsGridEps) / boundsPrecision),
		South: cleanZero(math.Floor(b.South*boundsPrecision+boundsGridEps) / boundsPrecision),
		East:  cleanZero(math.Ceil(b.East*boundsPrecision-boundsGridEps) / boundsPrecision),
		North: cleanZero(math.Ceil(b.North*boundsPrecision-boundsGridEps) / boundsPrecision),
	}
	if err := ValidateBounds(norm); err != nil {
		return api.MapBounds{}, err
	}
	return norm, nil
}

// FormatBounds encodes bounds canonically as "west,south,east,north".
func FormatBounds(b api.MapBounds) string {
	return strings.Join([]string{
		strconv.FormatFloat(cleanZero(b.West), 'f', -1, 64),
		strconv.FormatFloat(cleanZero(b.South), 'f', -1, 64),
		strconv.FormatFloat(cleanZero(b.East), 'f', -1, 64),
		strconv.FormatFloat(cleanZero(b.North), 'f', -1, 64),
	}, ",")
}

func cleanZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}
