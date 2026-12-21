package v1alpha1

import "testing"

func TestCompareVersions(t *testing.T) {
	// Each version is older than the next.
	ordered := []string{"0.0.9", "0.1.0-alpha", "0.1.0-alpha.1", "0.1.0-alpha.beta", "0.1.0-beta", "0.1.0-beta.2",
		"0.1.0-beta.11", "0.1.0-rc.1", "0.1.0", "0.1.1", "0.2.0", "0.10.0", "1.0.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got, err := CompareVersions(a, b); err != nil || got != want {
				t.Errorf("CompareVersions(%s, %s) = %d, %v; want %d", a, b, got, err, want)
			}
		}
	}
	if got, err := CompareVersions("1.2.3+one", "1.2.3+two"); err != nil || got != 0 {
		t.Errorf("build metadata counted: %d %v", got, err)
	}
	for _, bad := range []string{"", "1", "1.2", "v1.2.3", "01.2.3", "1.2.3-", "1.2.3 ", "latest", "9999999999.0.0"} {
		if _, err := CompareVersions(bad, "1.0.0"); err == nil {
			t.Errorf("%q accepted", bad)
		}
		if _, err := CompareVersions("1.0.0", bad); err == nil {
			t.Errorf("%q accepted as the second version", bad)
		}
	}
}
