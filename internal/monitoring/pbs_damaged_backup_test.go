package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/stretchr/testify/require"
)

// pollPBSSnapshotsPosture runs one ordinary poll against a PBS server that lists
// rows as guest 100's snapshots and tasks as its running tasks, by worker type.
func pollPBSSnapshotsPosture(t *testing.T, f *pbsPosturePollFixture, rows []map[string]any, tasks map[string][]map[string]any) recovery.ProtectionPosture {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := []map[string]any{}
		switch {
		case strings.HasSuffix(r.URL.Path, "/groups"):
			data = append(data, map[string]any{"backup-type": "vm", "backup-id": "100", "last-backup": f.backupAt, "backup-count": len(rows), "files": []string{"index.json.blob"}, "owner": "fixture@pbs"})
		case strings.HasSuffix(r.URL.Path, "/snapshots"):
			data = rows
		case strings.HasSuffix(r.URL.Path, "/tasks"):
			// PBS lists every running task whose type contains the filter.
			for workerType, matches := range tasks {
				if strings.Contains(workerType, r.URL.Query().Get("typefilter")) {
					data = append(data, matches...)
				}
			}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(server.Close)
	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture-only"})
	require.NoError(t, err)
	f.m.pollPBSBackups(context.Background(), "pbs-main", client, []models.PBSDatastore{{Name: "archive"}}, nil)
	f.wait(t)
	postures := f.postures(t)
	require.Len(t, postures, 1)
	return postures[0]
}

func readablePBSSnapshot(at int64, verifyState string) map[string]any {
	row := map[string]any{
		"backup-type": "vm", "backup-id": "100", "backup-time": at, "owner": "fixture@pbs", "protected": false, "size": 1500,
		"files": []map[string]any{
			{"filename": "drive-scsi0.img.fidx", "crypt-mode": "none", "size": 1024},
			{"filename": "index.json.blob", "crypt-mode": "none", "size": 476},
		},
	}
	if verifyState != "" {
		row["verification"] = map[string]any{"state": verifyState, "upid": "UPID:pbs:00000001:00000002:00000003:69000000:verificationjob:archive:fixture@pbs:"}
	}
	return row
}

// PBS lists a snapshot whose manifest it cannot load with bare file names and no
// size. The manifest's own size is always in the total of a readable one.
func TestPBSUnreadableManifestIsNotABackup(t *testing.T) {
	f := newPBSPosturePollFixture(t, 1)
	optOut := false
	config.Mu.Lock()
	f.m.config = &config.Config{PBSInstances: []config.PBSInstance{{Name: "pbs-main", VerificationExpected: &optOut}}}
	config.Mu.Unlock()
	posture := pollPBSSnapshotsPosture(t, f, []map[string]any{{
		"backup-type": "vm", "backup-id": "100", "backup-time": f.backupAt, "owner": "fixture@pbs", "protected": false,
		"files": []map[string]any{{"filename": "drive-scsi0.img.fidx"}, {"filename": "index.json.blob"}},
	}}, nil)
	require.NotEqual(t, recovery.ProtectionStateProtected, posture.State, "explanation: %s", posture.Explanation)
	require.Nil(t, posture.LastSuccessfulPointAt)
}

// PBS records state "failed" after finding missing or corrupt chunks, and does
// not build its next backup on that snapshot.
func TestPBSFailedVerificationIsNotAGoodBackup(t *testing.T) {
	for _, tc := range []struct {
		name     string
		expected bool
		older    time.Duration
		want     recovery.ProtectionState
	}{
		{"only backup, verification not expected", false, 0, recovery.ProtectionStateAttention},
		{"older verified backup is stale", true, 10 * 24 * time.Hour, recovery.ProtectionStateAttention},
		{"older verified backup is recent", true, time.Hour, recovery.ProtectionStateProtected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPBSPosturePollFixture(t, 1)
			config.Mu.Lock()
			f.m.config = &config.Config{PBSInstances: []config.PBSInstance{{Name: "pbs-main", VerificationExpected: &tc.expected}}}
			config.Mu.Unlock()
			rows := []map[string]any{readablePBSSnapshot(f.backupAt, "failed")}
			if tc.older > 0 {
				rows = append(rows, readablePBSSnapshot(f.backupAt-int64(tc.older.Seconds()), "ok"))
			}
			posture := pollPBSSnapshotsPosture(t, f, rows, nil)
			require.Equal(t, tc.want, posture.State, "explanation: %s", posture.Explanation)
			if tc.older > 0 {
				require.NotNil(t, posture.LastSuccessfulPointAt)
				require.Equal(t, f.backupAt-int64(tc.older.Seconds()), posture.LastSuccessfulPointAt.Unix())
			}
		})
	}
}
