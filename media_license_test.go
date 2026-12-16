package searchwire

import "testing"

func TestNormalizeMediaLicense(t *testing.T) {
	cases := []struct {
		raw  string
		want LicenseKind
	}{
		{"cc0", LicenseCC0},
		{"CC0 1.0", LicenseCC0},
		{"zero", LicenseCC0},
		{"cc-zero", LicenseCC0},
		{"0", LicenseCC0},
		{"pdm", LicensePublicDomain},
		{"Public domain", LicensePublicDomain},
		{"publicdomainmark", LicensePublicDomain},
		{"by 4.0", LicenseCCBY},
		{"CC BY", LicenseCCBY},
		{"cc-by", LicenseCCBY},
		{"CC BY-SA 4.0", LicenseCCBYSA},
		{"by-sa 4.0", LicenseCCBYSA},
		{"CC BY-NC 4.0", LicenseCCBYNC},
		{"CC BY-NC-SA 3.0", LicenseCCBYNCSA},
		{"by-nd 2.0", LicenseCCBYND},
		{"CC BY-NC-ND 4.0", LicenseCCBYNCND},
		{"Pixabay Content License", LicenseOther},
		{"Some Unknown Licence v9", LicenseOther},
		{"", LicenseUnknown},
		{"   ", LicenseUnknown},
	}
	for _, tc := range cases {
		if got := normalizeMediaLicense(tc.raw); got != tc.want {
			t.Errorf("normalizeMediaLicense(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
