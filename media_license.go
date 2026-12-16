package searchwire

import "strings"

// normalizeMediaLicense maps a provider's raw licence string to a
// LicenseKind. The raw string is trimmed and lowercased, a trailing version
// such as "4.0" is dropped, spaces, '-' and '_' are removed, and one leading
// "cc" is removed before the remaining code is matched.
//
// The version is stripped before the separators so that "CC0 1.0" loses
// "1.0" while the "0" of CC0 survives: removing spaces first would fuse the
// two into "cc01.0", whose trailing version strip would empty the string.
func normalizeMediaLicense(raw string) LicenseKind {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return LicenseUnknown
	}
	s = stripLicenseVersion(s)
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_':
			return -1
		}
		return r
	}, s)
	s = strings.TrimPrefix(s, "cc")
	if s == "" {
		return LicenseUnknown
	}
	switch s {
	case "0", "zero":
		return LicenseCC0
	case "pdm", "publicdomain", "publicdomainmark":
		return LicensePublicDomain
	case "by":
		return LicenseCCBY
	case "bysa":
		return LicenseCCBYSA
	case "bync":
		return LicenseCCBYNC
	case "bynd":
		return LicenseCCBYND
	case "byncsa":
		return LicenseCCBYNCSA
	case "byncnd":
		return LicenseCCBYNCND
	default:
		return LicenseOther
	}
}

// stripLicenseVersion removes a trailing version such as "4.0", "1.0" or
// "2.5": a run of digits and dots containing at least one dot and starting
// and ending with a digit. A bare trailing number is kept — the "0" of
// "cc0" is part of the licence name, not a version.
func stripLicenseVersion(s string) string {
	start := len(s)
	for start > 0 {
		c := s[start-1]
		if (c < '0' || c > '9') && c != '.' {
			break
		}
		start--
	}
	candidate := s[start:]
	if !strings.Contains(candidate, ".") {
		return s
	}
	if candidate[0] < '0' || candidate[0] > '9' ||
		candidate[len(candidate)-1] < '0' || candidate[len(candidate)-1] > '9' {
		return s
	}
	return s[:start]
}
