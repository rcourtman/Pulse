//go:build unix

package websocket

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func processCPU() time.Duration {
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// openViewers connects compressed browsers that drain their sockets without
// decoding, so the numbers are the server's own.
func openViewers(b *testing.B, hub *Hub, server *httptest.Server, count int) (*atomic.Int64, func()) {
	b.Helper()
	received := &atomic.Int64{}
	conns := make([]*websocket.Conn, count)
	for i := range conns {
		dialer := websocket.Dialer{EnableCompression: true}
		conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?org_id=default", http.Header{"Origin": {server.URL}})
		if err != nil {
			b.Fatal(err)
		}
		conns[i] = conn
		go func() {
			buf := make([]byte, 64<<10)
			for {
				n, err := conn.NetConn().Read(buf)
				received.Add(int64(n))
				if err != nil {
					return
				}
			}
		}()
	}
	return received, func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
		for hub.GetClientCount() > 0 {
			time.Sleep(time.Millisecond)
		}
	}
}

// viewersIdle waits until every client holds a baseline and all sockets are quiet.
func viewersIdle(hub *Hub, count int, received *atomic.Int64) {
	for {
		ready := 0
		hub.mu.RLock()
		for client := range hub.clients {
			client.stateMu.Lock()
			if client.stateSnapshot != nil && len(client.send) == 0 {
				ready++
			}
			client.stateMu.Unlock()
		}
		hub.mu.RUnlock()
		before := received.Load()
		time.Sleep(20 * time.Millisecond)
		if ready == count && before == received.Load() {
			return
		}
	}
}

// BenchmarkOpenBrowsers measures the server's CPU over real sockets, with
// compression, for 1, 10 and 50 dashboards of a 6,000-resource installation.
func BenchmarkOpenBrowsers(b *testing.B) {
	base := benchmarkFrontendState(6000)
	for _, viewers := range []int{1, 10, 50} {
		var sequence atomic.Int64
		hub := NewHub(func(string) interface{} {
			tick := sequence.Add(1)
			state := base
			state.LastUpdate = tick
			state.Resources = append([]models.ResourceFrontend(nil), base.Resources...)
			for i := range state.Resources {
				state.Resources[i].LastSeen = tick*1000 + int64(i)
				state.Resources[i].CPU = &models.ResourceMetricFrontend{Current: float64((tick*7919+int64(i)*31)%10000) / 100}
			}
			return state
		})
		go hub.Run()
		server := httptest.NewServer(http.HandlerFunc(hub.HandleWebSocket))
		b.Run(fmt.Sprintf("connect/%d", viewers), func(b *testing.B) {
			start := processCPU()
			for range b.N {
				received, closeAll := openViewers(b, hub, server, viewers)
				viewersIdle(hub, viewers, received)
				b.StopTimer()
				closeAll()
				b.StartTimer()
			}
			b.ReportMetric(float64((processCPU()-start).Milliseconds())/float64(b.N), "cpu-ms/op")
		})
		b.Run(fmt.Sprintf("update/%d", viewers), func(b *testing.B) {
			received, closeAll := openViewers(b, hub, server, viewers)
			viewersIdle(hub, viewers, received)
			hub.dispatchStateBroadcast(&Message{Type: "rawData", Data: stateBroadcastRequest{}}, "")
			viewersIdle(hub, viewers, received)
			wire, start := received.Load(), processCPU()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				hub.dispatchStateBroadcast(&Message{Type: "rawData", Data: stateBroadcastRequest{}}, "")
				viewersIdle(hub, viewers, received)
			}
			b.StopTimer()
			b.ReportMetric(float64((processCPU()-start).Microseconds())/1000/float64(b.N), "cpu-ms/op")
			b.ReportMetric(float64(received.Load()-wire)/float64(b.N)/float64(viewers), "wire-B/viewer")
			closeAll()
		})
		server.Close()
		hub.Stop()
	}
}
