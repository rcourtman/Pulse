package truenas

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// CORE's RRD graphs are device-scoped. Ask the reporting catalogue for its
// identifiers, not disk serials or configured (possibly renamed) interfaces.
// Older REST bridges without the catalogue retain the unscoped compatibility
// request. Authentication, transport and malformed replies are never retried.
func (c *Client) legacyReportingGraphs(ctx context.Context) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var catalogue []struct {
		Name        string   `json:"name"`
		Identifiers []string `json:"identifiers"`
	}
	if err := c.getJSON(ctx, http.MethodGet, "/reporting/graphs", &catalogue); err != nil {
		if isAPIStatus(err, http.StatusNotFound) || isAPIStatus(err, http.StatusMethodNotAllowed) {
			return legacyRESTReportingGraphs(), nil
		}
		return nil, err
	}
	graphs := []map[string]any{
		reportingGraph("cpu", ""), reportingGraph("memory", ""),
		reportingGraph("arcsize", ""), reportingGraph("cputemp", ""),
	}
	// FreeBSD can expose both a whole disk and its GPT partitions in the
	// catalogue. Only exclude a child when the same catalogue names its
	// parent, never because a device returned no reading.
	var coreDisks map[string]bool
	version := c.TransportStatus().ApplianceVersion
	if supportsLegacyREST(version) && !strings.Contains(strings.ToUpper(version), "SCALE") {
		coreDisks = make(map[string]bool)
		for _, graph := range catalogue {
			if strings.EqualFold(strings.TrimSpace(graph.Name), "disk") {
				for _, identifier := range graph.Identifiers {
					coreDisks[strings.TrimSpace(identifier)] = true
				}
			}
		}
	}
	seen := make(map[string]bool)
	for _, graph := range catalogue {
		name := strings.ToLower(strings.TrimSpace(graph.Name))
		if name != "disk" && name != "interface" {
			continue
		}
		for _, identifier := range dedupeStrings(graph.Identifiers) {
			identifier = strings.TrimSpace(identifier)
			key := name + "\x00" + identifier
			if identifier == "" || seen[key] {
				continue
			}
			if name == "disk" && coreDisks != nil && isListedCOREPartition(identifier, coreDisks) {
				continue
			}
			seen[key] = true
			// Refuse an oversized catalogue, rather than silently publishing a
			// truncated host total or allowing an unbounded split retry loop.
			if len(graphs) >= 256 {
				return nil, fmt.Errorf("truenas reporting catalogue exceeds 256 graphs")
			}
			graphs = append(graphs, reportingGraph(name, identifier))
		}
	}
	return graphs, nil
}

func isListedCOREPartition(identifier string, disks map[string]bool) bool {
	separator := strings.LastIndexByte(identifier, 'p')
	return separator > 0 && disks[identifier[:separator]] &&
		allASCIIBytes(identifier[separator+1:], func(b byte) bool { return b >= '0' && b <= '9' })
}

func isAPIStatus(err error, status int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == status
}

func finiteReportingValues(values map[string]float64) map[string]float64 {
	for key, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			delete(values, key)
		}
	}
	return values
}

func reportingTimeColumn(legends []string) int {
	column := -1
	for i, legend := range legends {
		if strings.EqualFold(strings.TrimSpace(legend), "time") {
			if column >= 0 {
				return -1 // ambiguous clock
			}
			column = i
		}
	}
	return column
}

