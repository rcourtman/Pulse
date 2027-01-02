package hostmetrics

import (
	"context"
	"errors"
	"testing"

	gonet "github.com/shirou/gopsutil/v4/net"
)

// Zeros would reset the server's baseline, and the next good read would then
// count everything since boot as one interval's traffic.
func TestCollectNetworkKeepsCountersWhenTheyCannotBeRead(t *testing.T) {
	origInterfaces, origCounters, origLinkInfo := netInterfaces, netIOCounters, readLinkInfo
	t.Cleanup(func() {
		netInterfaces, netIOCounters, readLinkInfo = origInterfaces, origCounters, origLinkInfo
		lastNetIOCounters.Store(nil)
	})
	readLinkInfo = func(string) linkInfo { return linkInfo{} }
	netInterfaces = func(context.Context) (gonet.InterfaceStatList, error) {
		return gonet.InterfaceStatList{{Name: "en0", Addrs: gonet.InterfaceAddrList{{Addr: "192.0.2.5/24"}}}}, nil
	}
	var readErr error
	netIOCounters = func(context.Context, bool) ([]gonet.IOCountersStat, error) {
		if readErr != nil {
			return nil, readErr
		}
		return []gonet.IOCountersStat{{Name: "en0", BytesRecv: 9000, BytesSent: 700}}, nil
	}
	for _, readErr = range []error{nil, errors.New("signal: killed")} {
		got := collectNetwork(context.Background())
		if len(got) != 1 || got[0].RXBytes != 9000 || got[0].TXBytes != 700 {
			t.Fatalf("after read error %v: interfaces = %+v, want the last counters", readErr, got)
		}
	}
}
