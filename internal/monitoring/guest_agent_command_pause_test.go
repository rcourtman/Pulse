package monitoring

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// One command that never answers used to go out first after every pause, so the
// commands behind it were never sent (#2619). The fixture is a synthetic
// Proxmox API, not a captured Windows guest.
func TestSlowGuestCommandDoesNotStarveTheOthers(t *testing.T) {
	for _, tc := range []struct {
		slow             string
		blocked, skipped []string
	}{
		{"get-fsinfo", []string{"get-fsinfo"}, []string{"network-get-interfaces", "get-osinfo", "info"}},
		{"network-get-interfaces", []string{"get-fsinfo", "network-get-interfaces"}, []string{"get-fsinfo", "get-osinfo", "info"}},
		{"get-osinfo", []string{"get-fsinfo", "network-get-interfaces", "get-osinfo"}, []string{"get-fsinfo", "network-get-interfaces", "info", "file-read"}},
	} {
		t.Run(tc.slow, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var commands []string
			slow, locked := true, false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				isSlow, isLocked := slow, locked
				command := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
				if strings.Contains(r.URL.Path, "/agent/") {
					commands = append(commands, command)
				}
				mu.Unlock()
				switch command {
				case "config":
					if isLocked {
						fmt.Fprint(w, `{"data":{"lock":"backup"}}`)
						return
					}
					fmt.Fprint(w, `{"data":{}}`)
				case "current":
					fmt.Fprint(w, `{"data":{"status":"running","agent":1,"maxmem":8000,"mem":2000}}`)
				default:
					if isSlow && command == tc.slow {
						<-r.Context().Done()
						return
					}
					switch command {
					case "get-fsinfo":
						fmt.Fprint(w, `{"data":{"result":[{"mountpoint":"C:\\","type":"NTFS","total-bytes":1000,"used-bytes":400}]}}`)
					case "network-get-interfaces":
						fmt.Fprint(w, `{"data":{"result":[{"name":"Ethernet","hardware-address":"02:00:00:00:00:01","ip-addresses":[{"ip-address":"192.0.2.10","ip-address-type":"ipv4","prefix":24}]}]}}`)
					case "get-osinfo":
						fmt.Fprint(w, `{"data":{"result":{"id":"mswindows","name":"Microsoft Windows","version":"Windows Server 2022"}}}`)
					case "info":
						fmt.Fprint(w, `{"data":{"result":{"version":"110.0.2"}}}`)
					case "file-read":
						fmt.Fprint(w, `{"data":{"content":"MemTotal: 8 kB\nMemAvailable: 5 kB\n"}}`)
					default:
						http.NotFound(w, r)
					}
				}
			}))
			defer server.Close()

			m := guestHistoryObservationMonitor(t)
			m.rateTracker = NewRateTracker()
			m.guestAgentFSInfoCacheTTL = 0
			m.guestAgentFSInfoTimeout, m.guestAgentNetworkTimeout, m.guestAgentOSInfoTimeout, m.guestAgentVersionTimeout =
				guestPollFixtureHangGuard, guestPollFixtureHangGuard, guestPollFixtureHangGuard, guestPollFixtureHangGuard
			setTimeout := func(d time.Duration) {
				switch tc.slow {
				case "get-fsinfo":
					m.guestAgentFSInfoTimeout = d
				case "network-get-interfaces":
					m.guestAgentNetworkTimeout = d
				case "get-osinfo":
					m.guestAgentOSInfoTimeout = d
				}
			}
			setTimeout(300 * time.Millisecond)

			var previous *models.VM
			polls := 0
			// Each poll uses its own endpoint path, so the guard's one-minute
			// pause from the poll before has ended.
			poll := func() (models.VM, []string) {
				t.Helper()
				polls++
				client, err := proxmox.NewClient(proxmox.ClientConfig{Host: fmt.Sprintf("%s/poll/%d", server.URL, polls), TokenName: "fixture@pve!pulse", TokenValue: "fixture", Timeout: guestPollFixtureHangGuard})
				if err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				commands = nil
				mu.Unlock()
				m.guestMetadataLimiter = make(map[string]time.Time)
				vm := pollFSInfoGuest(t, m, client, previous)
				previous = &vm
				mu.Lock()
				defer mu.Unlock()
				return vm, append([]string(nil), commands...)
			}

			for range guestAgentCommandUncertainLimit {
				if vm, sent := poll(); !reflect.DeepEqual(sent, tc.blocked) || vm.GuestAgentStatus != "deferred" {
					t.Fatalf("poll %d sent %v, status %q", polls, sent, vm.GuestAgentStatus)
				}
			}
			vm, sent := poll()
			if !reflect.DeepEqual(sent, tc.skipped) {
				t.Fatalf("held poll sent %v, want %v", sent, tc.skipped)
			}
			if vm.AgentVersion != "110.0.2" || vm.GuestAgentStatus != "available" {
				t.Fatalf("the other commands did not report: %+v", vm)
			}
			if tc.slow == "get-fsinfo" {
				if vm.DiskStatusReason != "agent-cooldown" || vm.Disk.Usage != -1 || vm.OSName == "" || len(vm.IPAddresses) != 1 {
					t.Fatalf("held disk read: %+v", vm)
				}
			} else if vm.DiskStatusReason != "" || vm.Disk.Used != 400 {
				t.Fatalf("disk reading was held too: %+v", vm)
			}

			// The hold ends by itself, but never overrides a backup lock.
			key := fsInfoFixtureKey()
			state := m.guestAgentUncertain[key][tc.slow]
			state.last = state.last.Add(-guestAgentCommandUncertainTTL)
			m.guestAgentUncertain[key][tc.slow] = state
			clear(m.guestMetadataCache)
			setTimeout(guestPollFixtureHangGuard)
			mu.Lock()
			slow, locked = false, true
			mu.Unlock()
			if _, sent := poll(); len(sent) != 0 {
				t.Fatalf("commands sent during a backup lock: %v", sent)
			}
			if m.guestAgentUncertain[key][tc.slow] != state {
				t.Fatal("a refusal that sent nothing changed the hold")
			}
			mu.Lock()
			locked = false
			mu.Unlock()
			vm, sent = poll()
			if len(sent) < 4 || vm.Disk.Used != 400 || vm.DiskStatusReason != "" || vm.OSName == "" || len(vm.IPAddresses) != 1 {
				t.Fatalf("did not recover: sent %v, %+v", sent, vm)
			}
			if _, held := m.guestAgentUncertain[key][tc.slow]; held {
				t.Fatal("a completed command kept its count")
			}
		})
	}
}

