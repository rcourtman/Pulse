package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestTurnOffSavedAutoUpdates(t *testing.T) {
	for name, saved := range map[string]string{
		"on":            `{"autoUpdateEnabled":true,"updateChannel":"stable","theme":"dark"}`,
		"already off":   `{"autoUpdateEnabled":false,"updateChannel":"stable","theme":"dark"}`,
		"nothing saved": "",
		"unreadable":    `{"autoUpdateEnabled":tr`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "system.json")
			if saved != "" {
				if err := os.WriteFile(file, []byte(saved), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			persistence := config.NewConfigPersistence(dir)
			turnOffSavedAutoUpdates(persistence)
			if name == "already off" || name == "unreadable" {
				if got, err := os.ReadFile(file); err != nil || string(got) != saved {
					t.Fatalf("file changed to %q (%v)", got, err)
				}
				return
			}
			got, err := persistence.LoadSystemSettings()
			if err != nil || got == nil || got.AutoUpdateEnabled {
				t.Fatalf("automatic updates are not saved as off: %+v (%v)", got, err)
			}
			if saved != "" && got.Theme != "dark" {
				t.Fatalf("lost the saved theme: %q", got.Theme)
			}
		})
	}
}
