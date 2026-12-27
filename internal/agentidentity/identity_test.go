package agentidentity

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity/identitytest"
)

func TestTargetUsesCompilerMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ os, arch, arm, want string }{
		{"linux", "arm", "6", "linux-armv6"}, {"linux", "arm", "6,softfloat", "linux-armv6"},
		{"linux", "arm", "7,hardfloat", "linux-armv7"}, {"linux", "arm", "", ""}, {"linux", "arm", "5", ""}, {"linux", "arm", "6,unknown", ""},
		{"darwin", "arm", "7", ""}, {"solaris", "amd64", "", ""}, {"windows", "386", "", "windows-386"},
	} {
		got, err := Target(&debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "GOOS", Value: tc.os}, {Key: "GOARCH", Value: tc.arch}, {Key: "GOARM", Value: tc.arm}}})
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("%+v: %q %v", tc, got, err)
		}
	}
}

func TestRealStrippedExecutableIdentity(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"linux-amd64", "linux-armv6", "linux-armv7", "windows-amd64", "darwin-arm64"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			file := identitytest.Build(t, identitytest.Options{Version: "v6.2.0-rc.8", Target: target})
			if err := Validate(file, "6.2.0-rc.8+server.build", target); err != nil {
				t.Fatal(err)
			}
			for _, version := range []string{"v6.2.0", "v6.2.1", "v6.2.0-rc.9"} {
				var mismatch *VersionMismatchError
				err := Validate(file, version, target)
				if !errors.As(err, &mismatch) || mismatch.Actual != "v6.2.0-rc.8" || mismatch.Expected != version {
					t.Fatalf("checking %s as %s: got %v", target, version, err)
				}
			}
			var mismatch *VersionMismatchError
			if err := Validate(file, "v6.2.0", "windows-386"); err == nil || errors.As(err, &mismatch) {
				t.Fatalf("wrong platform must not identify an old download: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		o      identitytest.Options
		reason string
	}{
		{"stale-version", identitytest.Options{Version: "v6.2.10"}, "stale build"},
		{"extra-version-literal", identitytest.Options{Version: "v6.2.0", Extra: "v6.2.1"}, "stale build"},
		{"unexpected-package", identitytest.Options{Version: "v6.2.1", Package: "example.com/dependency/cmd/pulse-agent"}, "unexpected executable package"},
		{"unstamped", identitytest.Options{Version: "v6.2.1", Stamp: "unstamped"}, "missing bounded executable release identity"},
		{"conflicting-stamp", identitytest.Options{Version: "v6.2.1", Extra: "[[pulse-agent-release:v1:v6.2.0]]"}, "conflicting executable release identities"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := identitytest.Build(t, tc.o)
			if err := Validate(file, "v6.2.1", ""); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("%+v: expected %q, got %v", tc.o, tc.reason, err)
			}
		})
	}
	t.Run("no-trimpath", func(t *testing.T) {
		t.Parallel()
		file := identitytest.Build(t, identitytest.Options{Version: "v6.2.1", NoTrimpath: true})
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count(content, []byte("[[pulse-agent-release:v1:v6.2.1]]")) < 2 {
			t.Fatal("non-trimpath fixture did not contain repeated stamp metadata")
		}
		if err := Validate(file, "v6.2.1", ""); err != nil {
			t.Fatalf("legitimate repeated linker metadata: %v", err)
		}
	})
}

