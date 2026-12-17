// Package dependencies ports tasks/update-buildpack-dependency/dependencies.rb.
package dependencies

import (
	"fmt"
	"sort"
	"strings"

	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
	"github.com/cloudfoundry/buildpacks-ci/internal/version"
)

// Dependencies decides how a newly built dependency modifies the manifest.
type Dependencies struct {
	dep                *manifest.Value
	line               string
	removalStrategy    string
	dependencies       []*manifest.Value
	matchingDeps       []*manifest.Value
	dependenciesLatest []*manifest.Value
}

// New constructs a Dependencies helper. line is the VERSION_LINE_TYPE value
// ("" for nil/empty/unspecified).
func New(dep *manifest.Value, line, removalStrategy string, deps, latestReleased []*manifest.Value) (*Dependencies, error) {
	d := &Dependencies{
		dep:                dep,
		line:               line,
		removalStrategy:    removalStrategy,
		dependencies:       deps,
		dependenciesLatest: latestReleased,
	}
	if err := d.ValidateLine(); err != nil {
		return nil, err
	}
	for _, existing := range deps {
		if d.sameDependencyLine(stacksOf(existing), versionOf(existing), nameOf(existing)) {
			d.matchingDeps = append(d.matchingDeps, existing)
		}
	}
	return d, nil
}

// Switch returns the new dependency list.
func (d *Dependencies) Switch() ([]*manifest.Value, error) {
	var out []*manifest.Value
	switch {
	case d.matchingVersionIncludes(versionOf(d.dep)):
		for _, existing := range d.dependencies {
			if d.sameDependencyLine(stacksOf(existing), versionOf(existing), nameOf(existing)) &&
				versionOf(existing) == versionOf(d.dep) {
				continue
			}
			out = append(out, existing)
		}
		out = append(out, d.dep)
	case !d.anyStackDep() && d.versionExistsForDifferentStack():
		out = without(d.dependencies, d.matchingDeps)
		out = append(out, d.dep)
		out = append(out, d.dependenciesLatestReleased()...)
	case d.removalStrategy == "keep_all":
		out = append(out, d.dependencies...)
		out = append(out, d.dep)
	default:
		latest, err := d.latest()
		if err != nil {
			return nil, err
		}
		if !latest {
			return d.dependencies, nil
		}
		out = without(d.dependencies, d.matchingDeps)
		out = append(out, d.dep)
		out = append(out, d.dependenciesLatestReleased()...)
	}
	if err := sortDependencies(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *Dependencies) matchingVersionIncludes(ver string) bool {
	for _, existing := range d.matchingDeps {
		if versionOf(existing) == ver {
			return true
		}
	}
	return false
}

func (d *Dependencies) latest() (bool, error) {
	for _, existing := range d.matchingDeps {
		if version.Compare(versionOf(d.dep), versionOf(existing)) != 1 {
			return false, nil
		}
	}
	return true, nil
}

func (d *Dependencies) versionExistsForDifferentStack() bool {
	depStacks := stacksOf(d.dep)
	for _, existing := range d.dependencies {
		if nameOf(existing) != nameOf(d.dep) || versionOf(existing) != versionOf(d.dep) {
			continue
		}
		if disjoint(stacksOf(existing), depStacks) {
			return true
		}
	}
	return false
}

func (d *Dependencies) anyStackDep() bool {
	return strings.Contains(uriOf(d.dep), "any-stack")
}

func (d *Dependencies) sameDependencyLine(stacks []string, ver, depName string) bool {
	if depName != nameOf(d.dep) {
		return false
	}
	if !d.anyStackDep() && !depIncludesAtLeastTheseStacks(stacks, stacksOf(d.dep)) {
		return false
	}
	if version.IsDateVersion(ver) || version.IsDateVersion(versionOf(d.dep)) {
		return true
	}
	parsed, ok := version.ParseSemver(ver)
	if !ok {
		return false
	}
	depVersion, ok := version.ParseSemver(versionOf(d.dep))
	if !ok {
		return false
	}
	switch d.line {
	case "major":
		return parsed.Major == depVersion.Major
	case "minor":
		return parsed.Major == depVersion.Major && parsed.Minor == depVersion.Minor
	case "nginx":
		return parsed.Major == depVersion.Major && (parsed.Minor%2 == 0) == (depVersion.Minor%2 == 0)
	case "", "null":
		return true
	default:
		return false
	}
}

// ValidateLine raises the same error Ruby does for an unknown line type.
func (d *Dependencies) ValidateLine() error {
	switch d.line {
	case "major", "minor", "nginx", "", "null":
		return nil
	default:
		return fmt.Errorf("Unknown version line specifier: %s", d.line)
	}
}

func (d *Dependencies) dependenciesLatestReleased() []*manifest.Value {
	if d.removalStrategy != "keep_latest_released" {
		return nil
	}
	var best *manifest.Value
	for _, candidate := range d.dependenciesLatest {
		if !d.sameDependencyLine(stacksOf(candidate), versionOf(candidate), nameOf(candidate)) {
			continue
		}
		if best == nil || version.Compare(versionOf(candidate), versionOf(best)) > 0 {
			best = candidate
		}
	}
	if best == nil {
		return nil
	}
	return []*manifest.Value{best}
}

func depIncludesAtLeastTheseStacks(manifestStacks, depStacks []string) bool {
	// manifest_stacks.nil? or (manifest_stacks - dep_stacks).empty?
	if manifestStacks == nil {
		return true
	}
	for _, stack := range manifestStacks {
		if !containsString(depStacks, stack) {
			return false
		}
	}
	return true
}

func disjoint(a, b []string) bool {
	for _, x := range a {
		if containsString(b, x) {
			return false
		}
	}
	return true
}

func without(all, remove []*manifest.Value) []*manifest.Value {
	removeSet := map[*manifest.Value]bool{}
	for _, item := range remove {
		removeSet[item] = true
	}
	out := make([]*manifest.Value, 0, len(all))
	for _, item := range all {
		if !removeSet[item] {
			out = append(out, item)
		}
	}
	return out
}

func sortDependencies(deps []*manifest.Value) error {
	sort.SliceStable(deps, func(i, j int) bool {
		a, b := deps[i], deps[j]
		if an, bn := nameOf(a), nameOf(b); an != bn {
			return an < bn
		}
		if c := version.Compare(versionOf(a), versionOf(b)); c != 0 {
			return c < 0
		}
		return compareStrings(stacksOf(a), stacksOf(b)) < 0
	})
	return nil
}

func compareStrings(a, b []string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

func containsString(items []string, s string) bool {
	for _, item := range items {
		if item == s {
			return true
		}
	}
	return false
}

func nameOf(dep *manifest.Value) string {
	if dep == nil {
		return ""
	}
	return dep.Get("name").String()
}

func versionOf(dep *manifest.Value) string {
	if dep == nil {
		return ""
	}
	return dep.Get("version").String()
}

func uriOf(dep *manifest.Value) string {
	if dep == nil {
		return ""
	}
	return dep.Get("uri").String()
}

func stacksOf(dep *manifest.Value) []string {
	if dep == nil {
		return nil
	}
	v := dep.Get("cf_stacks")
	if v == nil || v.Kind == manifest.KindNull {
		return nil
	}
	if v.Kind != manifest.KindSeq {
		return nil
	}
	return v.Strings()
}
