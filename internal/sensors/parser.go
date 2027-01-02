package sensors

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
)

// TemperatureData contains parsed temperature readings from sensors
type TemperatureData struct {
	CPUPackage float64            // Overall CPU package temperature
	CPUMax     float64            // Maximum CPU temperature
	Cores      map[string]float64 // Per-core temperatures (e.g., "Core 0": 45.0)
	NVMe       map[string]float64 // NVMe drive temperatures (e.g., "nvme0": 42.0)
	GPU        map[string]float64 // GPU temperatures (e.g., "amdgpu-pci-0400": 55.0)
	Fans       map[string]float64 // Fan speeds in RPM (e.g., "cpu_fan": 1200)
	Other      map[string]float64 // Other temperatures (DDR5, mobo, etc.)
	Native     []NativeSensor     // Every temperature and fan input, by stable chip/channel ID
	Available  bool               // Whether any temperature data was found
}

// Parse extracts temperature data from sensors -j JSON output
func Parse(jsonStr string) (*TemperatureData, error) {
	if strings.TrimSpace(jsonStr) == "" {
		return nil, fmt.Errorf("empty sensors output")
	}

	var sensorsData map[string]interface{}
	if err := json.Unmarshal([]byte(jsonStr), &sensorsData); err != nil {
		return nil, fmt.Errorf("failed to parse sensors JSON: %w", err)
	}

	data := &TemperatureData{
		Cores: make(map[string]float64),
		NVMe:  make(map[string]float64),
		GPU:   make(map[string]float64),
		Fans:  make(map[string]float64),
		Other: make(map[string]float64),
	}

	foundCPUChip := false
	nvmeTempsByChip := make(map[string]float64)

	chipTypeCounts := make(map[string]int)
	for chipName, chipData := range sensorsData {
		// The CPU sysfs fallback's collision suffix is synthetic, not a
		// second lm-sensors device. It must not rename the real chip's fan.
		if strings.HasPrefix(chipName, "cpu_thermal-virtual-0-sysfs-") {
			continue
		}
		if _, ok := chipData.(map[string]interface{}); ok {
			chipTypeCounts[legacySensorChipType(chipName)]++
		}
	}

	var cpuChips []string

	// Parse each sensor chip
	for chipName, chipData := range sensorsData {
		chipMap, ok := chipData.(map[string]interface{})
		if !ok {
			continue
		}

		chipLower := strings.ToLower(chipName)

		// Handle CPU temperature sensors
		if isCPUChip(chipLower) {
			foundCPUChip = true
			cpuChips = append(cpuChips, chipName)
		}

		// Handle NVMe temperature sensors
		if strings.Contains(chipLower, "nvme") {
			if tempVal, ok := extractNVMeCompositeTemp(chipMap); ok {
				nvmeTempsByChip[chipName] = tempVal
			}
		}

		// Handle GPU temperature sensors
		if strings.Contains(chipLower, "amdgpu") || strings.Contains(chipLower, "nouveau") {
			parseGPUTemps(chipName, chipMap, data)
		}

		// Parse all fans and other temperatures from every chip
		chipType := legacySensorChipType(chipName)
		keyPrefix := chipType + "_"
		if chipTypeCounts[chipType] > 1 {
			// Qualify every sibling, even when some readings are unavailable.
			// Never leave the formerly ambiguous key assigned to one sibling.
			keyPrefix = chipName + "/"
		}
		parseFansAndOther(chipName, keyPrefix, chipMap, data)

		data.Native = append(data.Native, collectNativeSensors(chipName, chipMap)...)
	}
	data.Native = sortAndBoundNativeSensors(data.Native)
	parseCPUChips(cpuChips, sensorsData, data)

	// If we got CPU temps, calculate max from cores if package not available
	if data.CPUPackage == 0 && len(data.Cores) > 0 {
		for _, temp := range data.Cores {
			if temp > data.CPUMax {
				data.CPUMax = temp
			}
		}
		// Use max core temp as package temp if not available
		data.CPUPackage = data.CPUMax
	}

	if len(nvmeTempsByChip) > 0 {
		chips := make([]string, 0, len(nvmeTempsByChip))
		for chip := range nvmeTempsByChip {
			chips = append(chips, chip)
		}
		sort.Strings(chips)
		for i, chip := range chips {
			normalizedName := fmt.Sprintf("nvme%d", i)
			data.NVMe[normalizedName] = nvmeTempsByChip[chip]
			log.Debug().
				Str("chip", chip).
				Str("normalizedName", normalizedName).
				Float64("temp", nvmeTempsByChip[chip]).
				Msg("Found NVMe temperature")
		}
	}

	data.Available = foundCPUChip || len(data.NVMe) > 0 || len(data.GPU) > 0 || len(data.Fans) > 0 || len(data.Other) > 0

	log.Debug().
		Bool("available", data.Available).
		Float64("cpuPackage", data.CPUPackage).
		Float64("cpuMax", data.CPUMax).
		Int("coreCount", len(data.Cores)).
		Int("nvmeCount", len(data.NVMe)).
		Int("gpuCount", len(data.GPU)).
		Int("fanCount", len(data.Fans)).
		Int("otherCount", len(data.Other)).
		Msg("Parsed temperature data")

	return data, nil
}