// Rows may carry their own time in a labelled column (SCALE 27) or as a
// leading element outside the legend. Otherwise timing must come from a
// valid native start/end/step envelope. Never guess from a metric value.
func reportingRow(response trueNASReportingGetDataResponse, index int) (time.Time, map[string]float64, bool) {
	raw := response.Data[index]
	if row, ok := raw.([]any); ok {
		if len(response.Legend) == 0 {
			return time.Time{}, nil, false
		}
		if len(row) == len(response.Legend) {
			if response.Step == 0 {
				column := reportingTimeColumn(response.Legend)
				if column < 0 {
					return time.Time{}, nil, false
				}
				timestamp, ok := parseReportingTimestampAny(row[column])
				if !ok || timestamp.Unix() <= 0 {
					return time.Time{}, nil, false
				}
				values := finiteReportingValues(extractReportingLegendFloatValues(row, response.Legend))
				delete(values, response.Legend[column])
				return timestamp, values, len(values) > 0
			}
			if response.Start <= 0 || response.End < response.Start || response.Step <= 0 ||
				int64(index) > (response.End-response.Start)/response.Step {
				return time.Time{}, nil, false
			}
			timestamp := time.Unix(response.Start+int64(index)*response.Step, 0).UTC()
			values := finiteReportingValues(extractReportingLegendFloatValues(row, response.Legend))
			return timestamp, values, len(values) > 0
		}
		if len(row) != len(response.Legend)+1 {
			return time.Time{}, nil, false
		}
	}
	timestamp, values, ok := parseReportingSeriesValues(raw, response.Legend)
	values = finiteReportingValues(values)
	return timestamp, values, ok && timestamp.Unix() > 0 && len(values) > 0
}

// Keep native History intact, but do not label an old RRD point as a current
// reading. Two returned steps allow the usual unfinished/null RRD bucket;
// older points stay available only through History. Never exceed the live
// query window even if a coarse/malformed step allows older buckets. Preserve
// row indices.
func liveReportingResponses(responses []trueNASReportingGetDataResponse, end int64) []trueNASReportingGetDataResponse {
	return liveReportingResponsesWithDiskWindow(responses, end, nil)
}

func (r trueNASReportingGetDataResponse) graphName() string {
	return strings.ToLower(strings.TrimSpace(r.Name))
}

func (r trueNASReportingGetDataResponse) graphIdentifier() string {
	return readStringAny(map[string]any{"identifier": r.Identifier}, "identifier")
}

// Collect CORE disk observations during the existing row decode. They do not
// change the freshness filter for the live disk rates or aligned host totals.
func liveReportingResponsesWithDiskWindow(responses []trueNASReportingGetDataResponse, end int64, window map[string]coreDiskRateCells) []trueNASReportingGetDataResponse {
	live := append([]trueNASReportingGetDataResponse(nil), responses...)
	var claimedDisks map[string]struct{}
	if window != nil {
		claimedDisks = make(map[string]struct{})
	}
	for i, response := range live {
		var device string
		if claimedDisks != nil && response.graphName() == "disk" {
			identifier := response.graphIdentifier()
			if _, seen := claimedDisks[identifier]; identifier != "" && !seen {
				// The live parser keeps the first graph for this identity. Claim
				// it before testing Step, so no later graph can supply a frame
				// for a compatibility reply even when its tail happens to match.
				claimedDisks[identifier] = struct{}{}
				device = identifier
			}
		}
		if response.Step <= 0 && (response.Step != 0 || reportingTimeColumn(response.Legend) < 0) {
			continue // timestamped legacy/modern compatibility payload
		}
		var cells coreDiskRateCells
		live[i].Data = append([]any(nil), response.Data...)
		for index := range response.Data {
			timestamp, values, ok := reportingRow(response, index)
			gap := end - timestamp.Unix()
			if device != "" && response.Step > 0 && ok && gap >= 0 && gap <= legacyRESTTelemetryWindowSeconds {
				cells.add(end, timestamp, values)
			}
			if !ok || timestamp.Unix() > end || gap > legacyRESTTelemetryWindowSeconds ||
				(response.Step > 0 && gap > response.Step && gap-response.Step > response.Step) {
				live[i].Data[index] = nil
			}
		}
		if device != "" && response.Step > 0 {
			window[device] = cells
		}
	}
	return live
}

func latestReportingValues(response trueNASReportingGetDataResponse) map[string]float64 {
	var latest time.Time
	var values map[string]float64
	for index := range response.Data {
		timestamp, row, ok := reportingRow(response, index)
		if ok && (values == nil || timestamp.After(latest)) {
			latest, values = timestamp, row
		}
	}
	return values
}

var coreCPUStates = []string{"interrupt", "system", "user", "nice", "idle"}
var coreMemoryClasses = []string{"memory-active_value", "memory-inactive_value", "memory-wired_value", "memory-laundry_value", "memory-free_value"}

