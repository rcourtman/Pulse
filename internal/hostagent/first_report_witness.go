package hostagent

type firstReportPhase string

const (
	firstReportAssemblyEnter  firstReportPhase = "assembly_enter"
	firstReportAssemblyReturn firstReportPhase = "assembly_return"
	firstReportTransportEnter firstReportPhase = "transport_enter"
)
