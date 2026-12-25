package monitoring

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

type hiddenBackupsPVEClient struct {
	*pveReconciliationClient
	allowed bool
	asked   []string
}

func (c *hiddenBackupsPVEClient) CanListBackups(_ context.Context, storage string) (bool, error) {
	c.asked = append(c.asked, storage)
	return c.allowed, nil
}

// PVE answers a content listing with HTTP 200 and leaves out backups the login
// may not see (#4988). That must not count as proof that they are gone.
func TestPVEBackupsHiddenFromLoginAreNotReportedMissing(t *testing.T) {
	for name, tc := range map[string]struct {
		allowed   bool
		directPBS bool
		reason    recovery.ProtectionReason
		points    int
		warned    bool
		named     bool
	}{
		"readable and empty":      {allowed: true, reason: recovery.ProtectionReasonNoHistory},
		"hidden":                  {reason: recovery.ProtectionReasonHistoryUnreadable, points: 2, warned: true, named: true},
		"hidden beside a PBS one": {directPBS: true, reason: recovery.ProtectionReasonHistoryUnreadable, points: 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPVEReconciliationFixture(t)
			client := &hiddenBackupsPVEClient{pveReconciliationClient: f.client, allowed: true}
			poll := func() {
				f.m.pollStorageBackupsWithNodes(context.Background(), "cluster", client, f.nodes, f.online)
				f.wait(t)
			}
			poll()
			if len(f.points(t)) != 2 || len(client.asked) != 0 {
				t.Fatalf("first poll: %d points, asked %v", len(f.points(t)), client.asked)
			}

			f.client.emptyAll, client.allowed = true, tc.allowed
			f.m.recordPVEBackupAccessWarning(context.Background(), "cluster", "/nodes", fmt.Errorf("401 expired"))
			if tc.directPBS {
				f.m.config = &config.Config{PBSInstances: []config.PBSInstance{{Name: "pbs"}}}
			}
			poll()
			if got := len(f.points(t)); got != tc.points {
				t.Errorf("stored backups = %d, want %d", got, tc.points)
			}
			warning := f.m.backupPermissionWarnings["cluster"]
			if (warning != "") != tc.warned || tc.warned && !strings.Contains(warning, "does not mean there are none") {
				t.Errorf("warning = %q, want one: %v", warning, tc.warned)
			}
			for _, posture := range f.postures(t) {
				if posture.Reason != tc.reason {
					t.Errorf("%s: reason %s (%s), want %s", posture.SubjectResourceID, posture.Reason, posture.Explanation, tc.reason)
				}
				for _, provider := range posture.ProviderStates {
					if named := len(provider.UnreadScopes) > 0; named != tc.named {
						t.Errorf("unread storages named = %v, want %v", provider.UnreadScopes, tc.named)
					}
				}
			}
			if len(client.asked) != 2 {
				t.Errorf("rights checked for %v, want each empty storage once", client.asked)
			}
		})
	}
}

func TestPVEBackupRightsCheckFailureIsNotAPermissionProblem(t *testing.T) {
	client := &failingRightsPVEClient{err: errors.New(`Get "https://pve:8006/api2/json/access/permissions?path=x": connection refused`)}
	err := pveBackupsHidden(context.Background(), client, "local")
	if err == nil || isPVEBackupPermissionError(err) {
		t.Fatalf("error = %v, want a failure that does not read as a refusal", err)
	}
}

type failingRightsPVEClient struct {
	PVEClientInterface
	err error
}

func (c *failingRightsPVEClient) CanListBackups(context.Context, string) (bool, error) {
	return false, c.err
}
