//go:build pulse_lifecycle_fixture

package hostagent

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

type firstReportWitnessKey struct{}

type firstReportWitness struct {
	assemblyStart time.Time
	transportOnce sync.Once
}

// Fixture binary only. The initial process call owns this witness, including
// any primary send from its FIFO flush. Ticker and observer sends don't emit.
func withFirstReportWitness(ctx context.Context) context.Context {
	if os.Getenv("PULSE_TEST_FIRST_REPORT_PHASES") != "1" {
		return ctx
	}
	return context.WithValue(ctx, firstReportWitnessKey{}, new(firstReportWitness))
}

func markFirstReportPhase(ctx context.Context, phase firstReportPhase) {
	witness, ok := ctx.Value(firstReportWitnessKey{}).(*firstReportWitness)
	if !ok {
		return
	}
	emit := func() {
		now := time.Now()
		if phase == firstReportAssemblyEnter {
			witness.assemblyStart = now
		}
		// Bypass log levels and buffering so a stopped child leaves any
		// reached phases in its owned stderr pipe. Never log report data.
		_, _ = fmt.Fprintf(os.Stderr, "PULSE_TEST_FIRST_REPORT %s=%d\n", phase, now.UnixMilli())
	}
	if phase == firstReportTransportEnter {
		witness.transportOnce.Do(emit)
	} else {
		emit()
	}
}

// Use monotonic offsets from assembly entry so a wall-clock adjustment on
// the runner cannot turn a quick collector into a slow one.
func markFirstReportAssemblyStep(ctx context.Context, step firstReportPhase) {
	witness, ok := ctx.Value(firstReportWitnessKey{}).(*firstReportWitness)
	if !ok || witness.assemblyStart.IsZero() {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "PULSE_TEST_FIRST_REPORT_ASSEMBLY %s=%d\n", step, time.Since(witness.assemblyStart).Milliseconds())
}
