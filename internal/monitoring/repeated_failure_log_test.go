package monitoring

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type fullDiskFileSystem struct {
	config.FileSystem
	attempts *int
}

// The real error names a new temporary file each time.
func (f fullDiskFileSystem) CreateTemp(string, string) (config.TemporaryFile, error) {
	*f.attempts++
	return nil, fmt.Errorf("write .alerts.json.%d.tmp: no space left on device", *f.attempts)
}

// Every poll plans the migration again until alerts.json can be written.
func TestFailedAlertIdentityMigrationIsLoggedOnce(t *testing.T) {
	dir := t.TempDir()
	attempts := 0
	persistence := config.NewConfigPersistence(dir)
	require.NoError(t, persistence.EnsureConfigDir())
	persistence.SetFileSystem(fullDiskFileSystem{persistence.FileSystemForTest(), &attempts})
	manager := alerts.NewManagerWithDataDir(dir)
	t.Cleanup(manager.Stop)
	m := &Monitor{alertManager: manager, configPersist: persistence}

	var logs syncTestLogBuffer
	restore := setPackageTestLogOutput(t, &logs, zerolog.ErrorLevel)
	for range 3 {
		m.migrateAlertIdentities(nil)
	}
	restore()
	require.Equal(t, 3, attempts, "each poll still tries to save")
	require.Equal(t, 1, strings.Count(logs.String(), "failed to persist planned alert identity migration"), logs.String())
}