func TestGuestAgentCommandPauseCountsOnlyUncertainCompletions(t *testing.T) {
	m := &Monitor{}
	calls := 0
	call := func(ctx context.Context, err error) error {
		_, got := m.callGuestAgentCommand(ctx, "pve", "node", 105, guestAgentCommandFSInfo, time.Second, func(context.Context) (interface{}, error) {
			calls++
			return nil, err
		})
		return got
	}
	for range guestAgentCommandUncertainLimit + 1 {
		_ = call(context.Background(), proxmox.ErrGuestAgentDeferred)
	}
	if calls != guestAgentCommandUncertainLimit+1 || len(m.guestAgentUncertain) != 0 {
		t.Fatalf("a refusal counted: calls=%d %+v", calls, m.guestAgentUncertain)
	}

	key := guestMemoryCacheKey("pve", "node", 105)
	now := time.Now()
	m.noteGuestAgentUncertain(key, guestAgentCommandFSInfo, now)
	if err := call(context.Background(), errors.New("refused")); errors.Is(err, errGuestAgentCommandPaused) || m.guestAgentUncertain[key][guestAgentCommandFSInfo].count != 0 {
		t.Fatalf("one uncertain reply held the command, or a completed refusal did not end the run: %v", err)
	}

	for range guestAgentCommandUncertainLimit {
		m.noteGuestAgentUncertain(key, guestAgentCommandFSInfo, now)
	}
	m.cleanupGuestAgentUncertainLocked(now.Add(guestAgentCommandUncertainTTL), vmAgentMemCleanupMaxAge)
	before := calls
	if err := call(context.Background(), nil); !errors.Is(err, errGuestAgentCommandPaused) || calls != before {
		t.Fatalf("cleanup shortened the hold: %v", err)
	}
	m.cleanupGuestAgentUncertainLocked(now.Add(vmAgentMemCleanupMaxAge+time.Second), vmAgentMemCleanupMaxAge)
	if len(m.guestAgentUncertain) != 0 {
		t.Fatal("an idle guest was kept")
	}

	m.noteGuestAgentUncertain(key, guestAgentCommandFSInfo, now)
	m.noteGuestAgentUncertain(guestMemoryCacheKey("pve/other", "node", 105), guestAgentCommandFSInfo, now)
	m.retireGuestMemoryCache("pve")
	if len(m.guestAgentUncertain) != 1 {
		t.Fatalf("retiring one connection left %+v", m.guestAgentUncertain)
	}
	m.clearGuestMemoryCache("pve/other", "node", 105)
	if len(m.guestAgentUncertain) != 0 {
		t.Fatal("a stopped guest kept its hold")
	}
}
