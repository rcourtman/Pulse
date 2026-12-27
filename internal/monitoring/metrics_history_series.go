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
	// packedLen counts the samples in packed, with the skipped ones.
	packedLen int
	// oldest is the time of the first sample.
	oldest int64
	// recent is empty only when the whole series is.
	recent []historyPoint
}

// historyBlock holds packed samples. Its values belong to this series alone.
type historyBlock struct {
	list   *historyTimeList // may be shared with other series of the same history
	first  int              // the block starts here in the list
	values []byte           // see packValues
}

func (b historyBlock) times() []int64 { return b.list.at[b.first:] }

// historyTimeList is the times of a block, in Unix nanoseconds.
type historyTimeList struct {
	at               []int64
	earliest, latest int64
	// users is never less than the number of blocks and historyTimes entries
	// that hold the list. At zero it can be filled again.
	users int
}

func (s *historySeries) len() int {
	return s.packedLen - s.skipped + len(s.recent)
}

// at is the time of sample i.
func (s *historySeries) at(i int) int64 {
	i += s.skipped
	for _, block := range s.packed {
		times := block.times()
		if i < len(times) {
			return times[i]
		}
		i -= len(times)
	}
	return s.recent[i].at
}

// clone copies everything, because a history fills the memory of blocks it
// drops again. lists maps the time lists copied so far, so that the series of a
// copied history share them as the original ones do.
func (s *historySeries) clone(lists map[*historyTimeList]*historyTimeList) historySeries {
	packed := slices.Clone(s.packed)
	for i := range packed {
		block := &packed[i]
		list := lists[block.list]
		if list == nil {
			list = &historyTimeList{at: slices.Clone(block.list.at), earliest: block.list.earliest, latest: block.list.latest}
			lists[block.list] = list
		}
		list.users++
		block.list, block.values = list, slices.Clone(block.values)
	}
	return historySeries{packed: packed, skipped: s.skipped, packedLen: s.packedLen, oldest: s.oldest, recent: slices.Clone(s.recent)}
}

// add records a sample, or replaces the newest one if it has the same time.
func (s *historySeries) add(point historyPoint, times *historyTimes) {
	if n := len(s.recent); n > 0 {
		if s.recent[n-1].at == point.at {
			s.recent[n-1] = point // The time, and so oldest, is the same.
			return
		}
		// Pack here, not after the append below: the newest sample must
		// stay replaceable.
		if shared, first := times.matching(s.recent); shared != nil {
			s.pack(times, shared, first)
		} else if n >= historyBlockPoints {
			s.pack(times, times.add(s.recent), 0)
		}
	} else {
		s.oldest = point.at
	}
	s.recent = append(s.recent, point)
}

func (s *historySeries) pack(times *historyTimes, list *historyTimeList, first int) {
	list.users++
	var buffer [historyBlockPoints * 9]byte
	values := times.keepValues(packValues(buffer[:0], s.recent))
	s.packed = append(s.packed, historyBlock{list: list, first: first, values: values})
	s.packedLen += len(s.recent)
	s.recent = s.recent[:0]
}

// dropOldest forgets the first n samples. Blocks that this empties are filled
// again through times, or left to the garbage collector if it is nil.
func (s *historySeries) dropOldest(n int, times *historyTimes) {
	if n >= s.len() {
		*s = historySeries{}
		return
	}
	s.skipped += n
	if len(s.packed) > 0 {
		// A full history drops one sample for each that it records.
		if times := s.packed[0].times(); s.skipped < len(times) {
			s.oldest = times[s.skipped]
			return
		}
	}
	blocks := 0
	for blocks < len(s.packed) {
		size := len(s.packed[blocks].times())
		if s.skipped < size {
			break
		}
		s.skipped -= size
		s.packedLen -= size
		times.recycle(s.packed[blocks])
		blocks++
	}
	if blocks > 0 {
		s.packed = slices.Delete(s.packed, 0, blocks)
	}
	if len(s.packed) == 0 {
		s.packed = nil
		s.recent = slices.Delete(s.recent, 0, s.skipped)
		s.skipped = 0
	}
	s.oldest = s.at(0)
}

// dropExpired forgets the samples at the front whose time is not after cutoff.
// A late sample behind a retained one stays.
func (s *historySeries) dropExpired(cutoff int64) {
	// Recording asks this for every sample, and nearly always nothing expired.
	if s.oldest > cutoff && len(s.recent) > 0 {
		return
	}
	expired, total := 0, s.len()
	for expired < total && s.at(expired) <= cutoff {
		expired++
	}
	if expired > 0 {
		s.dropOldest(expired, nil)
	}
}

// read returns the samples within [from, to] inclusive. It keeps the stored
// order even when that is not chronological. It counts before it allocates,
// because dense chart reads would otherwise grow and copy their result under
// the History read lock.
func (s *historySeries) read(from, to int64) []MetricPoint {
	count, skip := 0, s.skipped
	for _, block := range s.packed {
		if block.list.overlaps(from, to) {
			for _, at := range block.times()[skip:] {
				if at >= from && at <= to {
					count++
				}
			}
		}
		skip = 0
	}
	recent := s.recentFrom(from)
	for _, point := range recent {
		if point.at >= from && point.at <= to {
			count++
		}
	}
	points := make([]MetricPoint, 0, count)
	if count == 0 {
		return points
	}
	return s.appendWithin(points, recent, from, to)
}

