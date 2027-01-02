package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestCoverageFreshnessWindowsFollowGuestStaleHours(t *testing.T) {
	t.Parallel()
	backup := func(fresh, stale int) ThresholdConfig {
		return ThresholdConfig{Backup: &BackupAlertConfig{Enabled: true, FreshHours: fresh, StaleHours: stale}}
	}
	windows := CoverageFreshnessWindows(AlertConfig{
		BackupDefaults: BackupAlertConfig{FreshHours: 24, StaleHours: 72},
		Overrides: map[string]ThresholdConfig{
			"guest:a:100": backup(192, 216),
			"a:pve1:100":  backup(24, 48), // left behind by an older version
			"guest:a:101": backup(192, 0),
			"guest:a:102": backup(0, 30),
			"guest:a:103": backup(24, 72), // a frozen copy of the global hours
			"guest:a:104": backup(36, 0),
			"guest:a:105": {Backup: &BackupAlertConfig{Enabled: true, WarningDays: 9}},
			"guest:a:106": backup(1<<40, 0),
			"vm-direct":   backup(192, 240),
		},
	})
	for vmid, want := range map[int]time.Duration{
		100: 216 * time.Hour, 101: 192 * time.Hour, 102: 30 * time.Hour,
		103: 0, 104: 0, 105: 0, 106: maxCoverageFreshnessHours * time.Hour,
	} {
		for _, kind := range []unifiedresources.ResourceType{unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
			if got := windows[unifiedresources.ProxmoxGuestCanonicalID(kind, "a", vmid)]; got != want {
				t.Errorf("%s %d window = %s, want %s", kind, vmid, got, want)
			}
		}
	}
	if got := windows[unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "b", 100)]; got != 0 {
		t.Errorf("the same VMID on another cluster got a window of %s", got)
	}
	if got := windows["vm-direct"]; got != 240*time.Hour {
		t.Errorf("resource ID key window = %s", got)
	}
}
