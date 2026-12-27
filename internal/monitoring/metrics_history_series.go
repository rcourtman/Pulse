package monitoring

import (
	"encoding/binary"
	"math"
	"math/bits"
	"slices"
	"time"
)

// historyBlockPoints is how many samples a series collects before it packs them.
// Fewer means more allocations to track, more means a longer unpacked tail.
const historyBlockPoints = 128

// historySeries keeps the samples of one metric, in the order they arrived.
//
// Every resource holds up to maxDataPoints samples for each of its metrics, so
// on a large estate these are most of the server's memory. The newest samples
// are plain points. Older ones are packed in blocks without losing anything:
// the metrics of one resource are nearly always sampled together, so their
// blocks share one list of times, and a value takes only the bytes in which it
// differs from the one before it.
type historySeries struct {
	packed []historyBlock
	// skipped counts the samples at the front of packed[0] that were dropped.
	skipped int
	// recent is empty only when the whole series is.
	recent []historyPoint
}

// historyBlock is never changed once it is built, so copies of a series and
// readers may share it.
type historyBlock struct {
	times  []int64 // Unix nanoseconds, may be shared with other series
	values []byte  // see packValues
}

func (s *historySeries) len() int {
	count := len(s.recent) - s.skipped
	for _, block := range s.packed {
		count += len(block.times)
	}
	return count
}

// at is the time of sample i.
func (s *historySeries) at(i int) int64 {
	i += s.skipped
	for _, block := range s.packed {
		if i < len(block.times) {
			return block.times[i]
		}
		i -= len(block.times)
	}
	return s.recent[i].at
}

func (s *historySeries) clone() historySeries {
	return historySeries{packed: slices.Clone(s.packed), skipped: s.skipped, recent: slices.Clone(s.recent)}
}

// add records a sample, or replaces the newest one if it has the same time.
func (s *historySeries) add(point historyPoint, times *historyTimes) {
	if n := len(s.recent); n > 0 {
		if s.recent[n-1].at == point.at {
			s.recent[n-1] = point
			return
		}
		// Pack here, not after the append below: the newest sample must
		// stay replaceable.
		if shared := times.matching(s.recent); shared != nil {
			s.pack(shared)
		} else if n >= historyBlockPoints {
			s.pack(times.add(s.recent))
		}
	}
	s.recent = append(s.recent, point)
}

func (s *historySeries) pack(times []int64) {
	s.packed = append(s.packed, historyBlock{times: times, values: packValues(s.recent)})
	s.recent = s.recent[:0]
}

// dropOldest forgets the first n samples.
func (s *historySeries) dropOldest(n int) {
	if n >= s.len() {
		*s = historySeries{}
		return
	}
	s.skipped += n
	blocks := 0
	for blocks < len(s.packed) && s.skipped >= len(s.packed[blocks].times) {
		s.skipped -= len(s.packed[blocks].times)
		blocks++
	}
	s.packed = slices.Delete(s.packed, 0, blocks)
	if len(s.packed) == 0 {
		s.packed = nil
		s.recent = slices.Delete(s.recent, 0, s.skipped)
		s.skipped = 0
	}
}

// dropExpired forgets the samples at the front whose time is not after cutoff.
// A late sample behind a retained one stays.
func (s *historySeries) dropExpired(cutoff int64) {
	expired, total := 0, s.len()
	for expired < total && s.at(expired) <= cutoff {
		expired++
	}
	if expired > 0 {
		s.dropOldest(expired)
	}
}

// count is how many samples lie within [from, to] inclusive.
func (s *historySeries) count(from, to int64) int {
	count, skip := 0, s.skipped
	for _, block := range s.packed {
		count += countTimes(block.times[skip:], from, to)
		skip = 0
	}
	for _, point := range s.recent {
		if point.at >= from && point.at <= to {
			count++
		}
	}
	return count
}

func countTimes(times []int64, from, to int64) int {
	count := 0
	for _, at := range times {
		if at >= from && at <= to {
			count++
		}
	}
	return count
}

