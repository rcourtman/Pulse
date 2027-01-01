package config

import "time"

// The control plane that shares organization directories runs only on Linux.
func lockOrganizationDirectory(string, time.Duration) func() { return func() {} }
