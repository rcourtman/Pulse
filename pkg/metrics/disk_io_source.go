package metrics

// DiskIOAgentMetric marks stored disk rates that a VM's linked agent read
// instead of its platform. A point (always 1) shares the time of each such
// diskread and diskwrite point; a rate without one is the platform's. It is a
// label on those series, not a reading of its own.
const DiskIOAgentMetric = "diskio_agent"
