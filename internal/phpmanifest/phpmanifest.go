// Package phpmanifest ports tasks/update-buildpack-dependency/php_manifest.rb.
package phpmanifest

import (
	"strconv"
	"strings"

	"github.com/cloudfoundry/buildpacks-ci/internal/manifest"
)

// UpdateDefaults updates the default version entry for targetName in place.
// For nginx it only updates when the incoming version has an odd minor, matching
// the legacy PHP manifest behaviour.
func UpdateDefaults(manifestDoc *manifest.Value, targetName, resourceVersion string) bool {
	defaults := manifestDoc.Get("default_versions")
	if defaults == nil || defaults.Kind != manifest.KindSeq {
		return false
	}
	changed := false
	for _, entry := range defaults.Seq {
		if entry == nil || entry.Kind != manifest.KindMap {
			continue
		}
		name := entry.Get("name").String()
		if name != targetName {
			continue
		}
		if name == "nginx" {
			if minorOdd(resourceVersion) {
				entry.Set("version", manifest.Str(resourceVersion))
				changed = true
			}
		} else {
			entry.Set("version", manifest.Str(resourceVersion))
			changed = true
		}
	}
	return changed
}

func minorOdd(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	// Gem::Version accepts non-numeric segments; treat unparseable as not odd.
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	return minor%2 != 0
}
