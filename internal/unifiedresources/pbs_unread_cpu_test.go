package unifiedresources

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestPBSInstanceUnreadCPUIsNotZero(t *testing.T) {
	unread, _ := resourceFromPBSInstance(models.PBSInstance{Name: "pbs", Status: "online", NodeMetricsUnavailable: true})
	if unread.Metrics.CPU != nil || unread.Metrics.Memory != nil {
		t.Fatalf("unread node status became metrics: %+v", unread.Metrics)
	}
	idle, _ := resourceFromPBSInstance(models.PBSInstance{Name: "pbs", Status: "online"})
	if idle.Metrics.CPU == nil || idle.Metrics.CPU.Percent != 0 {
		t.Fatalf("measured idle CPU was dropped: %+v", idle.Metrics)
	}
}
