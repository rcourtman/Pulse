package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestAddHostZFSPoolHealthJoinsDatasetsAndKeepsFaultedPools(t *testing.T) {
	pools := addHostZFSPoolHealth(
		[]models.HostZFSPool{{Name: "tank", Datasets: []models.ZFSDataset{{Name: "tank/media"}}}},
		[]agentshost.ZFSPool{
			{Name: "tank", State: "ONLINE", DataErrorsRead: true},
			{Name: "old", State: "faulted", DetailsUnread: true, Devices: []agentshost.ZFSPoolDevice{{Name: "/dev/sdb", State: "REMOVED"}}},
		},
	)
	if len(pools) != 2 || len(pools[0].Datasets) != 1 || pools[0].Health == nil || !pools[0].Health.DetailsRead {
		t.Fatalf("pools = %+v", pools)
	}
	old := pools[1]
	if old.Name != "old" || old.Health.State != "FAULTED" || old.Health.DetailsRead || len(old.Health.Devices) != 1 {
		t.Fatalf("faulted pool = %+v", old.Health)
	}
}