func hasReportingLegends(legends, required []string) bool {
	present := make(map[string]bool, len(legends))
	for _, legend := range legends {
		present[normalizeTemperatureLegendLabel(legend)] = true
	}
	for _, legend := range required {
		if !present[normalizeTemperatureLegendLabel(legend)] {
			return false
		}
	}
	return true
}

// CORE stacks the CPU states for drawing: each one carries the ones before it,
// in the order of coreCPUStates. So nice is all busy time and idle is the total.
// An all-zero bucket is not 100% busy. Explicit usage=0 and a measured all-idle
// vector remain real zeros.
func reportingCPUPercent(values map[string]float64, legends []string) (float64, bool) {
	if !hasReportingLegends(legends, coreCPUStates) {
		return parseSystemCPUPercent(values)
	}
	var busy, total float64
	for _, state := range coreCPUStates {
		value, ok := pickReportingValue(values, state)
		if !ok || value < total {
			return 0, false
		}
		busy, total = total, value
	}
	if total <= 0 || math.IsInf(total, 0) {
		return 0, false
	}
	return busy / total * 100, true
}

// Five zero memory classes cannot describe physical RAM. Keep this native RRD
// empty-bucket sentinel distinct from a real zero-free reading with used pages.
func reportingMemoryRowValid(values map[string]float64, legends []string) bool {
	if !hasReportingLegends(legends, coreMemoryClasses) {
		// SCALE 25.04 and later graph only the available memory and fill a gap
		// in the series with 0, which would read as all memory in use.
		available, ok := pickReportingValue(values, "available")
		return !ok || available > 0 || len(values) != 1
	}
	var total float64
	for _, class := range coreMemoryClasses {
		value, ok := pickReportingValue(values, class)
		if !ok || value < 0 {
			return false
		}
		total += value
	}
	return total > 0 && !math.IsInf(total, 0)
}

const bytesPerMebibyte = 1 << 20

// SCALE 23.10 to 24.10 answer memory and arcsize with Netdata's own charts, in
// mebibytes. Only that memory graph splits RAM into these four columns, and it
// settles the unit of its ARC sibling, whose column name CORE shares in bytes.
var netdataMemoryClasses = []string{"free", "used", "cached", "buffers"}

func hasNetdataMemoryGraph(responses []trueNASReportingGetDataResponse) bool {
	for _, response := range responses {
		if response.graphName() == "memory" && hasReportingLegends(response.Legend, netdataMemoryClasses) {
			return true
		}
	}
	return false
}

// netdataARCBytes indexes the ARC size that came with a Netdata memory graph.
func netdataARCBytes(responses []trueNASReportingGetDataResponse) map[int64]float64 {
	arcAt := make(map[int64]float64)
	for _, response := range responses {
		if response.graphName() != "arcsize" {
			continue
		}
		for index := range response.Data {
			if timestamp, values, ok := reportingRow(response, index); ok {
				if value, ok := pickReportingValue(values, "arc_size"); ok && value >= 0 {
					arcAt[timestamp.Unix()] = value * bytesPerMebibyte
				}
			}
		}
	}
	return arcAt
}

// netdataMemoryBytes converts one row to available bytes. Netdata moves the ARC
// it can shrink from used to cached, while Pulse takes the ARC off whatever is
// not available. Leave it out here so it is taken off once, and the figure
// Pulse shows as used is Netdata's own.
func netdataMemoryBytes(values map[string]float64, arc float64) map[string]float64 {
	var total float64
	for _, class := range netdataMemoryClasses {
		value, ok := pickReportingValue(values, class)
		if !ok || value < 0 {
			return nil
		}
		total += value
	}
	if total <= 0 { // an empty bucket, not a machine without memory
		return nil
	}
	used, _ := pickReportingValue(values, "used")
	return map[string]float64{"available": max(0, (total-used)*bytesPerMebibyte-arc)}
}

// reportingInterfaceRate returns bytes per second. SCALE's Netdata graphs name
// the column received/sent and report kilobits; the RRD graphs of CORE and
// SCALE 22 name it rx/tx and report bits. Other spellings already say bytes.
func reportingInterfaceRate(values map[string]float64, kilobits, bits string, others ...string) (float64, bool) {
	value, ok := pickReportingValue(values, kilobits)
	if ok {
		value *= 1000.0 / 8
	} else if value, ok = pickReportingValue(values, bits); ok {
		value /= 8
	} else {
		value, ok = pickReportingValue(values, others...)
	}
	return value, ok && value >= 0
}