func isCPUChip(chipLower string) bool {
	cpuChips := []string{
		"coretemp", "k10temp", "zenpower", "k8temp", "acpitz",
		"it87", "nct6687", "nct6775", "nct6776", "nct6779",
		"nct6791", "nct6792", "nct6793", "nct6795", "nct6796",
		"nct6797", "nct6798", "w83627", "f71882",
		"cpu_thermal", "rp1_adc", "rpitemp", "armada_thermal",
	}

	for _, chip := range cpuChips {
		if strings.Contains(chipLower, chip) {
			return true
		}
	}
	return false
}

// cpuChipRank orders chips by how directly they measure the CPU: its own
// sensor, then the socket input of a Super I/O chip, then a board-level zone.
func cpuChipRank(chipName string) int {
	chipLower := strings.ToLower(chipName)
	for _, chip := range []string{
		"coretemp", "k10temp", "zenpower", "k8temp",
		"cpu_thermal", "rpitemp", "armada_thermal",
	} {
		if strings.Contains(chipLower, chip) {
			return 0
		}
	}
	if strings.Contains(chipLower, "acpitz") || strings.Contains(chipLower, "rp1_adc") {
		return 2
	}
	return 1
}

// parseCPUChips reads the CPU temperature from the most direct chips that have
// one. A Super I/O chip's CPU input is often unconnected and reads far off, so
// it must not replace the CPU's own sensor. The order is fixed because map
// order would make the reading jump between chips from one report to the next.
func parseCPUChips(chips []string, sensorsData map[string]interface{}, data *TemperatureData) {
	sort.Slice(chips, func(i, j int) bool {
		if a, b := cpuChipRank(chips[i]), cpuChipRank(chips[j]); a != b {
			return a < b
		}
		return chips[i] < chips[j]
	})
	for i, chip := range chips {
		if i > 0 && cpuChipRank(chip) != cpuChipRank(chips[i-1]) && (data.CPUPackage > 0 || len(data.Cores) > 0) {
			return
		}
		if chipMap, ok := sensorsData[chip].(map[string]interface{}); ok {
			parseCPUTemps(chipMap, data)
		}
	}
}

