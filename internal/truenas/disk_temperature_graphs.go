package truenas

import (
	"context"
	"errors"
	"strings"
	"time"
)

// diskTemperatureGraphListInterval bounds how often an appliance is asked which
// disk temperature graphs it has. Listing makes TrueNAS walk every graph and
// disk, so it must not run on every poll.
const diskTemperatureGraphListInterval = 15 * time.Minute

// diskTemperatureGraphs remembers which reporting graph holds each disk's
// temperature. TrueNAS SCALE 24.10 and earlier name the graph after the device
// ("sda"). Later releases use "sda | Type: HDD | Model: ... | Serial: ..."
// (#2346). An unknown name in a query makes TrueNAS drop every disk from the
// answer, so once the names are known only those are requested.
//
// The owning Client's rpcMu guards it.
type diskTemperatureGraphs struct {
	byDisk   map[string]string
	listedAt time.Time
	// answered reports that the listed names have returned readings since they
	// were listed. If they then stop, a disk was probably swapped.
	answered bool
}

func (g *diskTemperatureGraphs) listedRecently(now time.Time) bool {
	return !g.listedAt.IsZero() && now.Sub(g.listedAt) < diskTemperatureGraphListInterval
}

// graphFor returns the graph to request for a disk, or false when the appliance
// has said it holds no temperature graph for it.
func (g *diskTemperatureGraphs) graphFor(disk string) (string, bool) {
	if len(g.byDisk) == 0 {
		return disk, true
	}
	graph, ok := g.byDisk[disk]
	return graph, ok
}

// queryDiskTemperatures reads the disk temperature graph of each named disk and
// returns the answers identified by those disk names.
func (c *trueNASRPCClient) queryDiskTemperatures(ctx context.Context, graphs *diskTemperatureGraphs, disks []string, query map[string]any) ([]trueNASReportingGetDataResponse, error) {
	now := time.Now()
	known := len(graphs.byDisk) > 0

	var responses []trueNASReportingGetDataResponse
	missing := disks
	if !known || graphs.listedRecently(now) {
		var err error
		responses, err = c.getDiskTemperatureGraphs(ctx, "reporting.get_data", graphs, disks, query)
		if err != nil {
			return nil, err
		}
		readings := parseReportingDiskTemperatures(responses)
		missing = disksWithoutReading(disks, readings)
		if known && len(readings) > 0 {
			graphs.answered = true
			return responses, nil
		}
		if len(missing) == 0 || (graphs.listedRecently(now) && !graphs.answered) {
			return responses, nil
		}
	}

	previous := *graphs
	byDisk, err := c.listDiskTemperatureGraphs(ctx)
	if err != nil {
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) {
			return nil, err
		}
		// The appliance refused or lacks the listing. Keep what the names
		// already in use returned.
		byDisk = previous.byDisk
	}
	*graphs = diskTemperatureGraphs{byDisk: byDisk, listedAt: now}

	renamed := false
	for _, disk := range disks {
		before, hadGraph := previous.graphFor(disk)
		after, hasGraph := graphs.graphFor(disk)
		if before != after || hadGraph != hasGraph {
			renamed = true
			break
		}
	}
	alreadyAsked := !known || previous.listedRecently(now)
	if alreadyAsked && !renamed {
		return responses, nil
	}

	found, err := c.getDiskTemperatureGraphs(ctx, "reporting.get_data", graphs, missing, query)
	if err != nil {
		return nil, err
	}
	graphs.answered = len(parseReportingDiskTemperatures(found)) > 0
	return append(responses, found...), nil
}

// getDiskTemperatureGraphs reads disk temperature graphs with one reporting
// method and replaces each graph name in the answer with its disk name.
func (c *trueNASRPCClient) getDiskTemperatureGraphs(ctx context.Context, method string, graphs *diskTemperatureGraphs, disks []string, query map[string]any) ([]trueNASReportingGetDataResponse, error) {
	request := make([]map[string]any, 0, len(disks))
	diskByGraph := make(map[string]string, len(disks))
	for _, disk := range disks {
		graph, ok := graphs.graphFor(disk)
		if !ok {
			continue
		}
		request = append(request, map[string]any{"name": "disktemp", "identifier": graph})
		diskByGraph[graph] = disk
	}
	if len(request) == 0 {
		return nil, nil
	}
	responses, err := c.getReportingDataForMethod(ctx, method, request, query)
	if err != nil {
		return nil, err
	}
	for index := range responses {
		graph := readStringAny(map[string]any{"identifier": responses[index].Identifier}, "identifier")
		if disk, ok := diskByGraph[graph]; ok {
			responses[index].Identifier = disk
		}
	}
	return responses, nil
}

// listDiskTemperatureGraphs asks the appliance for its disk temperature graph
// names, keyed by the device name each one starts with.
func (c *trueNASRPCClient) listDiskTemperatureGraphs(ctx context.Context) (map[string]string, error) {
	var response []struct {
		Name        string   `json:"name"`
		Identifiers []string `json:"identifiers"`
	}
	params := []any{[]any{[]any{"name", "=", "disktemp"}}, map[string]any{}}
	if err := c.call(ctx, "reporting.netdata_graphs", params, &response); err != nil {
		return nil, err
	}
	byDisk := make(map[string]string)
	for _, graph := range response {
		if graph.Name != "disktemp" {
			continue
		}
		for _, identifier := range graph.Identifiers {
			disk, _, _ := strings.Cut(identifier, " | ")
			if disk = strings.TrimSpace(disk); disk != "" {
				byDisk[disk] = identifier
			}
		}
	}
	return byDisk, nil
}

func disksWithoutReading(disks []string, readings map[string]int) []string {
	missing := make([]string, 0, len(disks))
	for _, disk := range disks {
		if _, ok := readings[disk]; !ok {
			missing = append(missing, disk)
		}
	}
	return missing
}
