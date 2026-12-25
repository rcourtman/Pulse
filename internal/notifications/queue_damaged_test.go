package notifications

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestDamagedQueueIsSetAsideAndDeliveryContinues(t *testing.T) {
	t.Parallel()
	for name, damage := range map[string]struct{ from, to int }{
		"header":     {0, 200},
		"inside":     {4096, 1 << 30},
		"whole file": {0, 1 << 30},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			q, err := NewNotificationQueue(dir)
			require.NoError(t, err)
			for i := range 50 {
				require.NoError(t, q.Enqueue(&QueuedNotification{Type: "webhook", Config: []byte(`{}`), CreatedAt: time.Now().Add(time.Duration(i)),
					Alerts: []*alerts.Alert{{ID: "a", Message: strings.Repeat("x", 500)}}}))
			}
			require.NoError(t, q.Stop())
			path := filepath.Join(dir, notificationQueueFileName)
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			_, _ = rand.Read(raw[damage.from:min(damage.to, len(raw))])
			require.NoError(t, os.WriteFile(path, raw, 0o600))

			q, err = NewNotificationQueue(dir)
			require.NoError(t, err)
			require.NoError(t, q.Enqueue(&QueuedNotification{Type: "webhook", Config: []byte(`{}`), Alerts: []*alerts.Alert{{ID: "b"}}}))
			require.NoError(t, q.Stop())

			kept, err := filepath.Glob(path + ".damaged-*")
			require.NoError(t, err)
			require.NotEmpty(t, kept)
			saved, err := os.ReadFile(kept[0])
			require.NoError(t, err)
			require.Equal(t, raw, saved, "the damaged file must stay as it was")
			info, err := os.Stat(kept[0])
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it holds passwords")

			q, err = NewNotificationQueue(dir)
			require.NoError(t, err)
			require.NoError(t, q.Stop())
			again, err := filepath.Glob(path + ".damaged-*")
			require.NoError(t, err)
			require.Equal(t, kept, again, "a sound queue was set aside")
		})
	}
}

// Only damage may cost the saved queue. Anything that can pass must not.
func TestQueueThatCannotBeOpenedIsNotSetAside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, notificationQueueFileName)
	require.NoError(t, os.Mkdir(path, 0o700))
	_, err := NewNotificationQueue(dir)
	require.Error(t, err)
	kept, err := filepath.Glob(path + ".damaged-*")
	require.NoError(t, err)
	require.Empty(t, kept)
}
