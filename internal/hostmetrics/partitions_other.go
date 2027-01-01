//go:build !darwin && !freebsd

package hostmetrics

import godisk "github.com/shirou/gopsutil/v4/disk"

var listPartitions = godisk.PartitionsWithContext
