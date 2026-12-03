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

// Fixture binary only. The initial process call owns this witness, including
// any primary send from its FIFO flush. Ticker and observer sends don't emit.
func withFirstReportWitness(ctx context.Context) context.Context {
	if os.Getenv("PULSE_TEST_FIRST_REPORT_PHASES") != "1" {
		return ctx
	}
	return context.WithValue(ctx, firstReportWitnessKey{}, new(sync.Once))
}

func markFirstReportPhase(ctx context.Context, phase firstReportPhase) {
	transportOnce, ok := ctx.Value(firstReportWitnessKey{}).(*sync.Once)
	if !ok {
		return
	}
	emit := func() {
		// Bypass log levels and buffering so a stopped child leaves any
		// reached phases in its owned stderr pipe. Never log report data.
		_, _ = fmt.Fprintf(os.Stderr, "PULSE_TEST_FIRST_REPORT %s=%d\n", phase, time.Now().UnixMilli())
	}
	if phase == firstReportTransportEnter {
		transportOnce.Do(emit)
	} else {
		emit()
	}
}
