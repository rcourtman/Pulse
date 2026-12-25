package securityutil

import "strings"

// LowerASCII lowercases A to Z and leaves every other character alone. Use it
// to compare host names: strings.ToLower also turns letters such as "İ" into
// plain ones, although a client connects to a different host for them.
func LowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}
