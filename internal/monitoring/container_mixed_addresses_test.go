package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A container's configuration names only its static addresses. Proxmox lists
// the ones it was given at run time under /interfaces (pve-container
// PVE::LXC::get_interfaces), so a static address on one device must not hide
// the DHCP or autoconfigured address beside it.
func TestContainerStaticAddressDoesNotHideDynamicOnes(t *testing.T) {
	t.Parallel()
	const lo = `{"name":"lo","hwaddr":"00:00:00:00:00:00","hardware-address":"00:00:00:00:00:00","inet":"127.0.0.1/8","inet6":"::1/128","ip-addresses":[{"ip-address-type":"inet","ip-address":"127.0.0.1","prefix":8},{"ip-address-type":"inet6","ip-address":"::1","prefix":128}]}`
	for _, tc := range []struct {
		name      string
		config    string
		live      string
		want      []string
		wantReads int
	}{
		{
			name:      "second device uses DHCP",
			config:    `"net0":"name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=192.0.2.10/24,type=veth","net1":"name=eth1,bridge=vmbr1,hwaddr=BC:24:11:00:00:02,ip=dhcp,type=veth"`,
			live:      `{"name":"eth0","hwaddr":"bc:24:11:00:00:01","hardware-address":"bc:24:11:00:00:01","inet":"192.0.2.10/24","ip-addresses":[{"ip-address-type":"inet","ip-address":"192.0.2.10","prefix":24}]},{"name":"eth1","hwaddr":"bc:24:11:00:00:02","hardware-address":"bc:24:11:00:00:02","inet":"198.51.100.20/24","ip-addresses":[{"ip-address-type":"inet","ip-address":"198.51.100.20","prefix":24}]}`,
			want:      []string{"192.0.2.10", "198.51.100.20"},
			wantReads: 1,
		},
		{
			name:      "same device autoconfigures IPv6",
			config:    `"net0":"name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=192.0.2.10/24,ip6=auto,type=veth"`,
			live:      `{"name":"eth0","hwaddr":"bc:24:11:00:00:01","hardware-address":"bc:24:11:00:00:01","inet":"192.0.2.10/24","inet6":"2001:db8::10/64","ip-addresses":[{"ip-address-type":"inet","ip-address":"192.0.2.10","prefix":24},{"ip-address-type":"inet6","ip-address":"2001:db8::10","prefix":64}]}`,
			want:      []string{"192.0.2.10", "2001:db8::10"},
			wantReads: 1,
		},
		{
			name:   "every device static needs no live read",
			config: `"net0":"name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:01,ip=192.0.2.10/24,type=veth"`,
			want:   []string{"192.0.2.10"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reads := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/lxc/101/config"):
					fmt.Fprintf(w, `{"data":{"arch":"amd64","hostname":"ct","ostype":"debian",%s}}`, tc.config)
				case strings.HasSuffix(r.URL.Path, "/lxc/101/interfaces"):
					reads++
					fmt.Fprintf(w, `{"data":[%s,%s]}`, lo, tc.live)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "user@pve!token", TokenValue: "secret"})
			if err != nil {
				t.Fatal(err)
			}

			container := models.Container{VMID: 101, Name: "ct", Node: "node1", Status: "running", Type: "lxc"}
			(&Monitor{}).enrichContainerMetadata(context.Background(), client, "pve", "node1", &container,
				&proxmox.Container{VMID: 101, Name: "ct", Status: "running"})

			if !reflect.DeepEqual(container.IPAddresses, tc.want) {
				t.Errorf("IP addresses = %v, want %v", container.IPAddresses, tc.want)
			}
			if reads != tc.wantReads {
				t.Errorf("interface reads = %d, want %d", reads, tc.wantReads)
			}
		})
	}
}
