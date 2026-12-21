//go:build release

package host

// DevelopmentAPTMetadata gates the extra agent observation at both ends
// of the report. Released agent builds also carry a stamped version.
const DevelopmentAPTMetadata = false
