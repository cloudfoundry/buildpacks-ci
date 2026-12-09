// Package watchers provides depwatcher sources for third-party dependencies.
//
// This file implements a narrow PEP 440 Requires-Python marker evaluator used
// by the pypi source to decide whether a PyPI release is installable on a
// given Python version.
//
// Scope note: the syntax recognised here is the subset actually observed on
// PyPI for Requires-Python markers. Full PEP 440 version-specifier parsing
// (prereleases, local versions, epochs, etc.) is deliberately out of scope;
// Requires-Python only needs integer-dotted versions with simple operators.
// Anything unrecognised is reported as an error so the caller can apply its
// own policy (typically: treat the marker as "include").

package watchers

import (
	"fmt"
	"strconv"
	"strings"
)

// RequiresPython is a parsed Requires-Python marker.
//
// A marker is a comma-separated list of comparator clauses; the release is
// permitted on a target Python version only when every clause matches
// (AND semantics), matching pip's behaviour.
type RequiresPython struct {
	clauses []rpClause
	raw     string
}

type rpClause struct {
	op        string
	parts     []int
	wildcard  bool // true when the last segment was "*"
	wildcardN int  // index of the wildcard segment in parts, or -1
}

// ParseRequiresPython parses a Requires-Python marker.
//
// An empty or whitespace-only marker returns (nil, nil), meaning "no
// constraint". A syntactically invalid marker returns an error; callers
// should treat that case as "include" to stay conservative.
func ParseRequiresPython(marker string) (*RequiresPython, error) {
	marker = strings.TrimSpace(marker)
	if marker == "" {
		return nil, nil
	}
	rp := &RequiresPython{raw: marker}
	for _, clause := range strings.Split(marker, ",") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		c, err := parseRPClause(clause)
		if err != nil {
			return nil, fmt.Errorf("parse %q: %w", clause, err)
		}
		rp.clauses = append(rp.clauses, c)
	}
	if len(rp.clauses) == 0 {
		return nil, fmt.Errorf("no clauses in marker %q", marker)
	}
	return rp, nil
}

// Permits reports whether a target Python version is permitted by the marker.
//
// The target is an integer-dotted version string such as "3.10" or "3.12.4".
// A nil receiver is treated as unconstrained and always returns true.
func (rp *RequiresPython) Permits(targetVersion string) (bool, error) {
	if rp == nil {
		return true, nil
	}
	target, err := parsePythonVersion(targetVersion)
	if err != nil {
		return false, fmt.Errorf("parse target %q: %w", targetVersion, err)
	}
	for _, c := range rp.clauses {
		if !c.matches(target) {
			return false, nil
		}
	}
	return true, nil
}

// String returns the original marker text, useful for logging.
func (rp *RequiresPython) String() string {
	if rp == nil {
		return ""
	}
	return rp.raw
}

var rpOperators = []string{">=", "<=", "==", "!=", "~=", ">", "<"}

func parseRPClause(clause string) (rpClause, error) {
	var op, ver string
	for _, candidate := range rpOperators {
		if strings.HasPrefix(clause, candidate) {
			op = candidate
			ver = strings.TrimSpace(clause[len(candidate):])
			break
		}
	}
	if op == "" {
		return rpClause{}, fmt.Errorf("no recognised operator")
	}
	if ver == "" {
		return rpClause{}, fmt.Errorf("missing version after operator %q", op)
	}

	c := rpClause{op: op, wildcardN: -1}
	segs := strings.Split(ver, ".")
	for i, seg := range segs {
		if seg == "*" {
			if i != len(segs)-1 {
				return rpClause{}, fmt.Errorf("wildcard must be the final segment")
			}
			c.wildcard = true
			c.wildcardN = i
			break
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			return rpClause{}, fmt.Errorf("segment %q is not an integer", seg)
		}
		if n < 0 {
			return rpClause{}, fmt.Errorf("segment %q is negative", seg)
		}
		c.parts = append(c.parts, n)
	}
	if c.wildcard && op != "==" && op != "!=" {
		return rpClause{}, fmt.Errorf("wildcard only allowed with == or !=, not %q", op)
	}
	if !c.wildcard && len(c.parts) == 0 {
		return rpClause{}, fmt.Errorf("no numeric segments")
	}
	if op == "~=" && len(c.parts) < 2 {
		// PEP 440: ~= requires at least two version segments.
		return rpClause{}, fmt.Errorf("~= requires at least two segments")
	}
	return c, nil
}

func parsePythonVersion(v string) ([]int, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, fmt.Errorf("empty version")
	}
	var parts []int
	for _, seg := range strings.Split(v, ".") {
		n, err := strconv.Atoi(seg)
		if err != nil {
			return nil, fmt.Errorf("segment %q is not an integer", seg)
		}
		if n < 0 {
			return nil, fmt.Errorf("segment %q is negative", seg)
		}
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("no segments")
	}
	return parts, nil
}

func (c rpClause) matches(target []int) bool {
	switch c.op {
	case ">=":
		return cmpVersion(target, c.parts) >= 0
	case ">":
		return cmpVersion(target, c.parts) > 0
	case "<=":
		return cmpVersion(target, c.parts) <= 0
	case "<":
		return cmpVersion(target, c.parts) < 0
	case "==":
		if c.wildcard {
			return matchPrefix(target, c.parts)
		}
		return cmpVersion(target, c.parts) == 0
	case "!=":
		if c.wildcard {
			return !matchPrefix(target, c.parts)
		}
		return cmpVersion(target, c.parts) != 0
	case "~=":
		// X.Y    => >= X.Y, < (X+1)
		// X.Y.Z  => >= X.Y.Z, < X.(Y+1)
		if cmpVersion(target, c.parts) < 0 {
			return false
		}
		upper := make([]int, len(c.parts)-1)
		copy(upper, c.parts[:len(c.parts)-1])
		upper[len(upper)-1]++
		return cmpVersion(target, upper) < 0
	}
	return false
}

// cmpVersion compares two integer-dotted versions. Shorter versions are
// zero-padded, matching PEP 440 behaviour for Requires-Python markers.
func cmpVersion(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(a) {
			ai = a[i]
		}
		if i < len(b) {
			bi = b[i]
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	return 0
}

// matchPrefix reports whether target starts with prefix element-by-element.
// Used by the ==X.Y.* and !=X.Y.* wildcard forms.
func matchPrefix(target, prefix []int) bool {
	if len(target) < len(prefix) {
		return false
	}
	for i, p := range prefix {
		if target[i] != p {
			return false
		}
	}
	return true
}
