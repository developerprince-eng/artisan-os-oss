package v1alpha1

import (
	"regexp"
	"strconv"
	"strings"
)

// versionPattern is the os_version of release.schema.json: a semantic version.
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z.-]+)?$`)

// ValidVersion reports whether v is a release version.
func ValidVersion(v string) bool { return versionPattern.MatchString(v) }

// CompareVersions orders two release versions by semantic version precedence:
// -1 when a is older than b, 0 when they rank the same (build metadata does
// not count), 1 when a is newer. Both must be valid.
func CompareVersions(a, b string) (int, error) {
	for _, v := range []string{a, b} {
		if !ValidVersion(v) {
			return 0, invalid("version %q is not MAJOR.MINOR.PATCH", v)
		}
	}
	coreA, preA := splitVersion(a)
	coreB, preB := splitVersion(b)
	if c := compareIdentifiers(coreA, coreB); c != 0 {
		return c, nil
	}
	switch {
	case preA == nil && preB == nil:
		return 0, nil
	case preA == nil: // a release is newer than its pre-releases
		return 1, nil
	case preB == nil:
		return -1, nil
	}
	return compareIdentifiers(preA, preB), nil
}

func splitVersion(v string) (core, pre []string) {
	v, _, _ = strings.Cut(v, "+")
	c, p, found := strings.Cut(v, "-")
	if found {
		pre = strings.Split(p, ".")
	}
	return strings.Split(c, "."), pre
}

// compareIdentifiers compares dot-separated identifiers: numbers by value and
// below words, words as text; when all are equal the longer list is newer.
func compareIdentifiers(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		x, errX := strconv.ParseUint(a[i], 10, 64)
		y, errY := strconv.ParseUint(b[i], 10, 64)
		c := 0
		switch {
		case errX == nil && errY == nil && x != y:
			c = -1
			if x > y {
				c = 1
			}
		case errX == nil && errY == nil:
		case errX == nil:
			c = -1
		case errY == nil:
			c = 1
		default:
			c = strings.Compare(a[i], b[i])
		}
		if c != 0 {
			return c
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
