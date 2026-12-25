package alerts

import (
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// IDs keep only letters and digits, so different names can share one alert. The
// one in trouble must win whatever the order of the report, and close with it.
func TestHostAlertsWithSharedIDsJudgeTheWorst(t *testing.T) {
	t.Parallel()
	filesystem := func(mount string, usage float64) models.Disk {
		if usage < 0 {
			return models.Disk{Mountpoint: mount, Device: "/dev/sdb"}
		}
		return models.Disk{Mountpoint: mount, Device: "/dev/sdb", Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage}
	}
	array := func(device string, failed int) models.HostRAIDArray {
		state := "clean"
		if failed > 0 {
			state = "degraded"
		}
		return models.HostRAIDArray{Device: device, Level: "raid1", State: state, RequiredDevices: 2, TotalDevices: 2, ActiveDevices: 2 - failed, WorkingDevices: 2 - failed, FailedDevices: failed}
	}
	sensor := func(id, status string) models.HostCustomSensorMetric {
		value := 5.0
		return models.HostCustomSensorMetric{ID: id, Name: id, Status: status, Value: &value}
	}
	for name, test := range map[string]struct {
		bad, good, unread func(*models.Host)
		wantName          string
	}{
		"filesystem": {
			bad:      func(h *models.Host) { h.Disks = []models.Disk{filesystem("/mnt/a-b", 95), filesystem("/mnt/a/b", 10)} },
			good:     func(h *models.Host) { h.Disks = []models.Disk{filesystem("/mnt/a-b", 50), filesystem("/mnt/a/b", 10)} },
			unread:   func(h *models.Host) { h.Disks = []models.Disk{filesystem("/mnt/a-b", -1), filesystem("/mnt/a/b", 10)} },
			wantName: "/mnt/a-b",
		},
		"filesystem without latin letters": {
			bad: func(h *models.Host) {
				h.Disks = []models.Disk{filesystem("/mnt/видео", 10), filesystem("/mnt/фото", 95)}
			},
			good: func(h *models.Host) {
				h.Disks = []models.Disk{filesystem("/mnt/видео", 10), filesystem("/mnt/фото", 50)}
			},
			wantName: "/mnt/фото",
		},
		"array": {
			bad: func(h *models.Host) {
				h.RAID = []models.HostRAIDArray{array("/dev/md/a-b", 1), array("/dev/md/a_b", 0)}
			},
			good: func(h *models.Host) {
				h.RAID = []models.HostRAIDArray{array("/dev/md/a-b", 0), array("/dev/md/a_b", 0)}
			},
			wantName: "/dev/md/a-b",
		},
		"custom sensor": {
			bad: func(h *models.Host) {
				h.Sensors.Custom = []models.HostCustomSensorMetric{sensor("ups.load", "critical"), sensor("ups_load", "ok")}
			},
			good: func(h *models.Host) {
				h.Sensors.Custom = []models.HostCustomSensorMetric{sensor("ups.load", "ok"), sensor("ups_load", "ok")}
			},
			wantName: "ups.load",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newTestManager(t)
			configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())
			report := func(fill func(*models.Host)) []Alert {
				host := models.Host{ID: "h1", Hostname: "h1", DisplayName: "h1", Status: "online", RAIDInventoryComplete: true}
				fill(&host)
				m.CheckHost(host)
				return m.GetActiveAlerts()
			}
			for range 2 {
				open := report(test.bad)
				if len(open) != 1 || !strings.Contains(open[0].ResourceName, test.wantName) {
					t.Fatalf("alerts = %+v, want one for %s", open, test.wantName)
				}
			}
			if test.unread != nil {
				if open := report(test.unread); len(open) != 1 {
					t.Fatalf("a missing reading closed the alert: %+v", open)
				}
			}
			if open := report(test.good); len(open) != 0 {
				t.Fatalf("alerts after recovery = %+v", open)
			}
		})
	}
}
