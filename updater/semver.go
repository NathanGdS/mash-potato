package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// version is a parsed semantic version (https://semver.org). Build metadata
// is accepted and ignored, as the spec requires for precedence.
type version struct {
	major, minor, patch uint64
	pre                 []string
}

// parseVersion parses "MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD]", with an
// optional leading "v".
func parseVersion(s string) (version, error) {
	raw := s
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var pre string
	if i := strings.IndexByte(s, '-'); i >= 0 {
		s, pre = s[:i], s[i+1:]
		if pre == "" {
			return version{}, fmt.Errorf("invalid version %q", raw)
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return version{}, fmt.Errorf("invalid version %q", raw)
	}
	nums := make([]uint64, 3)
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return version{}, fmt.Errorf("invalid version %q", raw)
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return version{}, fmt.Errorf("invalid version %q", raw)
		}
		nums[i] = n
	}
	v := version{major: nums[0], minor: nums[1], patch: nums[2]}
	if pre != "" {
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if id == "" {
				return version{}, fmt.Errorf("invalid version %q", raw)
			}
		}
	}
	return v, nil
}

// compare returns -1, 0 or 1 following semver precedence rules.
func (v version) compare(o version) int {
	for _, d := range [][2]uint64{{v.major, o.major}, {v.minor, o.minor}, {v.patch, o.patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	// A version without pre-release has higher precedence than one with.
	switch {
	case len(v.pre) == 0 && len(o.pre) == 0:
		return 0
	case len(v.pre) == 0:
		return 1
	case len(o.pre) == 0:
		return -1
	}
	for i := 0; i < len(v.pre) && i < len(o.pre); i++ {
		if c := comparePreID(v.pre[i], o.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(v.pre) < len(o.pre):
		return -1
	case len(v.pre) > len(o.pre):
		return 1
	}
	return 0
}

func comparePreID(a, b string) int {
	an, aErr := strconv.ParseUint(a, 10, 64)
	bn, bErr := strconv.ParseUint(b, 10, 64)
	switch {
	case aErr == nil && bErr == nil:
		if an < bn {
			return -1
		} else if an > bn {
			return 1
		}
		return 0
	case aErr == nil: // numeric identifiers have lower precedence
		return -1
	case bErr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

// IsDevVersion reports whether v is the placeholder version of a build that
// was not produced by the release workflow.
func IsDevVersion(v string) bool {
	parsed, err := parseVersion(v)
	return err != nil || (parsed.major == 0 && parsed.minor == 0 && parsed.patch == 0 && len(parsed.pre) == 0)
}

// IsNewer reports whether candidate should be offered to a user running
// current. Dev builds never update and pre-releases are never offered.
func IsNewer(current, candidate string) bool {
	if IsDevVersion(current) {
		return false
	}
	cur, err := parseVersion(current)
	if err != nil {
		return false
	}
	cand, err := parseVersion(candidate)
	if err != nil || len(cand.pre) > 0 {
		return false
	}
	return cand.compare(cur) > 0
}
