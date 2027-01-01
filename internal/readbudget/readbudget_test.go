package readbudget

import (
	"context"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"
)

const (
	pollTime    = 2 * time.Minute
	requestTime = time.Minute
	never       = time.Hour
)

// readParts reads parts that answer after the given times. It returns which
// ones answered, how many were read at once at most, and how long it took.
func readParts(times []time.Duration) (answered []bool, atOnce int, took time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), pollTime)
	defer cancel()
	answered = make([]bool, len(times))
	now := make(chan int, 1)
	now <- 0
	start := time.Now()
	Each(ctx, len(times), func(ctx context.Context, i int) {
		n := <-now + 1
		atOnce = max(atOnce, n)
		now <- n
		ctx, cancel := context.WithTimeout(ctx, requestTime)
		defer cancel()
		select {
		case <-time.After(times[i]):
			answered[i] = true
		case <-ctx.Done():
		}
		now <- <-now - 1
	})
	return answered, atOnce, time.Since(start)
}

// Whatever a plain loop can read within the poll must still be read. The
// answers together take at most 80% of it: the rest of the poll needs time too.
func TestEachReadsAllThatAPlainLoopCanRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for seed := range uint64(3000) {
			rng := rand.New(rand.NewPCG(seed, 1))
			times := make([]time.Duration, 1+rng.IntN(30))
			longest := time.Duration(1+rng.IntN(60)) * time.Second
			var total time.Duration
			for i := range times {
				times[i] = time.Duration(rng.Int64N(int64(longest)))
				total += times[i]
			}
			if total > pollTime*8/10 {
				continue
			}
			answered, _, took := readParts(times)
			for i := range answered {
				if !answered[i] {
					t.Fatalf("seed %d: part %d of %v was given up", seed, i, times)
				}
			}
			if took > total {
				t.Fatalf("seed %d: took %v, a plain loop takes %v", seed, took, total)
			}
		}
	})
}

func TestEachReadsOneAtATimeWhenNothingIsSlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		times := make([]time.Duration, 12)
		for i := range times {
			times[i] = 4 * time.Second
		}
		if _, atOnce, _ := readParts(times); atOnce != 1 {
			t.Errorf("%d reads at once, want 1", atOnce)
		}
	})
}

// Parts that never answer may not cost the others their reading, wherever they
// are in the list, nor the poll the time for what follows.
func TestEachLeavesTimeWhenPartsNeverAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, dead := range [][]int{{0}, {9}, {0, 1}, {3, 4, 5, 6}, {0, 1, 2, 3, 4, 5, 6, 7, 8}} {
			times := make([]time.Duration, 10)
			for i := range times {
				times[i] = 3 * time.Second
			}
			for _, i := range dead {
				times[i] = never
			}
			answered, _, took := readParts(times)
			for i := range answered {
				if answered[i] != (times[i] != never) {
					t.Errorf("dead %v: part %d answered = %v", dead, i, answered[i])
				}
			}
			if took > pollTime*3/4 {
				t.Errorf("dead %v: took %v of %v", dead, took, pollTime)
			}
		}
	})
}

func TestEachPassesAPanicToItsCaller(t *testing.T) {
	defer func() {
		if recover() != "broken" {
			t.Error("panic did not reach the caller")
		}
	}()
	Each(context.Background(), 2, func(_ context.Context, i int) {
		if i == 0 {
			panic("broken")
		}
	})
}
