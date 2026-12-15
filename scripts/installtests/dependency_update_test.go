package installtests

import (
	"os"
	"regexp"
	"testing"
	"time"
)

const (
	alpineRuntimeLine       = "3.24"
	alpineRuntimeSupportEnd = "2028-06-01"
	nodeToolchainLine       = "24"
	nodeToolchainSupportEnd = "2028-04-30"
	containerSupportLead    = 180 * 24 * time.Hour
)

// assertDigestPinnedDockerStage allows automated digest refreshes while still
// rejecting shortened, malformed, mutable, or decoy base-image references for
// the named production stage.
func assertDigestPinnedDockerStage(t *testing.T, dockerfile, prefix, suffix string) {
	t.Helper()
	pattern := regexp.MustCompile(
		`(?m)^` + regexp.QuoteMeta(prefix) + `[0-9a-f]{64}` + regexp.QuoteMeta(suffix) + `$`,
	)
	if !pattern.MatchString(dockerfile) {
		t.Fatalf(
			"Dockerfile stage must use a full immutable digest: %s<64 lowercase hex characters>%s",
			prefix,
			suffix,
		)
	}
}

// assertPinnedActionUse allows automated GitHub Action SHA refreshes while
// rejecting unpinned tags, shortened hashes, or missing uses steps.
func assertPinnedActionUse(t *testing.T, text, action string) {
	t.Helper()
	pattern := regexp.MustCompile(
		`(?m)^\s*(?:-\s*)?uses:\s*` + regexp.QuoteMeta(action) + `@[0-9a-f]{40}(?:\s+#.*)?$`,
	)
	if !pattern.MatchString(text) {
		t.Fatalf("workflow must pin %s to a full 40-hex commit SHA", action)
	}
}

func isPinnedActionRef(uses, action string) bool {
	pattern := regexp.MustCompile(
		`^` + regexp.QuoteMeta(action) + `@[0-9a-f]{40}$`,
	)
	return pattern.MatchString(uses)
}

func TestIsPinnedActionRef(t *testing.T) {
	t.Parallel()
	if !isPinnedActionRef("actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce", "actions/setup-node") {
		t.Fatal("expected full 40-hex commit SHA to pass")
	}
	for _, bad := range []string{
		"actions/setup-node@v7.2.0",
		"actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5c",
		"actions/setup-node@8FCCF151E3BA8038C300F83B40C8FD1E94F9C5CE",
		"other/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce",
		"",
	} {
		if isPinnedActionRef(bad, "actions/setup-node") {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

const alpine324RuntimeDigest = "f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf"

const go12612AlpineBuilderDigest = "d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd"

const go12612DevcontainerDigest = "5f240956f965ebed294243ca174e775f8357e25d3a7bce8923d69c0909b08f7f"

const go12612BookwormScannerDigest = "3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff"

func TestGoContainerBuildersUseGovernedToolchain(t *testing.T) {
	t.Parallel()
	// The devcontainer and OSS scanner have distinct Debian OS bases, but must
	// retain the module's compiler patch. The server, control plane and mock
	// share one Alpine image.
	for _, fixture := range []struct {
		path    string
		pattern string
		image   string
	}{
		{"Dockerfile", `(?m)^FROM --platform=linux/amd64 (\S+) AS backend-builder$`, "golang:1.26.12-alpine@sha256:" + go12612AlpineBuilderDigest},
		{"deploy/provider-msp/Dockerfile.control-plane", `(?m)^FROM --platform=\$BUILDPLATFORM (\S+) AS builder$`, "golang:1.26.12-alpine@sha256:" + go12612AlpineBuilderDigest},
		{"tests/integration/mock-github-server/Dockerfile", `(?m)^FROM (\S+) AS builder$`, "golang:1.26.12-alpine@sha256:" + go12612AlpineBuilderDigest},
		{".devcontainer/Dockerfile", `(?m)^FROM (\S+)$`, "golang:1.26.12@sha256:" + go12612DevcontainerDigest},
		{".oss-scanner/Dockerfile", `(?m)^FROM (\S+) AS go-toolchain$`, "golang:1.26.12-bookworm@sha256:" + go12612BookwormScannerDigest},
	} {
		t.Run(fixture.path, func(t *testing.T) {
			contents, err := os.ReadFile(repoFile(fixture.path))
			if err != nil {
				t.Fatal(err)
			}
			matches := regexp.MustCompile(fixture.pattern).FindAllStringSubmatch(string(contents), -1)
			if len(matches) != 1 || matches[0][1] != fixture.image {
				t.Fatalf("Go build stage = %q; expected exactly one stage using %s", matches, fixture.image)
			}
		})
	}
	module, err := os.ReadFile(repoFile("go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^toolchain go1\.26\.12$`).Match(module) {
		t.Fatal("container compiler pins must match the governed go.mod toolchain")
	}
}

func TestNode24FrontendBuilderDigestIsAligned(t *testing.T) {
	t.Parallel()
	pattern := regexp.MustCompile(`(?m)^FROM --platform=linux/amd64 node:24-alpine@sha256:([0-9a-f]{64}) AS frontend-builder$`)
	var expectedDigest string
	var expectedPath string
	for _, path := range []string{
		repoFile("Dockerfile"),
		repoFile("deploy", "provider-msp", "Dockerfile.control-plane"),
	} {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read Node 24 builder Dockerfile %s: %v", path, err)
		}
		matches := pattern.FindStringSubmatch(string(contents))
		if len(matches) != 2 {
			t.Fatalf("%s must pin its amd64 Node 24 frontend builder by a full immutable digest", path)
		}
		if expectedDigest == "" {
			expectedDigest = matches[1]
			expectedPath = path
		} else if matches[1] != expectedDigest {
			t.Fatalf("%s Node 24 frontend builder digest is %s; expected %s (matching %s)", path, matches[1], expectedDigest, expectedPath)
		}
	}
}

// TestGovernedContainerBaseSupportWindow turns the upstream lifecycle date
// into an advance operational signal. Digest automation keeps a selected line
// patched, but it cannot move a deliberately governed major/minor tag.
func TestGovernedContainerBaseSupportWindow(t *testing.T) {
	t.Parallel()
	for _, policy := range []struct {
		name       string
		line       string
		supportEnd string
	}{
		{name: "Alpine", line: alpineRuntimeLine, supportEnd: alpineRuntimeSupportEnd},
		{name: "Node.js", line: nodeToolchainLine, supportEnd: nodeToolchainSupportEnd},
	} {
		supportEnd, err := time.Parse("2006-01-02", policy.supportEnd)
		if err != nil {
			t.Fatalf("parse %s %s support end: %v", policy.name, policy.line, err)
		}
		remaining := time.Until(supportEnd)
		if remaining < containerSupportLead {
			t.Fatalf(
				"%s %s has less than 180 days of normal support remaining (support ends %s); select and qualify a newer line",
				policy.name,
				policy.line,
				policy.supportEnd,
			)
		}
	}
}
