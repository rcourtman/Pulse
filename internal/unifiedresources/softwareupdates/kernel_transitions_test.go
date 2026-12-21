//go:build !release

package softwareupdates

import (
	"strings"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	host "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Signed archive image pairs held out from the Debian 13 and Ubuntu 24.04
// replay examples. The host states below are synthetic. A predecessor only
// places the image on the reviewed track, not in a CVE affected range.
type kernelTransition struct {
	os, suite, notice                            string
	priorRelease, priorVersion, release, version string
}

func TestKernelTransitions(t *testing.T) {
	for _, tc := range []kernelTransition{
		{"debian", "12", "DSA-5492-1", "6.1.0-11-amd64", "6.1.38-4", "6.1.0-12-amd64", "6.1.52-1"},
		{"debian", "12", "DSA-5593-1", "6.1.0-12-amd64", "6.1.52-1", "6.1.0-17-amd64", "6.1.69-1"},
		{"debian", "12", "DSA-5658-1", "6.1.0-17-amd64", "6.1.69-1", "6.1.0-20-amd64", "6.1.85-1"},
		{"debian", "12", "DSA-5680-1", "6.1.0-20-amd64", "6.1.85-1", "6.1.0-21-amd64", "6.1.90-1"},
		{"debian", "12", "DSA-5731-1", "6.1.0-21-amd64", "6.1.90-1", "6.1.0-23-amd64", "6.1.99-1"},
		{"debian", "12", "DSA-5782-1", "6.1.0-23-amd64", "6.1.99-1", "6.1.0-26-amd64", "6.1.112-1"},
		{"debian", "12", "DSA-5818-1", "6.1.0-26-amd64", "6.1.112-1", "6.1.0-28-amd64", "6.1.119-1"},
		{"debian", "12", "DSA-5860-1", "6.1.0-28-amd64", "6.1.119-1", "6.1.0-31-amd64", "6.1.128-1"},
		{"debian", "12", "DSA-5900-1", "6.1.0-31-amd64", "6.1.128-1", "6.1.0-33-amd64", "6.1.133-1"},
		{"debian", "12", "DSA-5907-1", "6.1.0-33-amd64", "6.1.133-1", "6.1.0-34-amd64", "6.1.135-1"},
		{"debian", "12", "DSA-5925-1", "6.1.0-36-amd64", "6.1.139-1", "6.1.0-37-amd64", "6.1.140-1"},
		{"debian", "12", "DSA-5973-1", "6.1.0-37-amd64", "6.1.140-1", "6.1.0-38-amd64", "6.1.147-1"},
		{"debian", "12", "DSA-6009-1", "6.1.0-38-amd64", "6.1.147-1", "6.1.0-40-amd64", "6.1.153-1"},
		{"debian", "12", "DSA-6053-1", "6.1.0-40-amd64", "6.1.153-1", "6.1.0-41-amd64", "6.1.158-1"},
		{"debian", "12", "DSA-6127-1", "6.1.0-41-amd64", "6.1.158-1", "6.1.0-43-amd64", "6.1.162-1"},
		{"debian", "12", "DSA-6163-1", "6.1.0-43-amd64", "6.1.162-1", "6.1.0-44-amd64", "6.1.164-1"},
		{"debian", "12", "DSA-6275-1", "6.1.0-44-amd64", "6.1.164-1", "6.1.0-48-amd64", "6.1.172-1"},
		{"debian", "12", "DSA-6306-1", "6.1.0-48-amd64", "6.1.172-1", "6.1.0-49-amd64", "6.1.174-1"},
		{"ubuntu", "22.04", "USN-6127-1", "5.15.0-72-generic", "5.15.0-72.79", "5.15.0-73-generic", "5.15.0-73.80"},
		{"ubuntu", "22.04", "USN-6172-1", "5.15.0-73-generic", "5.15.0-73.80", "5.15.0-75-generic", "5.15.0-75.82"},
		{"ubuntu", "22.04", "USN-6246-1", "5.15.0-75-generic", "5.15.0-75.82", "5.15.0-78-generic", "5.15.0-78.85"},
		{"ubuntu", "22.04", "USN-6300-1", "5.15.0-78-generic", "5.15.0-78.85", "5.15.0-79-generic", "5.15.0-79.86"},
		{"ubuntu", "22.04", "USN-6315-1", "5.15.0-79-generic", "5.15.0-79.86", "5.15.0-82-generic", "5.15.0-82.91"},
		{"ubuntu", "22.04", "USN-6339-1", "5.15.0-82-generic", "5.15.0-82.91", "5.15.0-83-generic", "5.15.0-83.92"},
		{"ubuntu", "22.04", "USN-6386-1", "5.15.0-83-generic", "5.15.0-83.92", "5.15.0-84-generic", "5.15.0-84.93"},
		{"ubuntu", "22.04", "USN-6416-1", "5.15.0-84-generic", "5.15.0-84.93", "5.15.0-86-generic", "5.15.0-86.96"},
		{"ubuntu", "22.04", "USN-6446-1", "5.15.0-86-generic", "5.15.0-86.96", "5.15.0-87-generic", "5.15.0-87.97"},
		{"ubuntu", "22.04", "USN-6465-1", "5.15.0-87-generic", "5.15.0-87.97", "5.15.0-88-generic", "5.15.0-88.98"},
		{"ubuntu", "22.04", "USN-6496-1", "5.15.0-88-generic", "5.15.0-88.98", "5.15.0-89-generic", "5.15.0-89.99"},
		{"ubuntu", "22.04", "USN-6549-1", "5.15.0-89-generic", "5.15.0-89.99", "5.15.0-91-generic", "5.15.0-91.101"},
		{"ubuntu", "22.04", "USN-6609-1", "5.15.0-91-generic", "5.15.0-91.101", "5.15.0-92-generic", "5.15.0-92.102"},
		{"ubuntu", "22.04", "USN-6626-1", "5.15.0-92-generic", "5.15.0-92.102", "5.15.0-94-generic", "5.15.0-94.104"},
		{"ubuntu", "22.04", "USN-6653-1", "5.15.0-94-generic", "5.15.0-94.104", "5.15.0-97-generic", "5.15.0-97.107"},
		{"ubuntu", "22.04", "USN-6686-1", "5.15.0-97-generic", "5.15.0-97.107", "5.15.0-100-generic", "5.15.0-100.110"},
		{"ubuntu", "22.04", "USN-6704-1", "5.15.0-100-generic", "5.15.0-100.110", "5.15.0-101-generic", "5.15.0-101.111"},
		{"ubuntu", "22.04", "USN-6725-1", "5.15.0-101-generic", "5.15.0-101.111", "5.15.0-102-generic", "5.15.0-102.112"},
		{"ubuntu", "22.04", "USN-6742-1", "5.15.0-102-generic", "5.15.0-102.112", "5.15.0-105-generic", "5.15.0-105.115"},
		{"ubuntu", "22.04", "USN-6766-1", "5.15.0-105-generic", "5.15.0-105.115", "5.15.0-106-generic", "5.15.0-106.116"},
		{"ubuntu", "22.04", "USN-6775-1", "5.15.0-106-generic", "5.15.0-106.116", "5.15.0-107-generic", "5.15.0-107.117"},
		{"ubuntu", "22.04", "USN-6820-1", "5.15.0-107-generic", "5.15.0-107.117", "5.15.0-112-generic", "5.15.0-112.122"},
		{"ubuntu", "22.04", "USN-6869-1", "5.15.0-112-generic", "5.15.0-112.122", "5.15.0-113-generic", "5.15.0-113.123"},
		{"ubuntu", "22.04", "USN-6898-1", "5.15.0-113-generic", "5.15.0-113.123", "5.15.0-116-generic", "5.15.0-116.126"},
		{"ubuntu", "22.04", "USN-6923-1", "5.15.0-116-generic", "5.15.0-116.126", "5.15.0-117-generic", "5.15.0-117.127"},
		{"ubuntu", "22.04", "USN-6950-1", "5.15.0-117-generic", "5.15.0-117.127", "5.15.0-118-generic", "5.15.0-118.128"},
		{"ubuntu", "22.04", "USN-6974-1", "5.15.0-118-generic", "5.15.0-118.128", "5.15.0-119-generic", "5.15.0-119.129"},
		{"ubuntu", "22.04", "USN-7007-1", "5.15.0-119-generic", "5.15.0-119.129", "5.15.0-121-generic", "5.15.0-121.131"},
		{"ubuntu", "22.04", "USN-7021-1", "5.15.0-121-generic", "5.15.0-121.131", "5.15.0-122-generic", "5.15.0-122.132"},
		{"ubuntu", "22.04", "USN-7072-1", "5.15.0-122-generic", "5.15.0-122.132", "5.15.0-124-generic", "5.15.0-124.134"},
		{"ubuntu", "22.04", "USN-7100-1", "5.15.0-124-generic", "5.15.0-124.134", "5.15.0-125-generic", "5.15.0-125.135"},
		{"ubuntu", "22.04", "USN-7166-1", "5.15.0-125-generic", "5.15.0-125.135", "5.15.0-127-generic", "5.15.0-127.137"},
		{"ubuntu", "22.04", "USN-7179-1", "5.15.0-127-generic", "5.15.0-127.137", "5.15.0-130-generic", "5.15.0-130.140"},
		{"ubuntu", "22.04", "USN-7235-1", "5.15.0-130-generic", "5.15.0-130.140", "5.15.0-131-generic", "5.15.0-131.141"},
		{"ubuntu", "22.04", "USN-7288-1", "5.15.0-131-generic", "5.15.0-131.141", "5.15.0-133-generic", "5.15.0-133.144"},
		{"ubuntu", "22.04", "USN-7327-1", "5.15.0-133-generic", "5.15.0-133.144", "5.15.0-134-generic", "5.15.0-134.145"},
		{"ubuntu", "22.04", "USN-7387-1", "5.15.0-134-generic", "5.15.0-134.145", "5.15.0-135-generic", "5.15.0-135.146"},
		{"ubuntu", "22.04", "USN-7406-1", "5.15.0-135-generic", "5.15.0-135.146", "5.15.0-136-generic", "5.15.0-136.147"},
		{"ubuntu", "22.04", "USN-7455-1", "5.15.0-136-generic", "5.15.0-136.147", "5.15.0-138-generic", "5.15.0-138.148"},
		{"ubuntu", "22.04", "USN-7494-1", "5.15.0-138-generic", "5.15.0-138.148", "5.15.0-139-generic", "5.15.0-139.149"},
		{"ubuntu", "22.04", "USN-7510-1", "5.15.0-139-generic", "5.15.0-139.149", "5.15.0-140-generic", "5.15.0-140.150"},
		{"ubuntu", "22.04", "USN-7550-1", "5.15.0-140-generic", "5.15.0-140.150", "5.15.0-141-generic", "5.15.0-141.151"},
		{"ubuntu", "22.04", "USN-7591-1", "5.15.0-141-generic", "5.15.0-141.151", "5.15.0-142-generic", "5.15.0-142.152"},
		{"ubuntu", "22.04", "USN-7608-1", "5.15.0-142-generic", "5.15.0-142.152", "5.15.0-143-generic", "5.15.0-143.153"},
		{"ubuntu", "22.04", "USN-7654-1", "5.15.0-143-generic", "5.15.0-143.153", "5.15.0-144-generic", "5.15.0-144.157"},
		{"ubuntu", "22.04", "USN-7683-1", "5.15.0-144-generic", "5.15.0-144.157", "5.15.0-151-generic", "5.15.0-151.161"},
		{"ubuntu", "22.04", "USN-7704-1", "5.15.0-151-generic", "5.15.0-151.161", "5.15.0-152-generic", "5.15.0-152.162"},
		{"ubuntu", "22.04", "USN-7726-1", "5.15.0-152-generic", "5.15.0-152.162", "5.15.0-153-generic", "5.15.0-153.163"},
		{"ubuntu", "22.04", "USN-7774-1", "5.15.0-153-generic", "5.15.0-153.163", "5.15.0-156-generic", "5.15.0-156.166"},
		{"ubuntu", "22.04", "USN-7793-1", "5.15.0-156-generic", "5.15.0-156.166", "5.15.0-157-generic", "5.15.0-157.167"},
		{"ubuntu", "22.04", "USN-7829-1", "5.15.0-157-generic", "5.15.0-157.167", "5.15.0-160-generic", "5.15.0-160.170"},
		{"ubuntu", "22.04", "USN-7862-1", "5.15.0-160-generic", "5.15.0-160.170", "5.15.0-161-generic", "5.15.0-161.171"},
		{"ubuntu", "22.04", "USN-7909-1", "5.15.0-161-generic", "5.15.0-161.171", "5.15.0-163-generic", "5.15.0-163.173"},
		{"ubuntu", "22.04", "USN-7928-1", "5.15.0-163-generic", "5.15.0-163.173", "5.15.0-164-generic", "5.15.0-164.174"},
		{"ubuntu", "22.04", "USN-8013-1", "5.15.0-164-generic", "5.15.0-164.174", "5.15.0-168-generic", "5.15.0-168.178"},
		{"ubuntu", "22.04", "USN-8033-1", "5.15.0-168-generic", "5.15.0-168.178", "5.15.0-170-generic", "5.15.0-170.180"},
		{"ubuntu", "22.04", "USN-8060-1", "5.15.0-170-generic", "5.15.0-170.180", "5.15.0-171-generic", "5.15.0-171.181"},
		{"ubuntu", "22.04", "USN-8096-1", "5.15.0-171-generic", "5.15.0-171.181", "5.15.0-173-generic", "5.15.0-173.183"},
		{"ubuntu", "22.04", "USN-8159-1", "5.15.0-173-generic", "5.15.0-173.183", "5.15.0-174-generic", "5.15.0-174.184"},
		{"ubuntu", "22.04", "USN-8180-1", "5.15.0-174-generic", "5.15.0-174.184", "5.15.0-176-generic", "5.15.0-176.186"},
		{"ubuntu", "22.04", "USN-8255-1", "5.15.0-176-generic", "5.15.0-176.186", "5.15.0-177-generic", "5.15.0-177.187"},
		{"ubuntu", "22.04", "USN-8279-1", "5.15.0-177-generic", "5.15.0-177.187", "5.15.0-179-generic", "5.15.0-179.189"},
		{"ubuntu", "22.04", "USN-8388-1", "5.15.0-179-generic", "5.15.0-179.189", "5.15.0-181-generic", "5.15.0-181.191"},
		{"ubuntu", "22.04", "USN-8493-1", "5.15.0-181-generic", "5.15.0-181.191", "5.15.0-185-generic", "5.15.0-185.195"},
		{"ubuntu", "22.04", "USN-8575-1", "5.15.0-185-generic", "5.15.0-185.195", "5.15.0-186-generic", "5.15.0-186.196"},
		{"ubuntu", "22.04", "USN-8631-1", "5.15.0-186-generic", "5.15.0-186.196", "5.15.0-187-generic", "5.15.0-187.197"},
		{"ubuntu", "22.04", "USN-8658-1", "5.15.0-187-generic", "5.15.0-187.197", "5.15.0-190-generic", "5.15.0-190.200"},
		{"ubuntu", "22.04", "USN-8730-1", "5.15.0-190-generic", "5.15.0-190.200", "5.15.0-191-generic", "5.15.0-191.201"},
		{"ubuntu", "22.04", "USN-8818-4", "5.15.0-191-generic", "5.15.0-191.201", "5.15.0-194-generic", "5.15.0-194.204"},
		{"ubuntu", "22.04", "USN-8875-1", "5.15.0-194-generic", "5.15.0-194.204", "5.15.0-198-generic", "5.15.0-198.208"},
		{"ubuntu", "22.04", "USN-8961-1", "5.15.0-198-generic", "5.15.0-198.208", "5.15.0-202-generic", "5.15.0-202.212"},
		{"ubuntu", "22.04", "USN-9027-1", "5.15.0-202-generic", "5.15.0-202.212", "5.15.0-203-generic", "5.15.0-203.213"},
		{"ubuntu", "22.04", "USN-9167-1", "5.15.0-203-generic", "5.15.0-203.213", "5.15.0-204-generic", "5.15.0-204.214"},
		{"ubuntu", "22.04", "USN-9772-1", "5.15.0-204-generic", "5.15.0-204.214", "5.15.0-208-generic", "5.15.0-208.218"},
	} {
		t.Run(tc.notice+"/"+tc.release, tc.check)
	}
}

func (tc kernelTransition) check(t *testing.T) {
	now := time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)
	image := func(rel, v string) host.KernelImage {
		return host.KernelImage{Package: "linux-image-" + rel, Release: rel, Architecture: "amd64", Version: v}
	}
	prior := image(tc.priorRelease, tc.priorVersion)
	fixed := image(tc.release, tc.version)
	fix := KernelFix{Image: fixed, Predecessors: []host.KernelImage{prior}, FixedSourceVersion: tc.version, BuiltUsing: "linux (= " + tc.version + ")"}
	n := Notice{ID: tc.notice, Distribution: tc.os, Release: tc.suite, Source: "linux", Channel: "standard", KernelFixes: []KernelFix{fix}}
	s := Snapshot{AsOf: now, Expires: now.Add(time.Hour), Notices: []Notice{n}}
	p := &u.AgentPackageUpdateMeta{Manager: "apt", Supported: true, InventoryHash: "sha256:" + strings.Repeat("a", 64), CheckedAt: now, ObservedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour)}
	a := &u.AgentData{Platform: "linux", OSName: tc.os, OSVersion: tc.suite, Architecture: "amd64", AgentVersion: "dev", APTCheckState: "enabled", PackageUpdates: p}
	r := &u.Resource{Type: u.ResourceTypeAgent, Status: u.StatusOnline, Agent: a}
	check := func(running string, installed bool, state ReleaseComparison, images ...host.KernelImage) {
		t.Helper()
		p.KernelInventory = &host.KernelInventory{Images: images}
		a.KernelVersion = running
		got := s.ClassifyKernels(r, now)
		if len(got) != 1 || got[0].Advisory != tc.notice || got[0].Published != fixed || got[0].Installed != installed || got[0].RunningRelease != state {
			t.Fatalf("running %s, got %+v", running, got)
		}
	}
	check(prior.Release, false, ReleaseDiffers, prior)
	check(prior.Release, true, ReleaseDiffers, prior, fixed)
	check(fixed.Release, true, ReleaseMatches, fixed, prior)
	check("", true, ReleaseUnknown, fixed)
	for _, other := range []host.KernelImage{
		image(fixed.Release, fixed.Version+"+custom"),
		image(prior.Release, prior.Version+"+custom"),
		image(fixed.Release+"-other", fixed.Version),
	} {
		p.KernelInventory = &host.KernelInventory{Images: []host.KernelImage{other}}
		if got := s.ClassifyKernels(r, now); got != nil {
			t.Fatalf("unreviewed image %+v matched %+v", other, got)
		}
	}
	p.KernelInventory = &host.KernelInventory{Images: []host.KernelImage{prior, image(fixed.Release, fixed.Version+"+local")}}
	if s.ClassifyKernels(r, now) != nil {
		t.Fatal("fallback alone suggested a transition")
	}
	p.KernelInventory = nil
	if s.ClassifyKernels(r, now) != nil {
		t.Fatal("inventory revoked")
	}
	p.KernelInventory = &host.KernelInventory{Images: []host.KernelImage{fixed}}
	a.APTCheckState = "disabled"
	if s.ClassifyKernels(r, now) != nil {
		t.Fatal("APT revoked")
	}
}
