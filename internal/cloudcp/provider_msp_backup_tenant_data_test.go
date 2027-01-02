package cloudcp

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A client runtime moves its files into orgs/default when it restarts and
// leaves links behind, so every backup of a used client contains some.
func TestProviderMSPBackupRestoresMigratedClientData(t *testing.T) {
	t.Parallel()

	cfg, _ := createProviderMSPBackupArchiveForRestoreTest(t)
	tenantDir := filepath.Join(cfg.TenantsDir(), "t-ACTIVE001")
	if err := os.WriteFile(filepath.Join(tenantDir, "nodes.enc"), []byte("nodes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.RunMigrationIfNeeded(tenantDir); err != nil {
		t.Fatalf("RunMigrationIfNeeded: %v", err)
	}

	ctx := context.Background()
	archivePath := filepath.Join(t.TempDir(), "backup.tar.gz")
	created, err := CreateProviderMSPBackup(ctx, cfg, archivePath)
	if err != nil {
		t.Fatalf("CreateProviderMSPBackup: %v", err)
	}
	if _, err := VerifyProviderMSPBackup(ctx, archivePath); err != nil {
		t.Fatalf("VerifyProviderMSPBackup: %v", err)
	}
	restored, err := RestoreProviderMSPBackup(ctx, ProviderMSPBackupRestoreOptions{
		ArchivePath:       archivePath,
		TargetDataDir:     cfg.DataDir,
		LicenseOutputPath: filepath.Join(t.TempDir(), "license.jwt"),
		ReplaceExisting:   true,
	})
	if err != nil {
		t.Fatalf("RestoreProviderMSPBackup: %v", err)
	}
	if restored.TenantEntriesRestored != created.TenantEntries {
		t.Fatalf("restored %d tenant entries, want %d", restored.TenantEntriesRestored, created.TenantEntries)
	}
	link := filepath.Join(tenantDir, "nodes.enc")
	if target, err := os.Readlink(link); err != nil || target != filepath.Join("orgs", "default", "nodes.enc") {
		t.Fatalf("restored link target = %q, err = %v", target, err)
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "nodes" {
		t.Fatalf("restored nodes.enc = %q, err = %v", got, err)
	}
}

// Verify and restore must agree, and a replace must not delete live state for
// an archive that cannot be extracted.
func TestProviderMSPBackupRejectsUnsafeEntriesBeforeReplacing(t *testing.T) {
	t.Parallel()

	const tenant = "tenants/t-ACTIVE001"
	link := func(name, target string) *tar.Header {
		return &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0o777}
	}
	cases := map[string][]*tar.Header{
		"absolute link":              {link(tenant+"/x", "/etc/passwd")},
		"link to another client":     {link(tenant+"/x", "../t-OTHER/nodes.enc")},
		"link out of the data dir":   {link(tenant+"/x", "../../../etc/passwd")},
		"client directory as a link": {link("tenants/t-OTHER", "t-ACTIVE001")},
		"control-plane link":         {link("control-plane/x", "tenants.db")},
		"file below a link":          {link(tenant+"/x", "orgs"), {Name: tenant + "/x/file", Typeflag: tar.TypeReg, Mode: 0o600}},
		"link chain that climbs out": {link(tenant+"/a/b", ".."), link(tenant+"/a/c", "b/../../t-OTHER")},
		"link placed through a link": {link(tenant+"/a/b/c", "../.."), link(tenant+"/a/b/c/d", "../../../t-OTHER")},
		"hard link":                  {{Name: tenant + "/x", Typeflag: tar.TypeLink, Linkname: "control-plane/tenants.db"}},
		"device":                     {{Name: tenant + "/x", Typeflag: tar.TypeChar}},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cfg, archivePath := createProviderMSPBackupArchiveForRestoreTest(t)
			hostile := filepath.Join(t.TempDir(), "hostile.tar.gz")
			appendProviderMSPBackupEntries(t, archivePath, hostile, extra)

			if _, err := VerifyProviderMSPBackup(context.Background(), hostile); err == nil {
				t.Error("verify accepted an archive that cannot be restored")
			}
			_, err := RestoreProviderMSPBackup(context.Background(), ProviderMSPBackupRestoreOptions{
				ArchivePath:       hostile,
				TargetDataDir:     cfg.DataDir,
				LicenseOutputPath: filepath.Join(t.TempDir(), "license.jwt"),
				ReplaceExisting:   true,
			})
			if err == nil || !strings.Contains(err.Error(), "backup restore") {
				t.Errorf("restore error = %v", err)
			}
			if _, err := os.Stat(filepath.Join(cfg.TenantsDir(), "t-ACTIVE001", "runtime.json")); err != nil {
				t.Errorf("live client data was removed: %v", err)
			}

			// Extraction reads the archive again, so it has to hold on its own.
			target := t.TempDir()
			if err := extractProviderMSPBackupArchive(context.Background(), hostile, target, filepath.Join(target, "license.jwt"), &ProviderMSPBackupRestoreResult{}); err == nil {
				t.Error("extraction accepted an unsafe entry")
			}
		})
	}
}

// appendProviderMSPBackupEntries copies a backup archive and adds entries.
func appendProviderMSPBackupEntries(t *testing.T, sourcePath, destPath string, extra []*tar.Header) {
	t.Helper()
	source, err := os.Open(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	gzr, err := gzip.NewReader(source)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := os.Create(destPath)
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Close()
	gzw := gzip.NewWriter(dest)
	tw := tar.NewWriter(gzw)
	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(tw, tr); err != nil {
			t.Fatal(err)
		}
	}
	for _, header := range extra {
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
}