func parseCPUTemps(chipMap map[string]interface{}, data *TemperatureData) {
	foundPackageTemp := false
	var chipletTemps []float64
	var genericTemp float64 // For chips that only report temp1

	sensorNames := make([]string, 0, len(chipMap))
	for sensorName := range chipMap {
		sensorNames = append(sensorNames, sensorName)
	}
	sort.Strings(sensorNames)

	for _, sensorName := range sensorNames {
		sensorMap, ok := chipMap[sensorName].(map[string]interface{})
		if !ok {
			continue
		}

		sensorNameLower := strings.ToLower(sensorName)
		if ControlTempSuperseded(sensorName, chipMap) {
			continue
		}

		// Look for Package id (Intel) or Tdie/Tctl (AMD)
		if strings.Contains(sensorName, "Package id") ||
			strings.Contains(sensorName, "Tdie") ||
			strings.Contains(sensorNameLower, "tctl") {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) {
				// Each socket is a chip of its own: report the hottest.
				data.CPUPackage = math.Max(data.CPUPackage, tempVal)
				foundPackageTemp = true
				if tempVal > data.CPUMax {
					data.CPUMax = tempVal
				}
			}
		}

		// Capture generic temp1 for chips like cpu_thermal (RPi, ARM SoCs)
		// that don't have labeled sensors
		if sensorNameLower == "temp1" {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) && tempVal > 0 && tempVal < 150 {
				genericTemp = tempVal
			}
		}

		// Look for AMD chiplet temperatures
		if strings.HasPrefix(sensorName, "Tccd") {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) && tempVal > 0 {
				chipletTemps = append(chipletTemps, tempVal)
				if tempVal > data.CPUMax {
					data.CPUMax = tempVal
				}
			}
		}

		// Look for SuperIO chip CPU temperature fields
		if strings.Contains(sensorNameLower, "cputin") ||
			strings.Contains(sensorNameLower, "cpu temperature") ||
			(strings.Contains(sensorNameLower, "temp") && strings.Contains(sensorNameLower, "cpu")) {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) && tempVal > 0 {
				if !foundPackageTemp && data.CPUPackage == 0 {
					data.CPUPackage = tempVal
					foundPackageTemp = true
				}
				if tempVal > data.CPUMax {
					data.CPUMax = tempVal
				}
			}
		}

		// Look for individual core temperatures
		if strings.Contains(sensorName, "Core ") {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) {
				// Sockets number their cores alike.
				if known, exists := data.Cores[sensorName]; !exists || tempVal > known {
					data.Cores[sensorName] = tempVal
				}
				if tempVal > data.CPUMax {
					data.CPUMax = tempVal
				}
			}
		}
	}

	// If no package temp but we have chiplet temps, use highest chiplet
	if !foundPackageTemp && len(chipletTemps) > 0 {
		for _, temp := range chipletTemps {
			if temp > data.CPUPackage {
				data.CPUPackage = temp
			}
		}
	}

	// Fallback: use generic temp1 for chips like cpu_thermal (RPi, ARM SoCs)
	if !foundPackageTemp && data.CPUPackage == 0 && genericTemp > 0 {
		data.CPUPackage = genericTemp
		if genericTemp > data.CPUMax {
			data.CPUMax = genericTemp
		}
	}
}

// ControlTempSuperseded reports whether sensorName is AMD's Tctl on a chip that
// also reads Tdie. Tctl drives the fans and can sit well above the real
// temperature; k10temp exposes the measured value as Tdie on the processors
// where the two differ.
func ControlTempSuperseded(sensorName string, chipMap map[string]interface{}) bool {
	if !strings.EqualFold(strings.TrimSpace(sensorName), "Tctl") {
		return false
	}
	measured, ok := chipMap["Tdie"].(map[string]interface{})
	if !ok {
		return false
	}
	temp := ExtractTempInput(measured)
	return !math.IsNaN(temp) && temp > 0
}

func extractNVMeCompositeTemp(chipMap map[string]interface{}) (float64, bool) {
	for sensorName, sensorData := range chipMap {
		sensorMap, ok := sensorData.(map[string]interface{})
		if !ok {
			continue
		}

		// Look for Composite temperature (main NVMe temp)
		if strings.Contains(sensorName, "Composite") {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) && tempVal > 0 {
				return tempVal, true
			}
		}
	}
	return 0, false
}

func parseGPUTemps(chipName string, chipMap map[string]interface{}, data *TemperatureData) {
	for sensorName, sensorData := range chipMap {
		sensorMap, ok := sensorData.(map[string]interface{})
		if !ok {
			continue
		}

		sensorNameLower := strings.ToLower(sensorName)

		// Look for GPU temperature fields
		if strings.Contains(sensorNameLower, "edge") ||
			strings.Contains(sensorNameLower, "junction") ||
			strings.Contains(sensorNameLower, "mem") ||
			strings.Contains(sensorNameLower, "temp1") {
			if tempVal := ExtractTempInput(sensorMap); !math.IsNaN(tempVal) {
				// Use sensor name as key (e.g., "edge", "junction")
				key := fmt.Sprintf("%s_%s", chipName, sensorName)
				data.GPU[key] = tempVal
				log.Debug().
					Str("chip", chipName).
					Str("sensor", sensorName).
					Float64("temp", tempVal).
					Msg("Found GPU temperature")
			}
		}
	}
}

// ExtractTempInput returns the reading in a sensor chip entry in Celsius, or NaN
// when it has none.
func ExtractTempInput(sensorMap map[string]interface{}) float64 {
	// Look for temp*_input field (the actual temperature reading)
	for key, value := range sensorMap {
		if IsTemperatureInput(key) {
			switch v := value.(type) {
			case float64:
				return normalizeTemperatureValue(v)
			case int:
				return normalizeTemperatureValue(float64(v))
			case string:
				if parsed, ok := parseStringTemperature(v); ok {
					return parsed
				}
			}
		}
	}
	return math.NaN()
}