// TrueNAS reports a bridge, bond (lagg on CORE) or VLAN beside the ports it
// runs over, and gives them these names itself. Adding both counts the same
// traffic twice.
var stackedInterfaceName = regexp.MustCompile(`^(?:br|bridge|bond|lagg|vlan)[0-9]+$`)

func isStackedInterface(name string) bool {
	return stackedInterfaceName.MatchString(strings.TrimSpace(name))
}

func hasPortInterface(names []string) bool {
	for _, name := range names {
		if strings.TrimSpace(name) != "" && !isStackedInterface(name) {
			return true
		}
	}
	return false
}

// Sum only simultaneous observations of every returned device. Null/missing
// members are not zero, duplicate device replies are not additional traffic,
// and values are already rates: step is for time, not another division.
func sumReportingDevices(devices map[string][]TimeSeriesPoint) []TimeSeriesPoint {
	if len(devices) == 0 {
		return nil
	}
	var totals map[int64]float64
	for _, series := range devices {
		points := make(map[int64]float64, len(series))
		for _, point := range series {
			points[point.Timestamp.Unix()] = point.Value
		}
		if totals == nil {
			totals = points
			continue
		}
		for timestamp, total := range totals {
			value, ok := points[timestamp]
			if !ok {
				delete(totals, timestamp)
			} else {
				totals[timestamp] = total + value
			}
		}
	}
	timestamps := make([]int64, 0, len(totals))
	for timestamp := range totals {
		timestamps = append(timestamps, timestamp)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	points := make([]TimeSeriesPoint, 0, len(timestamps))
	for _, timestamp := range timestamps {
		if !math.IsInf(totals[timestamp], 0) {
			points = appendTimeSeriesPoint(points, time.Unix(timestamp, 0).UTC(), totals[timestamp])
		}
	}
	return points
}

// Bind device responses to the requested catalogue. A failed/omitted device
// graph remains an absent member, not a smaller apparently complete host sum.
func bindLegacyReportingResponses(graphs []map[string]any, responses []trueNASReportingGetDataResponse) []trueNASReportingGetDataResponse {
	byKey := make(map[string]trueNASReportingGetDataResponse)
	for _, response := range responses {
		name := strings.ToLower(strings.TrimSpace(response.Name))
		identifier := readStringAny(map[string]any{"identifier": response.Identifier}, "identifier")
		key := name + "\x00" + identifier
		if _, exists := byKey[key]; !exists {
			byKey[key] = response
		}
	}
	bound := make([]trueNASReportingGetDataResponse, 0, len(graphs))
	for _, graph := range graphs {
		name := readStringAny(graph, "name")
		identifier := readStringAny(graph, "identifier")
		response, ok := byKey[name+"\x00"+identifier]
		if !ok && identifier == "" {
			// SCALE names a graph that has no device after the graph itself.
			response, ok = byKey[name+"\x00"+name]
		}
		if !ok {
			response = trueNASReportingGetDataResponse{Name: name, Identifier: identifier}
		}
		bound = append(bound, response)
	}
	return bound
}

func systemTemperatureHistory(sensors map[string][]TimeSeriesPoint) []TimeSeriesPoint {
	at := make(map[int64]map[string]float64)
	for key, series := range sensors {
		for _, point := range series {
			timestamp := point.Timestamp.Unix()
			if at[timestamp] == nil {
				at[timestamp] = make(map[string]float64)
			}
			at[timestamp][key] = point.Value
		}
	}
	timestamps := make([]int64, 0, len(at))
	for timestamp := range at {
		timestamps = append(timestamps, timestamp)
	}
	sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
	var points []TimeSeriesPoint
	for _, timestamp := range timestamps {
		if value := maxTrueNASSystemTemperature(SystemInfo{TemperatureCelsius: at[timestamp]}); value != nil {
			points = appendTimeSeriesPoint(points, time.Unix(timestamp, 0).UTC(), *value)
		}
	}
	return points
}