// recentFrom leaves out the unpacked samples at the front that are too old, so
// that a read passes over them once.
func (s *historySeries) recentFrom(from int64) []historyPoint {
	first := 0
	for first < len(s.recent) && s.recent[first].at < from {
		first++
	}
	return s.recent[first:]
}

// appendWithin adds the samples within [from, to] inclusive to dst. recent is
// what recentFrom gave.
func (s *historySeries) appendWithin(dst []MetricPoint, recent []historyPoint, from, to int64) []MetricPoint {
	skip := s.skipped
	for _, block := range s.packed {
		if block.list.overlaps(from, to) {
			dst = block.appendWithin(dst, skip, from, to)
		}
		skip = 0
	}
	for _, point := range recent {
		if point.at >= from && point.at <= to {
			dst = append(dst, point.metricPoint())
		}
	}
	return dst
}

func (l *historyTimeList) overlaps(from, to int64) bool {
	return l.latest >= from && l.earliest <= to
}

func (b historyBlock) appendWithin(dst []MetricPoint, skip int, from, to int64) []MetricPoint {
	var value uint64
	packed := b.values
	for i, at := range b.times() {
		value, packed = unpackValue(value, packed)
		if i >= skip && at >= from && at <= to {
			dst = append(dst, historyPoint{value: math.Float64frombits(value), at: at}.metricPoint())
		}
	}
	return dst
}

// packValues adds the values to packed. It stores each value as the bytes in which its bits differ from the
// previous value: one byte that says how many there are and how many zero bytes
// follow them, then the differing bytes. A repeated value takes one byte.
func packValues(packed []byte, points []historyPoint) []byte {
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
	return packed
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

// maxSpareBlocks limits how many dropped blocks wait to be filled again. A
// full history drops one block for each that it packs.
const maxSpareBlocks = 64

// historyTimes remembers the last few lists of times that were packed, so the
// other metrics of the same resource can use the same list. There are a few
// because several resources can be recorded at once. It also keeps the memory
// of dropped blocks for the next ones.
type historyTimes struct {
	lists       [4]*historyTimeList
	newest      [4]int64 // the last time in each list
	next        int
	spareLists  []*historyTimeList
	spareValues [][]byte
}

// matching returns the packed list whose end equals the times of points, and
// where that end begins, or nil. A series that began later, or that dropped
// samples, matches the end of a list; packing it there keeps it in step with
// the others from then on.
func (t *historyTimes) matching(points []historyPoint) (*historyTimeList, int) {
	// Too short a match would leave a series of tiny blocks.
	if len(points) < historyBlockPoints/2 {
		return nil, 0
	}
	newest := points[len(points)-1].at
search:
	for i, list := range t.lists {
		// Nearly every sample gets here to find nothing, so look at the lists
		// themselves last.
		if t.newest[i] != newest || list == nil || len(list.at) < len(points) {
			continue
		}
		first := len(list.at) - len(points)
		times := list.at[first:]
		for i, point := range points {
			if times[i] != point.at {
				continue search
			}
		}
		return list, first
	}
	return nil, 0
}

func (t *historyTimes) add(points []historyPoint) *historyTimeList {
	var list *historyTimeList
	if last := len(t.spareLists) - 1; last >= 0 {
		list, t.spareLists[last] = t.spareLists[last], nil
		t.spareLists = t.spareLists[:last]
	} else {
		list = &historyTimeList{at: make([]int64, 0, len(points))}
	}
	list.at = list.at[:0]
	list.earliest, list.latest = math.MaxInt64, math.MinInt64
	for _, point := range points {
		list.at = append(list.at, point.at)
		list.earliest, list.latest = min(list.earliest, point.at), max(list.latest, point.at)
	}
	list.users = 1
	t.release(t.lists[t.next])
	t.lists[t.next], t.newest[t.next] = list, points[len(points)-1].at
	t.next = (t.next + 1) % len(t.lists)
	return list
}

func (t *historyTimes) release(list *historyTimeList) {
	if list == nil {
		return
	}
	if list.users--; list.users == 0 && len(t.spareLists) < maxSpareBlocks {
		t.spareLists = append(t.spareLists, list)
	}
}

// recycle takes the memory of a block that no series holds any more.
func (t *historyTimes) recycle(block historyBlock) {
	if t == nil {
		return
	}
	t.release(block.list)
	if len(t.spareValues) < maxSpareBlocks {
		t.spareValues = append(t.spareValues, block.values)
	} else {
		// Replace one, so that sizes nobody needs don't fill the list.
		t.spareValues[t.next] = block.values
	}
}

// keepValues copies packed values to memory of their own.
func (t *historyTimes) keepValues(packed []byte) []byte {
	for i, spare := range t.spareValues {
		// Too large a spare would waste what packing saves.
		if cap(spare) < len(packed) || cap(spare) > len(packed)+len(packed)/8+16 {
			continue
		}
		last := len(t.spareValues) - 1
		t.spareValues[i], t.spareValues[last] = t.spareValues[last], nil
		t.spareValues = t.spareValues[:last]
		return append(spare[:0], packed...)
	}
	return slices.Clone(packed)
}

// afterCutoff turns "after cutoff" into an inclusive range.
func afterCutoff(cutoff time.Time) (from, to int64) {
	nanos := historyNanos(cutoff)
	if nanos == math.MaxInt64 {
		return math.MaxInt64, math.MinInt64 // Nothing is later.
	}
	return nanos + 1, math.MaxInt64
}
