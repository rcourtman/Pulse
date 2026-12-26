package hostagent

import (
	"encoding/json"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// A v5 server decodes plain JSON with a 256 KiB limit. Project the fields
// understood by that generation. A v6 inventory alone can exceed that budget.
// Leave the original intact for observers and for replay after re-upgrade.
func marshalV5Report(report agentshost.Report) ([]byte, error) {
	agent, host := report.Agent, report.Host
	agent.OperationReceiptVersion = 0
	agent.AppliedConfig = nil
	agent.Update = nil
	agent.Modules = nil
	agent.Privilege = nil
	host.APTChecksEnabled = nil
	host.KernelInventoryEnabled = false
	host.PackageUpdates = nil
	host.StorageCleanup = nil
	return json.Marshal(agentshost.Report{
		Agent:      agent,
		Host:       host,
		Metrics:    report.Metrics,
		Disks:      report.Disks,
		DiskIO:     report.DiskIO,
		Network:    report.Network,
		Sensors:    report.Sensors,
		RAID:       report.RAID,
		Ceph:       report.Ceph,
		Tags:       report.Tags,
		Timestamp:  report.Timestamp,
		SequenceID: report.SequenceID,
	})
}
