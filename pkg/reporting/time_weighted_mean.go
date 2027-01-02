package reporting

import "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"

// timeWeightedMean averages points by the time each one stands for. A long
// window holds daily or hourly buckets for its settled part and minute or raw
// points for the latest hours, so counting every point once would let the last
// hour outweigh weeks. A point stands for the shorter of the gaps to its
// neighbours, which keeps an outage from inflating the points beside it.
// fallback is returned when the spacing says nothing.
func timeWeightedMean(points []metrics.MetricPoint, fallback float64) float64 {
	if len(points) < 3 {
		return fallback
	}
	gap := func(i int) float64 { return points[i+1].Timestamp.Sub(points[i].Timestamp).Seconds() }
	width := func(i int) float64 { return min(gap(i-1), gap(i)) }

	// The first and last point have one neighbour, so they are no wider than it.
	first, last := width(1), width(len(points)-2)
	sum := points[0].Value*first + points[len(points)-1].Value*last
	total := first + last
	for i := 1; i < len(points)-1; i++ {
		sum += points[i].Value * width(i)
		total += width(i)
	}
	if total <= 0 {
		return fallback
	}
	return sum / total
}
