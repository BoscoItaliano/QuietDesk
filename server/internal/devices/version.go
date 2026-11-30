package devices

import (
	"strconv"
	"strings"
)

func supportedVersion(actual, minimum string) bool {
	used, usedPre, valid := parseVersion(actual)
	required, requiredPre, configured := parseVersion(minimum)
	if !valid || !configured {
		return false
	}
	for i := range used {
		if used[i] != required[i] {
			return used[i] > required[i]
		}
	}
	if usedPre == "" || requiredPre == "" {
		return usedPre == ""
	}
	left, right := strings.Split(usedPre, "."), strings.Split(requiredPre, ".")
	for index := range min(len(left), len(right)) {
		a, b := left[index], right[index]
		if a == b {
			continue
		}
		an, ae := strconv.ParseUint(a, 10, 64)
		bn, be := strconv.ParseUint(b, 10, 64)
		switch {
		case ae == nil && be == nil:
			return an > bn
		case ae == nil:
			return false
		case be == nil:
			return true
		default:
			return a > b
		}
	}
	return len(left) >= len(right)
}

func parseVersion(value string) ([3]uint64, string, bool) {
	version := [3]uint64{}
	buildless, _, _ := strings.Cut(value, "+")
	versionText, pre, hasPre := strings.Cut(buildless, "-")
	pieces := strings.Split(versionText, ".")
	if len(pieces) != len(version) || hasPre && pre == "" {
		return version, "", false
	}
	for index, text := range pieces {
		number, err := strconv.ParseUint(text, 10, 64)
		if err != nil || len(text) > 1 && text[0] == '0' {
			return version, "", false
		}
		version[index] = number
	}
	if hasPre {
		for _, identifier := range strings.Split(pre, ".") {
			if identifier == "" || strings.IndexFunc(identifier, func(c rune) bool {
				return c != '-' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
			}) >= 0 {
				return version, "", false
			}
		}
	}
	return version, pre, true
}
