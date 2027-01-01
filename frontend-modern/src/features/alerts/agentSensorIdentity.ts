// The alert resource ID of one native sensor or GPU, as the backend builds it
// (internal/alerts/host_native_sensor.go HostNativeSensorResourceID and
// host_gpu.go HostGPUResourceID):
// "agent:<host ID>/<kind>:<lower-case hex of the reported ID's UTF-8 bytes>".
// The hex form keeps IDs that differ only by case or punctuation apart.
const childResourceId = (hostId: string, kind: 'sensor' | 'gpu', childId: string): string => {
  const hex = Array.from(new TextEncoder().encode(childId), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
  return `agent:${hostId.trim() || 'unknown'}/${kind}:${hex}`;
};

// The host ID and reported ID a childResourceId encodes, or null when the ID
// is not that kind of resource.
const parseChildResourceId = (
  resourceId: string,
  kind: 'sensor' | 'gpu',
): { hostId: string; childId: string } | null => {
  const match = resourceId.match(/^agent:(.+)\/(sensor|gpu):((?:[0-9a-f]{2})+)$/);
  if (!match || match[2] !== kind) return null;
  const bytes = new Uint8Array(match[3].length / 2);
  for (let index = 0; index < bytes.length; index += 1) {
    bytes[index] = parseInt(match[3].slice(index * 2, index * 2 + 2), 16);
  }
  try {
    return {
      hostId: match[1],
      childId: new TextDecoder('utf-8', { fatal: true }).decode(bytes),
    };
  } catch {
    return null;
  }
};

export const agentSensorResourceId = (hostId: string, sensorId: string): string =>
  childResourceId(hostId, 'sensor', sensorId);

export const parseAgentSensorResourceId = (
  resourceId: string,
): { hostId: string; sensorId: string } | null => {
  const parsed = parseChildResourceId(resourceId, 'sensor');
  return parsed && { hostId: parsed.hostId, sensorId: parsed.childId };
};

export const agentGPUResourceId = (hostId: string, gpuId: string): string =>
  childResourceId(hostId, 'gpu', gpuId);

export const parseAgentGPUResourceId = (
  resourceId: string,
): { hostId: string; gpuId: string } | null => {
  const parsed = parseChildResourceId(resourceId, 'gpu');
  return parsed && { hostId: parsed.hostId, gpuId: parsed.childId };
};
