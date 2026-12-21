//go:build !pulse_lifecycle_fixture

package hostagent

import "context"

func withFirstReportWitness(ctx context.Context) context.Context    { return ctx }
func markFirstReportPhase(context.Context, firstReportPhase)        {}
func markFirstReportAssemblyStep(context.Context, firstReportPhase) {}
