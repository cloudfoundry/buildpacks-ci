package version

import (
	"testing"
)

func TestCompareUsesSharedOrdering(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"21.0.12", "21.0.12+1", -1},
		{"21.0.12+10", "21.0.12+11", -1},
		{"21.0.12+10", "21.0.12+9", 1},
		{"21.0.12", "21.0.12.1", -1},
		{"21.0.12.1", "21.0.12.1+1", -1},
		{"21.0.12.1+2", "21.0.12+12", 1},
		{"21.0.10.0.1", "21.0.10.1", -1},
		{"21.0.10.0.9", "21.0.10.0.10", -1},
		{"22.23.5", "22.23.6", -1},
		{"1.2", "1.2.0", 0},
		{"1.2.3", "1.2.3+build", 1},
		{"20240101_RC1", "20240102_RC1", -1},
		{"20241028_RC00", "20241028_RC1", -1},
	}
	for _, tc := range cases {
		if got := Compare(tc.a, tc.b); got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
		if got := Compare(tc.b, tc.a); got != -tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.b, tc.a, got, -tc.want)
		}
	}
}

func TestIsDateVersion(t *testing.T) {
	yes := []string{"20241028_RC00", "20240101_RC1"}
	no := []string{"2024-10-28", "20241028", "20241028_RC", "v20241028_RC1", " 20241028_RC1"}
	for _, s := range yes {
		if !IsDateVersion(s) {
			t.Errorf("IsDateVersion(%q) = false", s)
		}
	}
	for _, s := range no {
		if IsDateVersion(s) {
			t.Errorf("IsDateVersion(%q) = true", s)
		}
	}
}

func TestParseSemverMatchesSemver2Gem(t *testing.T) {
	parsed := []struct {
		input               string
		major, minor, patch int
	}{
		{"22.23.5", 22, 23, 5},
		{"22.23.5.1", 22, 23, 5},
		{"v1.2.3", 1, 2, 3},
		{"V1.2.3", 1, 2, 3},
		{" 1.2.3", 1, 2, 3},
		{"1.2.3 ", 1, 2, 3},
		{"1.2.3-alpha+build", 1, 2, 3},
		{"1.2.3abc", 1, 2, 3},
		{"foo1.2.3", 1, 2, 3},
		{"01.02.03", 1, 2, 3},
	}
	for _, tc := range parsed {
		got, ok := ParseSemver(tc.input)
		if !ok {
			t.Errorf("ParseSemver(%q) failed", tc.input)
			continue
		}
		if got.Major != tc.major || got.Minor != tc.minor || got.Patch != tc.patch {
			t.Errorf("ParseSemver(%q) = %+v", tc.input, got)
		}
	}
	for _, input := range []string{"22.23", "22", "20241028_RC00", "8u302", "v1.2"} {
		if got, ok := ParseSemver(input); ok {
			t.Errorf("ParseSemver(%q) = %+v, want failure", input, got)
		}
	}
}