func TestReleaseStampBoundariesAndDuplicates(t *testing.T) {
	t.Parallel()
	stamp := "[[pulse-agent-release:v1:v6.2.1]]"
	for _, r := range []io.Reader{
		iotest.OneByteReader(strings.NewReader("before" + stamp + "after" + stamp)),
		iotest.DataErrReader(strings.NewReader("before" + stamp)),
	} {
		if got, err := readIdentity(r); got != "v6.2.1" || err != nil {
			t.Fatalf("short read: %q, %v", got, err)
		}
	}
	for _, body := range []string{stamp, stamp + stamp, strings.Repeat("x", 65530) + stamp} {
		got, err := readIdentity(bytes.NewBufferString(body))
		if got != "v6.2.1" || err != nil {
			t.Fatalf("%s %v", got, err)
		}
	}
	const conflict = "[[pulse-agent-release:v1:v6.2.10]]"
	for _, body := range []string{
		"v6.2.1", stamp[:len(stamp)-1], stamp + conflict,
		stamp + strings.Repeat("x", 2*65536-len(stamp)-4) + conflict,
	} {
		if _, err := readIdentity(strings.NewReader(body)); err == nil {
			t.Fatal("accepted missing or conflicting identity")
		}
	}
}

func TestReleaseIdentityScanUsesBoundedMemory(t *testing.T) {
	// A signed agent can be tens of MiB. Checking its stamp must not
	// allocate another chunk and a combined buffer for every read.
	const stamp = "[[pulse-agent-release:v1:v6.2.1]]"
	allocs := func(size int) float64 {
		input := strings.Repeat("x", size-6) + stamp + strings.Repeat("y", size)
		return testing.AllocsPerRun(5, func() {
			got, err := readIdentity(strings.NewReader(input))
			if err != nil || got != "v6.2.1" {
				t.Fatalf("read identity: %q, %v", got, err)
			}
		})
	}
	small, large := allocs(64<<10), allocs(2<<20)
	if large > small+8 {
		t.Fatalf("allocations grew with executable size: small %.0f, large %.0f", small, large)
	}
}

func TestRuntimeReleaseIdentityRequiresActualVariable(t *testing.T) {
	original := ReleaseIdentity
	t.Cleanup(func() { ReleaseIdentity = original })
	ReleaseIdentity = ""
	if _, err := RuntimeReleaseIdentity("v6.2.1"); err == nil {
		t.Fatal("unstamped executable accepted")
	}
	ReleaseIdentity = "[[pulse-agent-release:v1:v6.2.1]]"
	if got, err := RuntimeReleaseIdentity("6.2.1+build"); err != nil || got != ReleaseIdentity {
		t.Fatalf("canonical identity %q: %v", got, err)
	}
	if _, err := RuntimeReleaseIdentity("v6.2.10"); err == nil {
		t.Fatal("mismatched runtime version accepted")
	}
}

func TestMalformedReleaseStampIsIndependentOfAlignment(t *testing.T) {
	t.Parallel()
	valid := "[[pulse-agent-release:v1:v6.2.1]]"
	malformed := []string{
		"[[pulse-agent-release:v1:v" + strings.Repeat("1", 300) + ".2.3]]",
		"[[pulse-agent-release:v1:v6.2.1",
		"[[pulse-agent-release:v2:v6.2.1]]",
	}
	for _, bad := range malformed {
		for _, padding := range []int{0, 65520, 65535, 65536} {
			body := valid + strings.Repeat("x", padding) + bad
			if _, err := readIdentity(strings.NewReader(body)); err == nil {
				t.Fatalf("malformed identity accepted at padding %d", padding)
			}
		}
	}
}

func TestRecordedStampCorroboratesCanonicalSymbol(t *testing.T) {
	t.Parallel()
	stamp := "[[pulse-agent-release:v1:v6.2.1]]"
	symbol := "github.com/rcourtman/pulse-go-rewrite/internal/agentidentity.ReleaseIdentity="
	for _, tc := range []struct {
		flags string
		ok    bool
	}{
		{"-s -w", true}, {"-X " + symbol + stamp, true}, {"-X=" + symbol + stamp, true}, {"-X '" + symbol + stamp + "'", true},
		{"-X main.UnusedReleaseLiteral=" + stamp, false}, {"-X " + symbol + stamp + "suffix", false},
	} {
		err := validateRecordedStamp(&debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "-ldflags", Value: tc.flags}}}, "v6.2.1")
		if (err == nil) != tc.ok {
			t.Fatalf("%q: %v", tc.flags, err)
		}
	}
}
