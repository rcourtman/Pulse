package proxmox

import (
	"encoding/json"
	"testing"
)

// Whatever Proxmox VE answers is later encoded for the browser, so a value that
// decodes here but cannot be encoded would fail a whole response.
func FuzzResponsesStayEncodable(f *testing.F) {
	for _, s := range []string{
		`{"vmid":"100","cpu":0.5,"cpus":"2","maxcpu":"1e3","mem":1.5e9,"netin":"12","diskread":null,"agent":"enabled=1","template":1}`,
		`{"total":"100","used":5,"free":1,"available":"3.5","buffers":1,"cached":2,"shared":3}`,
		`{"name":"tank","type":"root","leaf":0,"read":"12","write":"-","children":[{"name":"sda","leaf":1,"state":"ONLINE","cksum":"3K"}],"health":"ONLINE"}`,
		`{"devpath":"/dev/sda","wearout":"N/A","size":"1000","rpm":-1,"serial":"x","osdid":[1]}`,
		`{"ip-address":"1.2.3.4","prefix":"24","ip-address-type":"ipv4","name":"eth0","hardware-address":"aa","ip-addresses":[{"ip-address":"::1","prefix":128}]}`,
		`{"total-bytes":"100","used-bytes":5,"mountpoint":"C:\\","disk":[{"dev":"/dev/sda1"}],"type":"ntfs","name":"x"}`,
		`{"migration":"type=secure","tag-style":{"color-map":"a:ffffff:000000;b:1"},"next-id":{"lower":1}}`,
		`{"daemons":{"summary":"","a":{"start_epoch":1,"addr":"x"}},"mons":[{"name":"a","rank":0},1],"num_mons":"3","active_name":"x","standbys":[1]}`,
		`{"ostemplate":1,"freeswap":1,"maxmem":"99999999999999999999","balloon":-5,"lock":{},"ha":{"managed":1},"uptime":"1e30"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, v := range []any{new(VM), new(Container), new(ClusterResource), new(VMStatus), new(CephServiceDefinition), new(CephMonMap), new(CephMgrMap), new(CephStatus), new(CephDF), new(MemoryStatus), new(NodeStatus), new(Node), new(VMFileSystem), new(VMNetworkInterface), new(ClusterOptions), new(ZFSPoolDevice), new(ZFSPoolDetail), new(ZFSPoolStatus), new(VMMemInfo), new(VMAgentField), new(Disk), new(Storage), new(StorageContent), new(Snapshot), new(Task), new(DiskSmart), new(NodeRRDPoint), new(GuestRRDPoint), new(FlexInt), new(cpuCount), new(AptPackage), new(HAStatusEntry), new(ClusterStatus), new(ContainerInterface), new(NodeNetworkInterface)} {
			if json.Unmarshal(data, v) != nil {
				continue
			}
			if _, err := json.Marshal(v); err != nil {
				t.Fatalf("%T from %q: %v", v, data, err)
			}
		}
		_, _ = decodeNodeInventory(data)
		parseVMAgentInfoResult(data)
		_, _ = parseVMFilesystemBytes(data, true)
		var entry map[string]json.RawMessage
		if json.Unmarshal(data, &entry) == nil {
			if _, err := json.Marshal(parseReplicationJob(entry)); err != nil {
				t.Fatalf("replication %q: %v", data, err)
			}
		}
	})
}

func FuzzReplicationJobStaysEncodable(f *testing.F) {
	f.Add("last_sync", `1700000000000`)
	f.Add("next_sync", `"2026-13-45 99:99:99"`)
	f.Add("duration", `"99:99:99"`)
	f.Add("rate", `"NaN"`)
	f.Add("fail_count", `1e400`)
	f.Fuzz(func(t *testing.T, key, value string) {
		if !json.Valid([]byte(value)) {
			return
		}
		job := parseReplicationJob(map[string]json.RawMessage{"id": json.RawMessage(`"100-0"`), key: json.RawMessage(value)})
		if _, err := json.Marshal(job); err != nil {
			t.Fatalf("%s=%s: %v", key, value, err)
		}
	})
}
