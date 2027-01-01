package logging

import (
	"sync"
	"time"
)

var repeated = struct {
	sync.Mutex
	until map[string]time.Time
}{until: make(map[string]time.Time)}

// FirstWithin reports whether key has not been seen for the given time, and
// starts that time again if so. Use it for a message about a lasting problem
// that is met on every request or poll. Keys are shared by the whole process, so
// start each with the message it stands for. Add the error text, unless it varies
// each time, and a different problem is logged at once.
func FirstWithin(interval time.Duration, key string) bool {
	now := time.Now()
	repeated.Lock()
	defer repeated.Unlock()
	if now.Before(repeated.until[key]) {
		return false
	}
	for other, until := range repeated.until {
		if !now.Before(until) {
			delete(repeated.until, other)
		}
	}
	repeated.until[key] = now.Add(interval)
	return true
}
