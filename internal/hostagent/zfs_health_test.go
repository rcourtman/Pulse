package hostagent

import (
	"reflect"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestParseZpoolHealthList(t *testing.T) {
	pools, complete := parseZpoolHealthList("tank\tONLINE\nbackup\tFAULTED\n")
	want := []agentshost.ZFSPool{{Name: "tank", State: "ONLINE"}, {Name: "backup", State: "FAULTED"}}
	if !complete || !reflect.DeepEqual(pools, want) {
		t.Fatalf("pools = %+v, complete = %v", pools, complete)
	}
	if pools, complete := parseZpoolHealthList(""); !complete || len(pools) != 0 {
		t.Fatalf("no pools must be a complete empty list, got %+v %v", pools, complete)
	}
}

func TestParseZpoolStatusHealthReportsOnlyDisksThatAreNotWell(t *testing.T) {
	pool := agentshost.ZFSPool{Name: "tank", State: "DEGRADED", DetailsUnread: true}
	parseZpoolStatusHealth(&pool, `  pool: tank
 state: DEGRADED
status: One or more devices could not be used because the label is missing or
	invalid.  Sufficient replicas exist for the pool to continue
action: Replace the device using 'zpool replace'.
   see: https://openzfs.github.io/openzfs-docs/msg/ZFS-8000-4J
  scan: resilver in progress since Fri Jan  1 10:00:00 2027
	1.20G scanned at 100M/s, 600M issued at 50M/s, 10.0G total
config:

	NAME                       STATE     READ WRITE CKSUM
	tank                       DEGRADED     0     0     2
	  mirror-0                 DEGRADED     0     0     0
	    /dev/sda1              ONLINE       0     0     0
	    1234567890123          UNAVAIL      0     0     0  was /dev/sdb1
	  mirror-1                 ONLINE       0     0     0
	    /dev/sdc1              ONLINE       3     0 1.50K
	    /dev/sdd1              ONLINE       0     0     0
	logs
	  /dev/nvme0n1p1           ONLINE       0     0     0
	spares
	  /dev/sde1                AVAIL

errors: 3 data errors, use '-v' for a list
`)
	want := agentshost.ZFSPool{
		Name: "tank", State: "DEGRADED", Scan: "resilver in progress since Fri Jan  1 10:00:00 2027",
		ChecksumErrors: 2, DataErrors: 3, DataErrorsRead: true,
		Devices: []agentshost.ZFSPoolDevice{
			{Name: "/dev/sdb1", State: "UNAVAIL"},
			{Name: "/dev/sdc1", State: "ONLINE", ReadErrors: 3, ChecksumErrors: 1536},
		},
	}
	if !reflect.DeepEqual(pool, want) {
		t.Fatalf("pool = %+v\nwant   %+v", pool, want)
	}
}

func TestParseZpoolStatusHealthLeavesUnreadableDataErrorsUnknown(t *testing.T) {
	pool := agentshost.ZFSPool{Name: "tank", State: "ONLINE", DetailsUnread: true}
	parseZpoolStatusHealth(&pool, "config:\n\tNAME STATE READ WRITE CKSUM\n\ttank ONLINE 0 0 0\nerrors: List of errors unavailable: permission denied\n")
	if pool.DetailsUnread || pool.DataErrorsRead || pool.DataErrors != 0 {
		t.Fatalf("pool = %+v", pool)
	}
}
