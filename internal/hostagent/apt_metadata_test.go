package hostagent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestAPTMetadataDevelopmentBoundary(t *testing.T) {
	for _, version := range []string{"", "v6.11.0", "6.11.0-beta.1", "0.1.0-dev", "dev"} {
		for _, consent := range []bool{true, false} {
			want := version == "dev" && consent && runtime.GOOS == "linux" && agentshost.DevelopmentAPTMetadata && agentidentity.ReleaseIdentity == ""
			if allowAPTMetadata(version, consent) != want {
				t.Errorf("version %q consent %t", version, consent)
			}
		}
	}
}

func TestAPTMetadataLocalMarkers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux APT evidence")
	}
	now := time.Now().UTC().Truncate(time.Second)
	root := t.TempDir()
	write := func(name, contents string, stamp time.Time) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want time.Time, issue string) {
		t.Helper()
		if got, reason := aptMetadataAt(root, now); !got.Equal(want) || reason != issue {
			t.Fatalf("got %v %q want %v %q", got, reason, want, issue)
		}
	}
	var unknown time.Time
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	check(unknown, agentshost.APTListsMissing)
	write("lists/repo_Packages.lz4", "index", now)
	check(unknown, agentshost.APTRefreshUnknown)
	write("lists/repo_Packages.lz4", "", now)
	write("lists/repo_InRelease", "release", recent)
	write("lists/repo_Packages.old", "backup", recent)
	write("lists/repo_Packages.gz", "", recent)
	write("periodic/update-stamp", "", old)
	check(unknown, agentshost.APTListsMissing)
	write("lists/repo_Packages.lz4", "index", now)
	check(old, "")
	if err := os.Symlink("update-stamp", filepath.Join(root, "periodic/update-success-stamp")); err != nil {
		t.Fatal(err)
	}
	check(old, "")
	if err := os.Remove(filepath.Join(root, "periodic/update-success-stamp")); err != nil {
		t.Fatal(err)
	}
	write("periodic/update-success-stamp", "", recent)
	check(recent, "")
	write("periodic/update-stamp", "", now)
	check(now, "")
	write("periodic/update-success-stamp", "", now.Add(time.Second))
	check(unknown, agentshost.APTMetadataUnverifiable)
}

func TestAPTMetadataBoundToSuccessfulInspection(t *testing.T) {
	m := newPackageUpdateManager("debian", newPackageManagerLease())
	if m.aptMetadata != nil {
		t.Fatal("action manager gained extra inspection")
	}
	now := time.Now().UTC()
	m.now = func() time.Time { return now }
	m.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
	m.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	var reads int
	m.aptMetadata = func(checked time.Time) (time.Time, string) { reads++; return checked.Add(-time.Hour), "" }
	m.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		return packageUpdateCommandResult{}
	}
	first := m.Snapshot(context.Background(), false)
	now = now.Add(time.Minute)
	cached := m.Snapshot(context.Background(), false)
	if reads != 1 || !first.APTRefreshMarkerAt.Equal(first.CheckedAt.Add(-time.Hour)) || !first.APTRefreshMarkerAt.Equal(cached.APTRefreshMarkerAt) {
		t.Fatalf("marker detached from snapshot: %+v %+v", first, cached)
	}
	m.aptMetadata = func(time.Time) (time.Time, string) { reads++; return time.Time{}, agentshost.APTListsMissing }
	missing := m.Snapshot(context.Background(), true)
	if missing.APTMetadataIssue != agentshost.APTListsMissing || !missing.APTRefreshMarkerAt.IsZero() || m.Snapshot(context.Background(), false).APTMetadataIssue != missing.APTMetadataIssue || reads != 2 {
		t.Fatal("metadata issue was not bound to the new snapshot")
	}
	m.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		return packageUpdateCommandResult{exitCode: 1}
	}
	failed := m.Snapshot(context.Background(), true)
	if failed.Error == "" || !failed.APTRefreshMarkerAt.IsZero() || failed.APTMetadataIssue != "" || reads != 2 {
		t.Fatal("failed simulation produced refresh evidence")
	}
}

func TestAPTMetadataCannotConfirmAbsence(t *testing.T) {
	root := t.TempDir()
	lists := filepath.Join(root, "lists")
	if err := os.Symlink(t.TempDir(), lists); err != nil {
		t.Fatal(err)
	}
	if stamp, issue := aptMetadataAt(root, time.Now()); !stamp.IsZero() || issue != agentshost.APTMetadataUnverifiable {
		t.Fatalf("unsafe directory: %v %q", stamp, issue)
	}
	if err := os.Remove(lists); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lists, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 4097 {
		if err := os.WriteFile(filepath.Join(lists, strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if stamp, issue := aptMetadataAt(root, time.Now()); !stamp.IsZero() || issue != agentshost.APTScanIncomplete {
		t.Fatalf("bounded scan: %v %q", stamp, issue)
	}
}

func TestAPTMetadataRequiresMatchingPreviewIdentityAndConsent(t *testing.T) {
	previous := agentidentity.ReleaseIdentity
	t.Cleanup(func() { agentidentity.ReleaseIdentity = previous })
	for _, tc := range []struct {
		stamp   string
		allowed string
	}{
		{"broken", ""},
		{"[[pulse-agent-release:v1:v6.12.0-alpha.1]]", "v6.12.0-alpha.1"},
		{"[[pulse-agent-release:v1:v6.12.0-beta.1]]", "v6.12.0-beta.1"},
		{"[[pulse-agent-release:v1:v6.12.0-rc.1]]", ""},
		{"[[pulse-agent-release:v1:v6.12.0]]", ""},
	} {
		agentidentity.ReleaseIdentity = tc.stamp
		for _, v := range []string{"dev", "v6.12.0-alpha.1", "v6.12.0-beta.1", "v6.12.0-rc.1", "v6.12.0"} {
			want := v == tc.allowed && runtime.GOOS == "linux" && featurerelease.SoftwareUpdates()
			if allowAPTMetadata(v, true) != want || allowAPTMetadata(v, false) || DevelopmentPackageInspection(v) {
				t.Fatalf("wrong package or kernel inspection policy for %s with %s", v, tc.stamp)
			}
		}
	}
}

func TestAPTListsStale(t *testing.T) {
	now := time.Now()
	root := t.TempDir()
	check := func(want bool, when string) {
		t.Helper()
		if got := aptListsStaleAt(root, now); got != want {
			t.Fatalf("%s: stale = %t", when, got)
		}
	}
	check(true, "never fetched")
	lists := filepath.Join(root, "lists")
	if err := os.Mkdir(lists, 0o700); err != nil {
		t.Fatal(err)
	}
	check(true, "empty")
	if err := os.WriteFile(filepath.Join(lists, "repo_Packages"), []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(false, "just fetched")
	old := now.Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(lists, old, old); err != nil {
		t.Fatal(err)
	}
	check(true, "a month ago")
	if aptListsStaleAt(filepath.Join(root, "missing"), now) {
		t.Fatal("a system without APT's directory has no lists to judge")
	}
}
