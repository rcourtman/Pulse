package spacedsave

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSaverSpacesSavesAndKeepsTheLastChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var value, saved, saves atomic.Int64
		saver := New(time.Minute, func() error {
			saved.Store(value.Load())
			saves.Add(1)
			return nil
		}, func(err error) { t.Errorf("unexpected error: %v", err) })
		change := func() {
			value.Add(1)
			saver.Changed()
		}

		change()
		synctest.Wait()
		if saves.Load() != 1 || saved.Load() != 1 {
			t.Fatalf("first change: %d saves of %d, want it saved at once", saves.Load(), saved.Load())
		}
		for range 100 {
			change()
			time.Sleep(100 * time.Millisecond)
		}
		if saves.Load() != 1 {
			t.Fatalf("saves within the interval = %d, want 1", saves.Load())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if saves.Load() != 2 || saved.Load() != 101 {
			t.Fatalf("after the interval: %d saves of %d, want 2 of 101", saves.Load(), saved.Load())
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if saves.Load() != 2 {
			t.Fatalf("saved again without a change")
		}
	})
}

func TestSaverFlushSavesWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var saves atomic.Int64
		fail := true
		saver := New(time.Minute, func() error {
			if fail {
				return errors.New("disk full")
			}
			saves.Add(1)
			return nil
		}, func(error) {})

		saver.Flush() // nothing to save
		saver.Changed()
		synctest.Wait()
		fail = false
		saver.Flush() // retries the failed save
		if saves.Load() != 1 {
			t.Fatalf("saves after a failure and a flush = %d, want 1", saves.Load())
		}
		saver.Changed()
		saver.Flush()
		if saves.Load() != 2 {
			t.Fatalf("a waiting change was not flushed")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if saves.Load() != 2 {
			t.Fatalf("the planned save ran although Flush had done it")
		}
	})
}

func TestSaverConcurrentChanges(t *testing.T) {
	var mu sync.Mutex
	var value, saved int
	saver := New(time.Millisecond, func() error {
		mu.Lock()
		defer mu.Unlock()
		saved = value
		return nil
	}, func(error) {})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i := range 500 {
				mu.Lock()
				value++
				mu.Unlock()
				saver.Changed()
				if i%100 == 0 {
					saver.Flush()
				}
			}
		})
	}
	wg.Wait()
	saver.Flush()
	if saved != 4000 {
		t.Fatalf("saved %d changes, want 4000", saved)
	}
}
