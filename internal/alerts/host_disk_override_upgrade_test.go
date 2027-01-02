package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// v4 and v5 stored per-filesystem overrides under "host:<id>/disk:<label>".
func TestUpdateConfigRehomesV5HostDiskOverrides(t *testing.T) {
	m := newTestManager(t)
	config := m.GetConfig()
	saved := map[string]ThresholdConfig{
		"host:nas/disk:mnt-media":  {Disabled: true},
		"host:nas/disk:mnt-photos": {Disk: &HysteresisThreshold{Trigger: 60, Clear: 55}},
		"host:nas/disk:mnt-vault":  {Disk: &HysteresisThreshold{Trigger: 61, Clear: 56}},
		"agent:nas/disk:mnt-vault": {Disk: &HysteresisThreshold{Trigger: 97, Clear: 92}},
		"host:left-alone":          {Disabled: true},
	}
	config.Overrides = saved
	m.UpdateConfig(config)

	got := m.GetConfig().Overrides
	if len(got) != 4 {
		t.Fatalf("overrides = %v", got)
	}
	if _, ok := got["host:left-alone"]; !ok {
		t.Fatal("an override that is not a filesystem's was moved")
	}
	if _, ok := saved["host:nas/disk:mnt-media"]; !ok {
		t.Fatal("the caller's override map was changed")
	}

	host := models.Host{ID: "nas"}
	threshold := func(mountpoint string) (*HysteresisThreshold, bool) {
		id, _ := hostDiskResourceID(host, models.Disk{Mountpoint: mountpoint})
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.hostDiskUsageThresholdNoLock(id, "", &HysteresisThreshold{Trigger: 90, Clear: 85}, false)
	}
	if _, disabled := threshold("/mnt/media"); !disabled {
		t.Error("the mute on /mnt/media no longer applies")
	}
	if photos, _ := threshold("/mnt/photos"); photos == nil || photos.Trigger != 60 {
		t.Errorf("/mnt/photos threshold = %+v, want 60", photos)
	}
	if vault, _ := threshold("/mnt/vault"); vault == nil || vault.Trigger != 97 {
		t.Errorf("/mnt/vault threshold = %+v, want the current key's 97", vault)
	}
}

// Applying the configuration again changes nothing, and a limit chosen in v6
// afterwards is not replaced by the one from before the upgrade.
func TestUpdateConfigRehomesV5HostDiskOverridesOnce(t *testing.T) {
	m := newTestManager(t)
	config := m.GetConfig()
	config.Overrides = map[string]ThresholdConfig{
		"host:nas/disk:mnt-photos": {Disk: &HysteresisThreshold{Trigger: 60, Clear: 55}},
	}
	m.UpdateConfig(config)
	for range 2 {
		m.UpdateConfig(m.GetConfig())
		got := m.GetConfig().Overrides
		if len(got) != 1 || got["agent:nas/disk:mnt-photos"].Disk == nil || got["agent:nas/disk:mnt-photos"].Disk.Trigger != 60 {
			t.Fatalf("overrides = %v, want the moved 60%% limit only", got)
		}
	}

	config = m.GetConfig()
	config.Overrides = map[string]ThresholdConfig{
		"host:nas/disk:mnt-photos":  {Disk: &HysteresisThreshold{Trigger: 60, Clear: 55}},
		"agent:nas/disk:mnt-photos": {Disk: &HysteresisThreshold{Trigger: 80, Clear: 75}},
	}
	m.UpdateConfig(config)
	got := m.GetConfig().Overrides
	if len(got) != 1 || got["agent:nas/disk:mnt-photos"].Disk.Trigger != 80 {
		t.Fatalf("overrides = %v, want the limit chosen in v6", got)
	}
}
