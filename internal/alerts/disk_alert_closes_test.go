package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

const diskCloseGuest = "pve1:node1:101"

// diskCloseRig reports the disks of one VM and of the agent inside it, with a
// 90% trigger, an 85% clear level and no wait.
type diskCloseRig struct {
	t *testing.T
	m *Manager
}

func newDiskCloseRig(t *testing.T) *diskCloseRig {
	t.Helper()
	m := newTestManager(t)
	rig := &diskCloseRig{t: t, m: m}
	rig.threshold(90, 85)
	return rig
}

func (r *diskCloseRig) configure(change func(*AlertConfig)) {
	r.t.Helper()
	config := r.m.GetConfig()
	config.Enabled = true
	config.TimeThresholds = map[string]int{"guest": 0, "agent": 0, "all": 0}
	config.MetricTimeThresholds = nil
	config.SuppressionWindow, config.MinimumDelta = 0, 0
	change(&config)
	r.m.UpdateConfig(config)
}

func (r *diskCloseRig) threshold(trigger, clear float64) {
	r.t.Helper()
	r.configure(func(config *AlertConfig) {
		config.GuestDefaults.Disk = &HysteresisThreshold{Trigger: trigger, Clear: clear}
		config.AgentDefaults.Disk = &HysteresisThreshold{Trigger: trigger, Clear: clear}
	})
}

func usedDisk(mount, device string, usage float64) models.Disk {
	return models.Disk{Mountpoint: mount, Device: device, Type: "ext4", Total: 1000, Used: int64(usage * 10), Free: 1000 - int64(usage*10), Usage: usage}
}

func (r *diskCloseRig) vm(change func(*models.VM), disks ...models.Disk) {
	r.t.Helper()
	vm := models.VM{ID: diskCloseGuest, VMID: 101, Name: "zipper", Node: "node1", Instance: "pve1", Type: "qemu", Status: "running", Disks: disks}
	if len(disks) > 0 {
		vm.Disk = disks[0]
	}
	if change != nil {
		change(&vm)
	}
	r.m.CheckGuest(vm, "pve1")
}

func (r *diskCloseRig) agent(disks ...models.Disk) {
	r.t.Helper()
	r.m.CheckHost(models.Host{ID: "zipper-agent", Hostname: "zipper", Status: "online", LastSeen: time.Now(), LinkedVMID: diskCloseGuest, Disks: disks})
}

func (r *diskCloseRig) open(when string, want int) {
	r.t.Helper()
	open := []string{}
	for _, alert := range r.m.GetActiveAlerts() {
		if alert.Type == "disk" {
			open = append(open, alert.ResourceID)
		}
	}
	if len(open) != want {
		r.t.Fatalf("%s: open disk alerts = %v, want %d", when, open, want)
	}
}

// A disk that filled during a job and emptied again must not leave its alert
// open, whatever else happened to the disk, the VM or the settings meanwhile.
// Reported in #2068.
func TestDiskAlertClosesOnceUsageIsBack(t *testing.T) {
	root := func(usage float64) models.Disk { return usedDisk("/", "/dev/sda1", usage) }
	data := func(usage float64) models.Disk { return usedDisk("/data", "/dev/sdb1", usage) }
	acknowledge := func(r *diskCloseRig) {
		for _, alert := range r.m.GetActiveAlerts() {
			if err := r.m.AcknowledgeAlert(alert.ID, "admin"); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	for name, run := range map[string]func(*diskCloseRig){
		"held above the clear level, then below it": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(nil, root(88))
			r.open("between trigger and clear", 1)
			r.vm(nil, root(85))
		},
		"acknowledged": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			acknowledge(r)
			r.vm(nil, root(40))
		},
		"only the filesystem that emptied": func(r *diskCloseRig) {
			r.vm(nil, root(95), data(97))
			r.open("both full", 2)
			r.vm(nil, root(95), data(40))
			r.open("one emptied", 1)
			r.vm(nil, root(40), data(40))
		},
		"no reading in between": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			for range 3 {
				r.vm(func(vm *models.VM) { vm.DiskStatusReason = "guest-agent-timeout" }, root(95))
				r.open("reading missing", 1)
			}
			r.vm(nil, root(40))
		},
		"filesystem gone": func(r *diskCloseRig) {
			r.vm(nil, root(40), data(95))
			r.open("full", 1)
			r.vm(nil, root(40))
		},
		"device renamed": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(nil, usedDisk("/", "/dev/vda1", 40))
		},
		"whole disk, then filesystems": func(r *diskCloseRig) {
			r.vm(func(vm *models.VM) { vm.Disk = root(95) })
			r.open("whole disk full", 1)
			r.vm(nil, root(40))
		},
		"filesystems, then whole disk": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(func(vm *models.VM) { vm.Disk = root(40) })
		},
		"VM moved to another node": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(func(vm *models.VM) { vm.ID, vm.Node = "pve1:node2:101", "node2" }, root(40))
		},
		"VM stopped": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(func(vm *models.VM) { vm.Status = "stopped"; vm.OnBoot = new(bool) })
		},
		"from the agent in the VM": func(r *diskCloseRig) {
			r.agent(root(95), data(97))
			r.open("both full", 2)
			r.agent(root(88), data(40))
			r.open("one between trigger and clear", 1)
			r.agent()
			r.open("nothing reported", 1)
			r.agent(root(40), data(40))
		},
		"from both sources": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.agent(root(95))
			r.open("full", 2)
			r.vm(nil, root(40))
			r.agent(root(40))
		},
		"trigger raised above the current reading": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.agent(root(95))
			r.vm(nil, root(88))
			r.agent(root(88))
			r.threshold(90, 85)
			r.open("settings saved unchanged", 2)
			r.threshold(92, 87)
			r.open("trigger raised", 0)
			r.vm(nil, root(88))
			r.agent(root(88))
		},
		"clear level raised": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.vm(nil, root(88))
			r.threshold(90, 89)
			r.vm(nil, root(88))
		},
		"alert switched off for the filesystem": func(r *diskCloseRig) {
			r.vm(nil, root(95))
			r.open("full", 1)
			r.configure(func(config *AlertConfig) {
				config.Overrides = map[string]ThresholdConfig{diskCloseGuest: {Disk: &HysteresisThreshold{Trigger: 0}}}
			})
			r.vm(nil, root(95))
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newDiskCloseRig(t)
			run(rig)
			rig.open("at the end", 0)
		})
	}
}
