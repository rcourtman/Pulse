package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLoggablePathHidesPushTokens(t *testing.T) {
	for in, want := range map[string]string{
		"/api/push/secret-token":        "/api/push/[REDACTED]",
		"/api/push/secret-token/fail":   "/api/push/[REDACTED]/fail",
		"//api/push/secret-token/start": "//api/push/[REDACTED]/start",
		"/api//push//secret-token":      "/api//push//[REDACTED]",
		"/api/state":                    "/api/state",
		"/":                             "/",
	} {
		if got := loggablePath(in); got != want {
			t.Errorf("loggablePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// Refusals of an address that is not quite a push check still carry its token,
// so every request path in the log goes through loggablePath.
func TestLogLinesUseLoggablePath(t *testing.T) {
	raw := regexp.MustCompile(`Str\("\w+", \w+\.URL\.Path\)`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("list package files: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := raw.Find(source); found != nil {
			t.Errorf("%s logs a request path without loggablePath: %s", file, found)
		}
	}
}