// appendWithin adds the samples within [from, to] inclusive to dst. It keeps the
// stored order even when that is not chronological.
func (s *historySeries) appendWithin(dst []MetricPoint, from, to int64) []MetricPoint {
	skip := s.skipped
	for _, block := range s.packed {
		if countTimes(block.times[skip:], from, to) > 0 {
			dst = block.appendWithin(dst, skip, from, to)
		}
		skip = 0
	}
	for _, point := range s.recent {
		if point.at >= from && point.at <= to {
			dst = append(dst, point.metricPoint())
		}
	}
	return dst
}

func (b historyBlock) appendWithin(dst []MetricPoint, skip int, from, to int64) []MetricPoint {
	var value uint64
	packed := b.values
	for i, at := range b.times {
		value, packed = unpackValue(value, packed)
		if i >= skip && at >= from && at <= to {
			dst = append(dst, historyPoint{value: math.Float64frombits(value), at: at}.metricPoint())
		}
	}
	return dst
}

// packValues stores each value as the bytes in which its bits differ from the
// previous value: one byte that says how many there are and how many zero bytes
// follow them, then the differing bytes. A repeated value takes one byte.
func packValues(points []historyPoint) []byte {
	var buffer [historyBlockPoints * 9]byte
	packed := buffer[:0]
	previous := uint64(0)
	for _, point := range points {
		value := math.Float64bits(point.value)
		changed := value ^ previous
		previous = value
		if changed == 0 {
			packed = append(packed, 0)
			continue
		}
		zeros := bits.TrailingZeros64(changed) / 8
		changed >>= 8 * zeros
		size := (bits.Len64(changed) + 7) / 8
		packed = append(packed, byte(zeros<<4|size))
		for range size {
			packed = append(packed, byte(changed))
			changed >>= 8
		}
	}
	return slices.Clone(packed)
}

// unpackValue returns the bits of the next value and what is left to unpack.
func unpackValue(previous uint64, packed []byte) (uint64, []byte) {
	size, zeros := int(packed[0]&15), int(packed[0]>>4)
	packed = packed[1:]
	if size == 0 {
		return previous, packed
	}
	var changed uint64
	if len(packed) >= 8 {
		changed = binary.LittleEndian.Uint64(packed) & (math.MaxUint64 >> (64 - 8*size))
	} else {
		for i := size - 1; i >= 0; i-- {
			changed = changed<<8 | uint64(packed[i])
		}
	}
	return previous ^ changed<<(8*zeros), packed[size:]
}

// historyTimes remembers the last few lists of times that were packed, so the
// other metrics of the same resource can use the same list. There are a few
// because several resources can be recorded at once.
type historyTimes struct {
	lists [4][]int64
	next  int
}

// matching returns the packed times that equal those of points, or nil. A
// series that began later, or that dropped samples, matches the end of a list;
// packing it there keeps it in step with the others from then on.
func (t *historyTimes) matching(points []historyPoint) []int64 {
	// Too short a match would leave a series of tiny blocks.
	if len(points) < historyBlockPoints/2 {
		return nil
	}
	newest := points[len(points)-1].at
search:
	for _, times := range t.lists {
		if len(times) < len(points) || times[len(times)-1] != newest {
			continue
		}
		times = times[len(times)-len(points):]
		for i, point := range points {
			if times[i] != point.at {
				continue search
			}
		}
		return times
	}
	return nil
}

func (t *historyTimes) add(points []historyPoint) []int64 {
	times := make([]int64, len(points))
	for i, point := range points {
		times[i] = point.at
	}
	t.lists[t.next] = times
	t.next = (t.next + 1) % len(t.lists)
	return times
}

// afterCutoff turns "after cutoff" into an inclusive range.
func afterCutoff(cutoff time.Time) (from, to int64) {
	nanos := historyNanos(cutoff)
	if nanos == math.MaxInt64 {
		return math.MaxInt64, math.MinInt64 // Nothing is later.
	}
	return nanos + 1, math.MaxInt64
}
