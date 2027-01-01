import type { HostGPUSensor, HostNativeSensor, HostSensorSummary } from '@/types/api';

const AGENT_SENSOR_RESOURCE_ID_PATTERN = /^agent:(.+)\/sensor:((?:[0-9a-f]{2})+)$/;

// The alert resource ID of one native sensor, as the backend builds it
// (internal/alerts/host_native_sensor.go HostNativeSensorResourceID):
// "agent:<host ID>/sensor:<lower-case hex of the sensor ID's UTF-8 bytes>".
// The hex form keeps sensor IDs that differ only by case or punctuation apart.
export const agentSensorResourceId = (hostId: string, sensorId: string): string => {
  const hex = Array.from(new TextEncoder().encode(sensorId), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
  return `agent:${hostId.trim() || 'unknown'}/sensor:${hex}`;
};

// The host ID and sensor ID an agentSensorResourceId encodes, or null when
// the ID is not a native sensor resource.
export const parseAgentSensorResourceId = (
  resourceId: string,
): { hostId: string; sensorId: string } | null => {
  const match = resourceId.match(AGENT_SENSOR_RESOURCE_ID_PATTERN);
  if (!match) return null;
  const bytes = new Uint8Array(match[2].length / 2);
  for (let index = 0; index < bytes.length; index += 1) {
    bytes[index] = parseInt(match[2].slice(index * 2, index * 2 + 2), 16);
  }
  try {
    return {
      hostId: match[1],
      sensorId: new TextDecoder('utf-8', { fatal: true }).decode(bytes),
    };
  } catch {
    return null;
  }
};

// Stands in for the lm-sensors chip name in the sensor ID of a GPU whose
// temperature the agent reads from nvidia-smi.
const GPU_SENSOR_CHIP = 'nvidia-smi';

// The sensor ID of one GPU, or null when it reports no ID to tie a limit to.
export const gpuTemperatureSensorId = (gpu: HostGPUSensor): string | null => {
  const id = (gpu.id ?? '').trim();
  return id ? `${GPU_SENSOR_CHIP}/${id}` : null;
};

const gpuTemperatureStatus = (value: number | undefined): HostNativeSensor['status'] =>
  typeof value === 'number' && value >= -55 && value <= 150 ? 'ok' : 'invalid';

// Every temperature sensor of a host that can carry its own limit: the
// lm-sensors temperatures, then each GPU read from nvidia-smi. Matches
// hostTemperatureSensors in internal/alerts/host_native_sensor.go.
export const agentTemperatureSensors = (
  sensors: HostSensorSummary | undefined,
): HostNativeSensor[] => {
  const result = (sensors?.native ?? []).filter((sensor) => sensor.kind === 'temperature');
  (sensors?.gpu ?? []).forEach((gpu) => {
    const sensorId = gpuTemperatureSensorId(gpu);
    if (!sensorId) return;
    const channel = `GPU ${gpu.id?.trim()}`;
    const name = gpu.name?.trim();
    result.push({
      id: sensorId,
      chip: GPU_SENSOR_CHIP,
      channel,
      label: name ? `${name} (${channel})` : channel,
      kind: 'temperature',
      unit: 'celsius',
      value: gpu.temperatureCelsius,
      status: gpuTemperatureStatus(gpu.temperatureCelsius),
    });
  });
  return result;
};
