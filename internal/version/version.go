// Package version wraps the shared libbuildpack version ordering and keeps the
// small amount of version parsing the update task still needs for version
// lines.
package version

import (
	"regexp"
	"strconv"

	"github.com/cloudfoundry/libbuildpack"
)

var dateVersionPattern = regexp.MustCompile(`^\d{8}_RC\d+$`)

// Compare orders two versions with the single shared implementation.
func Compare(a, b string) int {
	return libbuildpack.CompareVersions(a, b)
}

// IsDateVersion reports whether version is a date-based version such as
// 20240101_RC1.
func IsDateVersion(s string) bool {
	return dateVersionPattern.MatchString(s)
}

// Semver is the subset of the semver2 gem's SemVer.parse result the task uses
// for version-line matching. As in Ruby, non-semver strings (including 1- or
// 2-part versions) fail to parse.
type Semver struct {
	Original string
	Major    int
	Minor    int
	Patch    int
	Metadata string
}

// semver2's SemVer.parse uses an unanchored pattern (with an optional leading
// "v"), so it also accepts surrounding whitespace or trailing metadata.
var semverPattern = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)(.*)`)

// ParseSemver mirrors SemVer.parse: three numeric fields are required, extra
// text becomes metadata and is ignored for major/minor.
func ParseSemver(s string) (Semver, bool) {
	m := semverPattern.FindStringSubmatch(s)
	if m == nil {
		return Semver{}, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return Semver{}, false
	}
	return Semver{
		Original: s,
		Major:    major,
		Minor:    minor,
		Patch:    patch,
		Metadata: m[4],
	}, true
}
