package hostagent

type firstReportPhase string

const (
	firstReportAssemblyEnter  firstReportPhase = "assembly_enter"
	firstReportAssemblyReturn firstReportPhase = "assembly_return"
	firstReportTransportEnter firstReportPhase = "transport_enter"
	firstReportMetrics        firstReportPhase = "metrics"
	firstReportLocalSensors   firstReportPhase = "local_sensors"
	firstReportTopology       firstReportPhase = "topology"
	firstReportSMART          firstReportPhase = "smart"
	firstReportPeerSensors    firstReportPhase = "peer_sensors"
	firstReportPackages       firstReportPhase = "packages"
	firstReportCleanup        firstReportPhase = "cleanup"
	firstReportFinalize       firstReportPhase = "finalize"
)
