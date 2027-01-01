package alerts

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// hostGPUUtilizationMetric is the metric a GPU's utilization threshold judges.
// A GPU's temperature and memory use the "temperature" and "memory" metrics;
// its resource ID keeps both apart from the machine's own.
const hostGPUUtilizationMetric = "gpu"

func hostGPUResourcePrefix(hostID string) string {
	return hostResourceID(hostID) + "/gpu:"
}

// HostGPUResourceID is the alert resource ID of one GPU:
// "agent:<host ID>/gpu:<lower-case hex of the reported GPU ID's UTF-8 bytes>",
// encoded as HostNativeSensorResourceID encodes a sensor ID. The agent reports
// each GPU under its own ID (the nvidia-smi index), so identical cards in one
// machine keep separate limits and alerts.
func HostGPUResourceID(hostID, gpuID string) string {
	return hostGPUResourcePrefix(hostID) + hex.EncodeToString([]byte(gpuID))
}

func isHostGPUResourceID(resourceID string) bool {
	_, child, ok := strings.Cut(stripHostResourcePrefix(resourceID), "/")
	return ok && strings.HasPrefix(child, "gpu:")
}

// hostGPULabel names a GPU by its model, adding its ID when the model is
// unknown or the machine has more than one of it.
func hostGPULabel(gpu models.HostGPUSensor, reported []models.HostGPUSensor) string {
	name := strings.TrimSpace(gpu.Name)
	// "RTX 4090" says as much as nvidia-smi's "NVIDIA GeForce RTX 4090", and
	// leaves room for the GPU ID where an alert's resource name is cut short.
	short := strings.TrimPrefix(strings.TrimPrefix(name, "NVIDIA "), "GeForce ")
	if short == "" {
		return "GPU " + gpu.ID
	}
	for _, other := range reported {
		if other.ID != gpu.ID && strings.TrimSpace(other.Name) == name {
			return fmt.Sprintf("%s, GPU %s", short, gpu.ID)
		}
	}
	return short
}

// hostGPUReading keeps the readings within the ranges the GPU history accepts.
func hostGPUReading(gpu models.HostGPUSensor, reported []models.HostGPUSensor) hostOwnLimitReading {
	values := make(map[string]float64, 3)
	if temperature := gpu.TemperatureCelsius; temperature != nil && *temperature > 0 && *temperature <= 150 {
		values["temperature"] = *temperature
	}
	if utilization := gpu.UtilizationPercent; utilization != nil && *utilization >= 0 && *utilization <= 100 {
		values[hostGPUUtilizationMetric] = *utilization
	}
	if used, total := gpu.MemoryUsedBytes, gpu.MemoryTotalBytes; used != nil && total != nil && *used >= 0 && *total > 0 && *used <= *total {
		values["memory"] = float64(*used) / float64(*total) * 100
	}
	return hostOwnLimitReading{
		label:        hostGPULabel(gpu, reported),
		resourceType: hostGPUAlertResourceType,
		values:       values,
		metadata:     map[string]interface{}{"gpuId": gpu.ID, "gpuName": gpu.Name},
	}
}
