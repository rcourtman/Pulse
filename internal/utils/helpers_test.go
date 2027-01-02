package utils

import (
	"math"
	"testing"
	"time"
)

// --- IsHexString ---

func TestIsHexString(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"abcdef1234567890", true},
		{"ABCDEF", true},
		{"0", true},
		{"", false},
		{"xyz", false},
		{"abc def", false},
		{"12g4", false},
	}
	for _, tt := range tests {
		got := IsHexString(tt.input)
		if got != tt.expected {
			t.Errorf("IsHexString(%q) = %v, want %v", tt.input, got, tt.expected)
		}
	}
}

// --- CompareVersions prerelease ---

func TestCompareVersions_Prerelease(t *testing.T) {
	tests := []struct {
		a, b     string
		expected int
	}{
		// Stable > prerelease
		{"4.33.1", "4.33.1-rc1", 1},
		{"4.33.1-rc1", "4.33.1", -1},
		// Numeric prerelease comparison
		{"4.33.1-rc2", "4.33.1-rc1", 1},
		// More prerelease identifiers = higher
		{"4.33.1-rc.1.1", "4.33.1-rc.1", 1},
		// Both prerelease, same
		{"4.33.1-rc1", "4.33.1-rc1", 0},
	}
	for _, tt := range tests {
		got := CompareVersions(tt.a, tt.b)
		if got != tt.expected {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.expected)
		}
	}
}

// --- CompareVersions build metadata ---

func TestCompareVersions_BuildMetadata(t *testing.T) {
	// Build metadata MUST be ignored per semver
	tests := []struct {
		a, b     string
		expected int
	}{
		{"4.36.2+dirty", "4.36.2", 0},
		{"4.36.2+git.14", "4.36.2+git.1", 0},
		{"4.36.2+build123", "4.36.2+build789", 0},
	}
	for _, tt := range tests {
		got := CompareVersions(tt.a, tt.b)
		if got != tt.expected {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.expected)
		}
	}
}

// --- parseVersionNumber ---

func TestParseVersionNumber(t *testing.T) {
	tests := []struct {
		input    string
		expected int
	}{
		{"4", 4},
		{"33", 33},
		{"", 0},
		{"abc", 0},
		{"4abc", 4},
		{" 4 ", 4},
	}
	for _, tt := range tests {
		got := parseVersionNumber(tt.input)
		if got != tt.expected {
			t.Errorf("parseVersionNumber(%q) = %d, want %d", tt.input, got, tt.expected)
		}
	}
}

// --- parseNumericIdentifier ---

func TestParseNumericIdentifier(t *testing.T) {
	tests := []struct {
		input    string
		expected int
		isNum    bool
	}{
		{"42", 42, true},
		{"0", 0, true},
		{"", 0, false},
		{"abc", 0, false},
		{"12abc", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseNumericIdentifier(tt.input)
		if got != tt.expected || ok != tt.isNum {
			t.Errorf("parseNumericIdentifier(%q) = (%d, %v), want (%d, %v)", tt.input, got, ok, tt.expected, tt.isNum)
		}
	}
}

func TestEncodableUnixSeconds(t *testing.T) {
	zones := []*time.Location{time.UTC, time.FixedZone("east", 14*3600), time.FixedZone("west", -12*3600)}
	for _, seconds := range []int64{0, 1, -1, 1_700_000_000, -62135510400, 253402214399} {
		got := EncodableUnixSeconds(seconds)
		if got != seconds {
			t.Errorf("EncodableUnixSeconds(%d) = %d, want it unchanged", seconds, got)
		}
		for _, zone := range zones {
			if _, err := time.Unix(got, 0).In(zone).MarshalJSON(); err != nil {
				t.Errorf("encode %d in %s: %v", seconds, zone, err)
			}
		}
	}
	for _, seconds := range []int64{math.MinInt64, math.MaxInt64, 1_700_000_000_000, -62135510401, 253402214400} {
		if got := EncodableUnixSeconds(seconds); got != 0 {
			t.Errorf("EncodableUnixSeconds(%d) = %d, want 0", seconds, got)
		}
	}
}