func normalizeTemperatureValue(value float64) float64 {
	// Some sensor backends report temperatures in millidegrees (e.g. 42000).
	// Convert only when magnitude strongly indicates millidegrees.
	if math.Abs(value) >= 1000 {
		return value / 1000.0
	}
	return value
}

// parseStringTemperature parses numeric string temperature values.
// It preserves normal degree values (e.g., "45.0", "+45.0C") and only converts
// probable millidegree values (e.g., "42000") down to degrees.
func parseStringTemperature(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}

	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		// Fall back to parsing numeric prefixes such as "+45.0°C".
		if _, scanErr := fmt.Sscanf(value, "%f", &parsed); scanErr != nil {
			return 0, false
		}
	}

	// "nan" and "inf" parse as numbers but are not readings.
	if math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0, false
	}

	return normalizeTemperatureValue(parsed), true
}

// parseFansAndOther extracts fan speeds and other temperature readings from a sensor chip.
// This captures DDR5/RAM temps, motherboard temps, additional NVMe sensors, fan speeds, etc.
func parseFansAndOther(chipName, keyPrefix string, chipMap map[string]interface{}, data *TemperatureData) {
	chipLower := strings.ToLower(chipName)

	for sensorName, sensorData := range chipMap {
		sensorMap, ok := sensorData.(map[string]interface{})
		if !ok {
			continue
		}

		sensorNameLower := strings.ToLower(sensorName)

		// Extract fan speeds (fan*_input fields report RPM)
		for key, value := range sensorMap {
			keyLower := strings.ToLower(key)

			// Fan speed readings end in _input and are under fan* sensors
			if strings.HasPrefix(keyLower, "fan") && strings.HasSuffix(keyLower, "_input") {
				rpm := extractNumericValue(value)
				if rpm > 0 {
					data.Fans[keyPrefix+normalizeSensorLabel(sensorNameLower)] = rpm
					log.Debug().
						Str("chip", chipName).
						Str("sensor", sensorName).
						Float64("rpm", rpm).
						Msg("Found fan speed")
				}
			}
		}

		// Skip sensors we've already handled in specific parsers
		if isCPUChip(chipLower) {
			// Skip CPU temps - already handled
			if strings.Contains(sensorName, "Package") ||
				strings.Contains(sensorName, "Core ") ||
				strings.Contains(sensorNameLower, "tdie") ||
				strings.Contains(sensorNameLower, "tctl") ||
				strings.HasPrefix(sensorName, "Tccd") ||
				strings.Contains(sensorNameLower, "cputin") {
				continue
			}
		}

		if strings.Contains(chipLower, "nvme") && strings.Contains(sensorName, "Composite") {
			continue // Already handled
		}

		if (strings.Contains(chipLower, "amdgpu") || strings.Contains(chipLower, "nouveau")) &&
			(strings.Contains(sensorNameLower, "edge") ||
				strings.Contains(sensorNameLower, "junction") ||
				strings.Contains(sensorNameLower, "mem")) {
			continue // Already handled as GPU temps
		}

		// Extract other temperature readings (DDR5, motherboard, etc.)
		tempVal := ExtractTempInput(sensorMap)
		if !math.IsNaN(tempVal) && tempVal > 0 && tempVal < 150 { // Sanity check: 0-150°C range
			sensorKey := keyPrefix + normalizeSensorLabel(sensorNameLower)
			// The legacy map exposes one reading per normalized label per chip.
			if _, exists := data.Other[sensorKey]; !exists {
				data.Other[sensorKey] = tempVal
				log.Debug().
					Str("chip", chipName).
					Str("sensor", sensorName).
					Float64("temp", tempVal).
					Msg("Found other temperature")
			}
		}
	}
}

// legacySensorChipType is the prefix used in the legacy map for a single chip
// of one type, e.g. "nct6687-isa-0a20" -> "nct6687".
func legacySensorChipType(chipName string) string {
	if idx := strings.Index(chipName, "-"); idx > 0 {
		chipName = chipName[:idx]
	}
	return strings.ToLower(chipName)
}

func normalizeSensorLabel(lowerLabel string) string {
	return strings.ReplaceAll(strings.ReplaceAll(lowerLabel, " ", "_"), "-", "_")
}

// extractNumericValue extracts a numeric value from an interface{}
func extractNumericValue(value interface{}) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}
