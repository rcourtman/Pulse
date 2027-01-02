package updates

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A rollback whose saved settings cannot be read back must leave the current
// version and all of its settings in place, and must not claim success.
func TestFailedRollbackKeepsCurrentVersionAndSettings(t *testing.T) {
	g := newGapInstall(t)
	writeTestFile(t, filepath.Join(g.installDir, "data", "state.json"), "old data")
	g.mustApply()
	update := g.savedHistory()[0]
	BuildVersion = "6.0.5"
	current := map[string]string{
		g.server: gapNewServer,
		filepath.Join(g.installDir, "data", "state.json"):            "new data",
		filepath.Join(g.installDir, "config", "nested", "nodes.enc"): "new config",
		filepath.Join(g.installDir, ".env"):                          "NEW=1\n",
	}
	for path, body := range current {
		if path != g.server {
			writeTestFile(t, path, body)
		}
	}
	// A socket cannot be copied, whoever runs the test.
	t.Chdir(filepath.Join(update.BackupPath, "config"))
	socket, err := net.Listen("unix", "broken")
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	rollbackErr := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID})
	_ = socket.Close()
	if rollbackErr == nil {
		t.Fatal("rollback succeeded although the saved settings could not be read")
	}
	for path, want := range current {
		if got := readTestFile(t, path); got != want {
			t.Errorf("%s = %q after a failed rollback, want %q", path, got, want)
		}
	}
	saved := g.savedHistory()
	if len(saved) != 2 || saved[0].Action != "rollback" || saved[0].Status != StatusFailed || saved[0].Error == nil {
		t.Errorf("history = %+v, want a failed rollback with its reason", saved)
	}
	if saved[len(saved)-1].Status != StatusSuccess {
		t.Errorf("the update is %q although it is still installed", saved[len(saved)-1].Status)
	}

	// The backup stays usable once the cause is gone.
	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err != nil {
		t.Fatalf("second rollback: %v", err)
	}
	g.requireOldInstall()
}

// The settings are put back before the server is. When a later step fails the
// newer server stays, so it must keep the newer settings as well.
func TestRollbackUndoesSettingsWhenALaterStepFails(t *testing.T) {
	g := newGapInstall(t)
	g.mustApply()
	update := g.savedHistory()[0]
	BuildVersion = "6.0.5"
	config := filepath.Join(g.installDir, "config")
	writeTestFile(t, filepath.Join(config, "nested", "nodes.enc"), "new config")
	writeTestFile(t, filepath.Join(config, "added-by-new"), "x")
	// A directory in the way stands in for a file that cannot be replaced.
	env := filepath.Join(g.installDir, ".env")
	if err := os.Remove(env); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(env, "keep"), "x")

	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err == nil {
		t.Fatal("rollback succeeded although .env could not be restored")
	}
	if got := readTestFile(t, g.server); got != gapNewServer {
		t.Fatalf("server = %q, want the newer one kept", got)
	}
	if got := readTestFile(t, filepath.Join(config, "nested", "nodes.enc")); got != "new config" {
		t.Errorf("settings = %q beside the newer server, want the newer ones", got)
	}
	if _, err := os.Stat(filepath.Join(config, "added-by-new")); err != nil {
		t.Errorf("a settings file of the running version was lost: %v", err)
	}

	if err := os.RemoveAll(env); err != nil {
		t.Fatal(err)
	}
	if err := g.manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: update.EventID}); err != nil {
		t.Fatalf("rollback once .env can be replaced: %v", err)
	}
	g.requireOldInstall()
	entries, err := os.ReadDir(g.installDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, "config") && name != "config" {
			t.Errorf("rollback left %s behind", name)
		}
	}
}
