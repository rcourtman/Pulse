//go:build !linux || release

package gluetunprobe

import "context"

// Only the development Linux host runtime supports namespace checks.
func Check(context.Context, int, ...int) bool { return false }
