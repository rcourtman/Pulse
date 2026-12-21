package dockeragent

import (
	"slices"
	"testing"
)

func TestNetworkDependents(t *testing.T) {
	const id = "0123456789abcdef0000"
	d := make(NetworkDependents)
	d.Add("1", "/web", "container:"+id)
	d.Add("2", "client", "container:/VPN")
	d.Add("3", "api", "container:0123456789AB")
	d.Add("4", "wrong-case", "container:vpn")
	d.Add("5", "different", "container:0123456789abeeee")
	d.Add("6", "short", "container:"+id[:11])
	d.Add("7", "bridge", "bridge")
	d.Add("8", "web", "container:"+id)
	d.Add(id, "VPN", "container:VPN")
	if got := d.For(id, "/VPN"); !slices.Equal(got, []string{"api", "client", "web"}) {
		t.Fatalf("network dependents = %v", got)
	}
	if got := d.For("1", "web"); len(got) != 0 {
		t.Fatalf("network user treated as a provider: %v", got)
	}
}
