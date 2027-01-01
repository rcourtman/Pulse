package updates

import "testing"

// Release tags, agent versions and VERSION files reach these comparisons.
func FuzzVersionOrder(f *testing.F) {
	f.Add("v5.1.0", "5.1.0-rc.1")
	f.Add("6.0.0-rc.99999999999999999999", "6.0.0-rc.1+git.3.gabcdef0")
	f.Add("99999999999999999999.0.0", "main-branch")
	f.Add("5.0.0-1-gabcdef0-dirty", "")
	f.Fuzz(func(t *testing.T, a, b string) {
		for _, raw := range []string{a, b} {
			if _, err := ParseVersion(normalizeVersionString(raw)); err != nil {
				t.Fatalf("normalized %q is not a version: %v", raw, err)
			}
			DescribeUsageDataVersion(raw)
		}
		left, leftErr := ParseVersion(a)
		right, rightErr := ParseVersion(b)
		if leftErr == nil && rightErr == nil && left.Compare(right) != -right.Compare(left) {
			t.Fatalf("%q and %q disagree on which is newer", a, b)
		}
	})
}
