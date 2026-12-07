package updater

import (
	"strconv"
	"strings"
)

// CompareVersions compares two version strings according to SemVer 2.0.0 rules.
// It returns -1 if current < latest, 0 if equal, and 1 if current > latest.
// Empty strings and "dev" are treated as older than any valid release version.
func CompareVersions(current, latest string) int {
	curTrim := strings.TrimSpace(current)
	latTrim := strings.TrimSpace(latest)

	curDev := isDevVersion(curTrim)
	latDev := isDevVersion(latTrim)
	if curDev && latDev {
		return 0
	}

	cv, curOK := parseSemver(curTrim)
	lv, latOK := parseSemver(latTrim)

	if curDev {
		if latOK {
			return -1
		}
		return 0
	}
	if latDev {
		if curOK {
			return 1
		}
		return 0
	}
	if !curOK || !latOK {
		return 0
	}

	if cv.major != lv.major {
		return cmpUint64(cv.major, lv.major)
	}
	if cv.minor != lv.minor {
		return cmpUint64(cv.minor, lv.minor)
	}
	if cv.patch != lv.patch {
		return cmpUint64(cv.patch, lv.patch)
	}

	if cv.pre == "" && lv.pre == "" {
		return 0
	}
	if cv.pre == "" {
		return 1
	}
	if lv.pre == "" {
		return -1
	}
	return comparePreRelease(cv.pre, lv.pre)
}

type semver struct {
	major uint64
	minor uint64
	patch uint64
	pre   string
}

func isDevVersion(s string) bool {
	return s == "" || strings.EqualFold(s, "dev")
}

func parseSemver(s string) (semver, bool) {
	if s == "" {
		return semver{}, false
	}
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return semver{}, false
	}

	// Strip build metadata (+...).
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}

	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
		if pre == "" {
			return semver{}, false
		}
	}

	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, false
	}

	var nums [3]uint64
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return semver{}, false
		}
		nums[i] = n
	}

	return semver{
		major: nums[0],
		minor: nums[1],
		patch: nums[2],
		pre:   pre,
	}, true
}

func comparePreRelease(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	n := len(aParts)
	if len(bParts) < n {
		n = len(bParts)
	}
	for i := 0; i < n; i++ {
		ap, bp := aParts[i], bParts[i]
		if ap == bp {
			continue
		}
		aNum, aIsNum := parseDigits(ap)
		bNum, bIsNum := parseDigits(bp)
		switch {
		case aIsNum && bIsNum:
			return cmpUint64(aNum, bNum)
		case aIsNum && !bIsNum:
			return -1
		case !aIsNum && bIsNum:
			return 1
		default:
			if ap < bp {
				return -1
			}
			return 1
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

func parseDigits(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func cmpUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
