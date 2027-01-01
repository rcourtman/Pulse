package monitoring

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Monitoring stays off while one of these files is damaged, so the log has to
// name the file and say how to get going again.
func TestUnreadableAgentRecordNamesTheFile(t *testing.T) {
	for _, name := range []string{"host_continuity.json", "docker_report_order.json"} {
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, nil, 0o600))

		var logs syncTestLogBuffer
		restore := setPackageTestLogOutput(t, &logs, zerolog.ErrorLevel)
		_, err := New(&config.Config{DataPath: dir, ConfigPath: dir})
		first := logs.String()
		// Every request tries again while monitoring has not started.
		_, _ = New(&config.Config{DataPath: dir, ConfigPath: dir})
		restore()

		require.Error(t, err)
		require.Contains(t, logs.String(), path)
		require.Contains(t, logs.String(), "Nothing is being monitored")
		require.Equal(t, first, logs.String(), "the same problem was logged again")
	}
}
