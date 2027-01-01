package monitoring

import (
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/rs/zerolog/log"
)

// errPollPanic is what a read or poll that panicked reports. It can be shown on
// Connections, so the details go to the log only.
var errPollPanic = errors.New("the poll failed on an unexpected response: See Pulse logs for details")

func logRecoveredPanic(goroutineName string, recovered any) {
	log.Error().
		Str("goroutine", goroutineName).
		Interface("panic", recovered).
		Stack().
		Msg("Recovered from panic in monitoring goroutine")
}

// pollPanics carries a panic from the goroutines of a poll to the poll itself.
// A recover only sees its own goroutine, so without this a single response that
// trips a worker would end the whole server instead of failing that poll.
type pollPanics struct {
	once  sync.Once
	first string
}

// capture is deferred in each goroutine of the poll.
func (p *pollPanics) capture() {
	if recovered := recover(); recovered != nil {
		p.once.Do(func() { p.first = fmt.Sprintf("%v\n%s", recovered, debug.Stack()) })
	}
}

// rethrow continues the first panic, if any, in the goroutine of the poll. Call
// it once the captured goroutines are done, and before their results are used.
func (p *pollPanics) rethrow() {
	if p.first != "" {
		panic(p.first)
	}
}
