package securityutil

import "testing"

func TestLowerASCIIKeepsLookalikeLetters(t *testing.T) {
	for in, want := range map[string]string{
		"NAS.Local:443":           "nas.local:443",
		"vcenter.PacİFIC.example": "vcenter.pacİfic.example",
	} {
		if got := LowerASCII(in); got != want {
			t.Errorf("LowerASCII(%q) = %q, want %q", in, got, want)
		}
	}
}
