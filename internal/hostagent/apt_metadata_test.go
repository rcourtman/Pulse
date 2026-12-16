package hostagent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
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
	check := func(want time.Time) {
		t.Helper()
		if got := aptRefreshMarkerAt(root, now); !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	var unknown time.Time
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	check(unknown)
	write("lists/repo_InRelease", "release", recent)
	write("lists/repo_Packages.old", "backup", recent)
	write("lists/repo_Packages.gz", "", recent)
	write("periodic/update-stamp", "", old)
	check(unknown)
	write("lists/repo_Packages.lz4", "index", now)
	check(old)
	if err := os.Symlink("update-stamp", filepath.Join(root, "periodic/update-success-stamp")); err != nil {
		t.Fatal(err)
	}
	check(old)
	if err := os.Remove(filepath.Join(root, "periodic/update-success-stamp")); err != nil {
		t.Fatal(err)
	}
	write("periodic/update-success-stamp", "", recent)
	check(recent)
	write("periodic/update-stamp", "", now)
	check(now)
	write("periodic/update-success-stamp", "", now.Add(time.Second))
	check(unknown)
}

func TestAPTMetadataBoundToSuccessfulInspection(t *testing.T) {
	m := newPackageUpdateManager("debian", newPackageManagerLease())
	if m.aptRefreshMarker != nil {
		t.Fatal("action manager gained extra inspection")
	}
	now := time.Now().UTC()
	m.now = func() time.Time { return now }
	m.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
	m.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	var reads int
	m.aptRefreshMarker = func(checked time.Time) time.Time { reads++; return checked.Add(-time.Hour) }
	m.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		return packageUpdateCommandResult{}
	}
	first := m.Snapshot(context.Background(), false)
	now = now.Add(time.Minute)
	cached := m.Snapshot(context.Background(), false)
	if reads != 1 || !first.APTRefreshMarkerAt.Equal(first.CheckedAt.Add(-time.Hour)) || !first.APTRefreshMarkerAt.Equal(cached.APTRefreshMarkerAt) {
		t.Fatalf("marker detached from snapshot: %+v %+v", first, cached)
	}
	m.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		return packageUpdateCommandResult{exitCode: 1}
	}
	failed := m.Snapshot(context.Background(), true)
	if failed.Error == "" || !failed.APTRefreshMarkerAt.IsZero() || reads != 1 {
		t.Fatal("failed simulation produced refresh evidence")
	}
}
