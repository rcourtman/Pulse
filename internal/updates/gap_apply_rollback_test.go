package updates

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	gapOldServer = "#!/bin/sh\necho Pulse v6.0.4\n"
	gapNewServer = "#!/bin/sh\necho Pulse v6.0.5\n"
)

// gapInstall is an installed Pulse 6.0.4 with a release server that offers
// 6.0.5. Tests change what the server hands out to simulate a bad download.
type gapInstall struct {
	t          *testing.T
	manager    *Manager
	installDir string
	dataDir    string
	historyDir string
	server     string // installed server binary
	request    ApplyUpdateRequest

	archive   []byte
	sums      string
	signature string
	// beforeArchive runs while the archive is being requested.
	beforeArchive func()
	// workDir is where the update was downloaded to, seen by the verifier.
	workDir string
}

func gapArchive(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, header := range headers {
		body := header.PAXRecords["PULSE.body"]
		header.PAXRecords = nil
		header.Mode = 0o755
		header.Size = int64(len(body))
		if err := tw.WriteHeader(&header); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return buf.Bytes()
}

func gapFile(name, body string) tar.Header {
	return tar.Header{Name: name, Typeflag: tar.TypeReg, PAXRecords: map[string]string{"PULSE.body": body}}
}

func gapSignature(archive []byte) string {
	sum := sha256.Sum256(archive)
	return "signed " + hex.EncodeToString(sum[:])
}

const gapAssetName = "pulse-v6.0.5-linux-amd64.tar.gz"

// publish makes archive the release, with a matching checksum and signature.
func (g *gapInstall) publish(archive []byte) {
	sum := sha256.Sum256(archive)
	g.archive = archive
	g.sums = strings.Repeat("0", 64) + "  other-" + gapAssetName + "\n" +
		hex.EncodeToString(sum[:]) + "  " + gapAssetName + "\n"
	g.signature = gapSignature(archive)
}

func newGapInstall(t *testing.T) *gapInstall {
	t.Helper()
	if isPreV4Installation() {
		t.Skip("this machine has a pre-v4 Pulse in /opt/pulse")
	}
	// Installing ends with a chown of /opt/pulse, which must not reach a real
	// one. No other command is needed, so nothing else is on the PATH.
	tools := t.TempDir()
	writeTestFile(t, filepath.Join(tools, "chown"), "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(tools, "chown"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools)

	g := &gapInstall{t: t, installDir: t.TempDir(), dataDir: t.TempDir(), historyDir: t.TempDir()}
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	t.Setenv("PULSE_INSTALL_DIR", g.installDir)
	t.Setenv("PULSE_DATA_DIR", g.dataDir)
	t.Setenv("PULSE_METRICS_DB_PATH", "")
	t.Chdir(t.TempDir())
	buildVersion := BuildVersion
	BuildVersion = "6.0.4"
	t.Cleanup(func() { BuildVersion = buildVersion })

	g.server = filepath.Join(g.installDir, "bin", "pulse")
	writeTestFile(t, g.server, gapOldServer)
	writeTestFile(t, filepath.Join(g.installDir, "config", "nested", "nodes.enc"), "old config")
	writeTestFile(t, filepath.Join(g.installDir, ".env"), "OLD=1\n")
	for _, secret := range []string{".env", "config/nested/nodes.enc"} {
		if err := os.Chmod(filepath.Join(g.installDir, secret), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Anything signed for exactly this archive passes, as with the real key.
	previous := verifyReleaseSignatureFunc
	verifyReleaseSignatureFunc = func(_ context.Context, target, signature string) error {
		g.workDir = filepath.Dir(target)
		archive, archiveErr := os.ReadFile(target)
		sig, sigErr := os.ReadFile(signature)
		if err := errors.Join(archiveErr, sigErr); err != nil {
			return err
		}
		if string(sig) != gapSignature(archive) {
			return errors.New("signature does not match")
		}
		return nil
	}
	t.Cleanup(func() { verifyReleaseSignatureFunc = previous })

	g.publish(gapArchive(t, gapFile("pulse", gapNewServer)))
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := ""
		switch filepath.Base(r.URL.Path) {
		case gapAssetName:
			if g.beforeArchive != nil {
				g.beforeArchive()
			}
			body = string(g.archive)
		case gapAssetName + ".sshsig":
			body = g.signature
		case "SHA256SUMS":
			body = g.sums
		}
		if body == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(releases.Close)
	t.Setenv("PULSE_UPDATE_SERVER", releases.URL)
	g.request = ApplyUpdateRequest{
		Channel:     "stable",
		DownloadURL: releases.URL + "/releases/download/v6.0.5/" + gapAssetName,
	}

	history, err := NewUpdateHistory(g.historyDir)
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	g.manager = &Manager{
		history:            history,
		serverBinaryPathFn: func() (string, error) { return g.server, nil },
		installLockDirFn:   func() string { return g.installDir },
	}
	return g
}

// savedHistory reads the history as Pulse would after a restart, newest first.
func (g *gapInstall) savedHistory() []UpdateHistoryEntry {
	g.t.Helper()
	history, err := NewUpdateHistory(g.historyDir)
	if err != nil {
		g.t.Fatalf("reload history: %v", err)
	}
	return history.ListEntries(HistoryFilter{})
}

func (g *gapInstall) backups() []string {
	g.t.Helper()
	found, err := filepath.Glob(filepath.Join(g.dataDir, "backup-*"))
	if err != nil {
		g.t.Fatal(err)
	}
	return found
}

func (g *gapInstall) requireOldInstall() {
	g.t.Helper()
	for path, want := range map[string]string{
		g.server: gapOldServer,
		filepath.Join(g.installDir, "config", "nested", "nodes.enc"): "old config",
		filepath.Join(g.installDir, ".env"):                          "OLD=1\n",
	} {
		if got := readTestFile(g.t, path); got != want {
			g.t.Errorf("%s = %q, want it unchanged (%q)", path, got, want)
		}
	}
}

func (g *gapInstall) mustApply() {
	g.t.Helper()
	if err := g.manager.ApplyUpdate(context.Background(), g.request); err != nil {
		g.t.Fatalf("ApplyUpdate: %v", err)
	}
	if got := readTestFile(g.t, g.server); got != gapNewServer {
		g.t.Fatalf("installed server = %q, want the new release", got)
	}
}

// The whole journey: an update installs the release and records it, and going
// back returns the server, settings and secrets with their private permissions.
func TestUpdateThenRollbackReturnsServerAndSettings(t *testing.T) {
	g := newGapInstall(t)
	g.request.InitiatedBy = InitiatedByAuto
	g.mustApply()

	saved := g.savedHistory()
	if len(saved) != 1 {
		t.Fatalf("history = %+v, want one entry", saved)
	}
	update := saved[0]
	if update.Action != "update" || update.Status != StatusSuccess || update.Error != nil ||
		update.VersionFrom != "6.0.4" || strings.TrimPrefix(update.VersionTo, "v") != "6.0.5" ||
		update.InitiatedBy != InitiatedByAuto || update.DownloadBytes != int64(len(g.archive)) {
		t.Fatalf("saved update = %+v", update)
	}
	if _, err := os.Stat(g.workDir); !os.IsNotExist(err) {
		t.Errorf("download directory %s was left behind, stat err: %v", g.workDir, err)
	}

	// The new version runs and changes its settings.
	BuildVersion = "6.0.5"
	writeTestFile(t, filepath.Join(g.installDir, "config", "nested", "nodes.enc"), "new config")
	writeTestFile(t, filepath.Join(g.installDir, "config", "added-by-new"), "x")
	writeTestFile(t, filepath.Join(g.installDir, ".env"), "NEW=1\n")

	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err != nil {
		t.Fatalf("RollbackToBackup: %v", err)
	}
	g.requireOldInstall()
	if _, err := os.Stat(filepath.Join(g.installDir, "config", "added-by-new")); !os.IsNotExist(err) {
		t.Errorf("a file of the newer version stayed, stat err: %v", err)
	}
	for path, want := range map[string]os.FileMode{
		g.server: 0o755,
		filepath.Join(g.installDir, "config", "nested", "nodes.enc"): 0o600,
		filepath.Join(g.installDir, ".env"):                          0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %v after rollback, want %v", path, got, want)
		}
	}

	saved = g.savedHistory()
	if len(saved) != 2 || saved[1].Status != StatusRolledBack {
		t.Fatalf("history after rollback = %+v", saved)
	}
	if got := saved[0]; got.Action != "rollback" || got.Status != StatusSuccess ||
		got.VersionFrom != "6.0.5" || got.VersionTo != "6.0.4" {
		t.Fatalf("saved rollback = %+v", got)
	}
}

// A tampered, damaged or wrong download must leave the running install alone,
// say so in the history, and not block the next attempt.
func TestApplyUpdateRefusesBadDownloadBeforeChangingAnything(t *testing.T) {
	for name, spoil := range map[string]func(g *gapInstall){
		"checksum of another file": func(g *gapInstall) {
			g.sums = strings.Repeat("a", 64) + "  " + gapAssetName + "\n"
		},
		"archive not in checksum list": func(g *gapInstall) {
			g.sums = strings.ReplaceAll(g.sums, "  "+gapAssetName, "  renamed.tar.gz")
		},
		"no checksum list": func(g *gapInstall) { g.sums = "" },
		"signature of another archive": func(g *gapInstall) {
			g.signature = gapSignature([]byte("another archive"))
		},
		"no signature": func(g *gapInstall) { g.signature = "" },
		"not an archive": func(g *gapInstall) {
			g.publish([]byte("<html>sign in to the network</html>"))
		},
		"archive cut short": func(g *gapInstall) { g.publish(g.archive[:len(g.archive)/2]) },
		"archive writes outside its directory": func(g *gapInstall) {
			g.publish(gapArchive(t, gapFile("pulse", gapNewServer), gapFile("../../evil", "x")))
		},
		"server of another version": func(g *gapInstall) {
			g.publish(gapArchive(t, gapFile("pulse", "#!/bin/sh\necho Pulse v6.0.6\n")))
		},
		"server that does not start": func(g *gapInstall) {
			g.publish(gapArchive(t, gapFile("pulse", "#!/bin/sh\necho Pulse v6.0.5\nexit 1\n")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGapInstall(t)
			spoil(g)
			err := g.manager.ApplyUpdate(context.Background(), g.request)
			if err == nil {
				t.Fatal("the update was installed")
			}
			g.requireOldInstall()
			if left := g.backups(); len(left) != 0 {
				t.Errorf("refused update left backups %v", left)
			}
			if left, _ := os.ReadDir(g.dataDir); len(left) != 0 {
				t.Errorf("refused update left files in the data directory: %v", left)
			}
			if g.workDir != "" {
				if _, err := os.Stat(g.workDir); !os.IsNotExist(err) {
					t.Errorf("refused update left its download in %s, stat err: %v", g.workDir, err)
				}
			}
			saved := g.savedHistory()
			if len(saved) != 1 || saved[0].Status != StatusFailed || saved[0].Error == nil ||
				saved[0].Error.Message != err.Error() || saved[0].BackupPath != "" {
				t.Errorf("history = %+v, want one failed update with the reason %q", saved, err)
			}
			if got := g.manager.GetStatus().Status; got != "error" {
				t.Errorf("status = %q, want error", got)
			}

			g.publish(gapArchive(t, gapFile("pulse", gapNewServer)))
			g.mustApply()
		})
	}
}

// Without a working ssh-keygen the release signature cannot be checked, so the
// update has to stop instead of installing an unverified server.
func TestApplyUpdateStopsWhenSignatureCannotBeChecked(t *testing.T) {
	for name, tool := range map[string]string{
		"ssh-keygen missing":  "",
		"ssh-keygen rejects":  "#!/bin/sh\nexit 255\n",
		"ssh-keygen approves": "#!/bin/sh\nexit 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			g := newGapInstall(t)
			verifyReleaseSignatureFunc = verifyReleaseSignatureExec // restored by newGapInstall
			if tool != "" {
				path := filepath.Join(os.Getenv("PATH"), "ssh-keygen")
				writeTestFile(t, path, tool)
				if err := os.Chmod(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if name == "ssh-keygen approves" {
				g.mustApply()
				return
			}
			if err := g.manager.ApplyUpdate(context.Background(), g.request); err == nil {
				t.Fatal("installed a release whose signature was not verified")
			}
			g.requireOldInstall()
		})
	}
}

// A link inside an archive must not let a later entry write elsewhere on disk.
func TestExtractTarballDoesNotFollowLinksOutOfTheArchive(t *testing.T) {
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim")
	writeTestFile(t, victim, "original")
	for name, headers := range map[string][]tar.Header{
		"symlinked directory": {{Name: "lib", Typeflag: tar.TypeSymlink, Linkname: outside}, gapFile("lib/victim", "evil")},
		"symlinked file":      {{Name: "lib", Typeflag: tar.TypeSymlink, Linkname: victim}, gapFile("lib", "evil")},
		"hard linked file":    {{Name: "lib", Typeflag: tar.TypeLink, Linkname: victim}, gapFile("lib", "evil")},
	} {
		t.Run(name, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "update.tar.gz")
			writeTestFile(t, archive, string(gapArchive(t, append([]tar.Header{gapFile("pulse", "server")}, headers...)...)))
			_ = (&Manager{}).extractTarball(archive, filepath.Join(t.TempDir(), "extracted"))
			if got := readTestFile(t, victim); got != "original" {
				t.Fatalf("archive changed a file outside its directory to %q", got)
			}
		})
	}
}

// The nightly timer and install.sh hold the installation lock while they
// replace files. Neither an update nor a rollback may write at the same time.
func TestUpdateAndRollbackWaitForAnotherInstaller(t *testing.T) {
	g := newGapInstall(t)
	unlock, err := acquireInstallDirLock(g.installDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.manager.ApplyUpdate(context.Background(), g.request); err == nil {
		t.Fatal("updated while another installer was at work")
	}
	g.requireOldInstall()
	if left := g.backups(); len(left) != 0 {
		t.Errorf("refused update left backups %v", left)
	}
	unlock()
	g.mustApply()

	update := g.savedHistory()[0]
	unlock, err = acquireInstallDirLock(g.installDir)
	if err != nil {
		t.Fatalf("the finished update still holds the lock: %v", err)
	}
	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err == nil {
		t.Fatal("rolled back while another installer was at work")
	}
	if got := readTestFile(t, g.server); got != gapNewServer {
		t.Fatalf("refused rollback changed the server to %q", got)
	}
	if got := g.savedHistory()[0]; got.Action != "update" || got.Status != StatusSuccess {
		t.Fatalf("refused rollback changed the history: %+v", got)
	}
	unlock()
	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err != nil {
		t.Fatalf("rollback after the other installer finished: %v", err)
	}
	g.requireOldInstall()
}

// A second click, or the scheduler, must not start another update or a
// rollback while one is still downloading.
func TestSecondUpdateIsRefusedWhileOneIsRunning(t *testing.T) {
	g := newGapInstall(t)
	backup := filepath.Join(g.dataDir, "backup-20260710-020202")
	writeTestFile(t, filepath.Join(backup, "pulse"), "#!/bin/sh\necho Pulse v6.0.3\n")
	earlier, err := g.manager.history.CreateEntry(context.Background(), UpdateHistoryEntry{
		Action: "update", Status: StatusSuccess, VersionFrom: "6.0.3", VersionTo: "6.0.4", BackupPath: backup,
	})
	if err != nil {
		t.Fatal(err)
	}

	var second, rollback error
	requests := 0
	g.beforeArchive = func() {
		if requests++; requests > 1 {
			return
		}
		second = g.manager.ApplyUpdate(context.Background(), g.request)
		rollback = g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: earlier})
	}
	g.mustApply()
	if second == nil {
		t.Error("a second update was started beside the first")
	}
	if rollback == nil {
		t.Error("a rollback was started beside the update")
	}
	if requests != 1 {
		t.Errorf("the archive was requested %d times, want once", requests)
	}
	if saved := g.savedHistory(); len(saved) != 2 || saved[0].Status != StatusSuccess {
		t.Errorf("history = %+v, want the earlier update and one successful new one", saved)
	}
}

// Withdrawing consent, or a release that changed since it was approved, stops
// the update after the download but before a backup or any replacement.
func TestApplyUpdateStopsWhenApprovalNoLongerHolds(t *testing.T) {
	g := newGapInstall(t)
	withdrawn := errors.New("automatic updates were turned off")
	checked := ""
	request := g.request
	request.PreApplyCheck = func(_ context.Context, version string) error {
		checked = version
		return withdrawn
	}
	if err := g.manager.ApplyUpdate(context.Background(), request); !errors.Is(err, withdrawn) {
		t.Fatalf("ApplyUpdate = %v, want the withdrawn approval", err)
	}
	if strings.TrimPrefix(checked, "v") != "6.0.5" {
		t.Errorf("approval was asked for version %q, want 6.0.5", checked)
	}
	request = g.request
	request.ExpectedVersion = "6.0.6"
	if err := g.manager.ApplyUpdate(context.Background(), request); err == nil {
		t.Fatal("installed a version other than the approved one")
	}
	g.requireOldInstall()
	if left := g.backups(); len(left) != 0 {
		t.Errorf("stopped updates left backups %v", left)
	}
	g.request.ExpectedVersion = "v6.0.5"
	g.mustApply()
}
