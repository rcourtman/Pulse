package hostagent

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// Without a monitor quorum `ceph status` waits until it is stopped.
func TestCephClusterStaysWithAWarningWhenItStopsAnswering(t *testing.T) {
	withLookPath(t, func(string) (string, error) { return fakeCephBinary, nil })
	answers := true
	withCommandRunner(t, func(ctx context.Context, _ string, args ...string) ([]byte, []byte, error) {
		if !answers {
			<-ctx.Done()
			return nil, nil, context.Canceled // stands for "signal: killed"
		}
		return []byte(`{"fsid":"f","health":{"status":"HEALTH_OK"},"osdmap":{"num_osds":3,"num_up_osds":3},"pgmap":{"read_bytes_sec":5}}`), nil, nil
	})
	a := &Agent{logger: zerolog.Nop(), collector: &mockCollector{goos: "linux", cephStatusFn: CollectCeph}}
	if got := a.collectCephStatus(context.Background(), false); got == nil || got.Health.Status != "HEALTH_OK" {
		t.Fatalf("healthy cluster = %+v", got)
	}

	answers = false
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		got := a.collectCephStatus(ctx, false)
		cancel()
		if got == nil {
			t.Fatal("the cluster vanished when it stopped answering")
		}
		if got.FSID != "f" || got.Health.Status != "HEALTH_WARN" || len(got.Health.Checks) != 1 || got.OSDMap.NumOSDs != 3 || got.PGMap.ReadBytesPerSec != 0 {
			t.Fatalf("unanswered cluster = %+v", got)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := a.collectCephStatus(ctx, false); got != nil {
		t.Fatalf("a stopping agent reported %+v", got)
	}
}

// Ceph 14 and older nest the OSD counts one level deeper.
func TestParseCephStatusNautilusOSDCounts(t *testing.T) {
	status, err := parseCephStatus([]byte(`{"fsid":"f","health":{"status":"HEALTH_WARN"},
		"osdmap":{"osdmap":{"epoch":120,"num_osds":6,"num_up_osds":5,"num_in_osds":6,"full":false,"nearfull":false,"num_remapped_pgs":0}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := status.OSDMap; got.Epoch != 120 || got.NumOSDs != 6 || got.NumUp != 5 || got.NumIn != 6 || got.NumDown != 1 {
		t.Fatalf("OSD map = %+v", got)
	}
}
