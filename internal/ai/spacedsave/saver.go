// Package spacedsave spaces out saves of files that are always written whole.
package spacedsave

import (
	"sync"
	"time"
)

// Saver runs a save soon after the first change, then at most once per interval
// however many changes arrive. A change is never forgotten: one that comes too
// early waits for the next save, or for Flush.
type Saver struct {
	save     func() error
	onError  func(error)
	interval time.Duration

	running sync.Mutex // held while save runs

	mu       sync.Mutex
	unsaved  bool
	timer    *time.Timer // set while a save is planned
	finished time.Time
}

// New returns a Saver. save must take its own snapshot of the data, because it
// runs in the background.
func New(interval time.Duration, save func() error, onError func(error)) *Saver {
	return &Saver{save: save, onError: onError, interval: interval}
}

// Changed says that the data differs from the file. It never waits for a save.
func (s *Saver) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsaved = true
	if s.timer != nil {
		return
	}
	var wait time.Duration
	if !s.finished.IsZero() {
		wait = max(0, s.interval-time.Since(s.finished))
	}
	s.timer = time.AfterFunc(wait, s.run)
}

// Flush saves what isn't saved yet and waits for it.
func (s *Saver) Flush() {
	s.run()
}

func (s *Saver) run() {
	s.running.Lock()
	defer s.running.Unlock()

	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	unsaved := s.unsaved
	s.unsaved = false
	s.mu.Unlock()
	if !unsaved {
		return
	}

	err := s.save()

	s.mu.Lock()
	s.finished = time.Now()
	if err != nil {
		// The next change, or Flush, tries again.
		s.unsaved = true
	}
	s.mu.Unlock()
	if err != nil {
		s.onError(err)
	}
}
