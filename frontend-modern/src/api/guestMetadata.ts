// Guest Metadata API
import { buildMetadataAPI, type ResourceMetadataRecord } from './metadataClient';

export const GUEST_IGNORED_METRICS = ['cpu', 'memory', 'disk'] as const;
export type GuestIgnoredMetric = (typeof GUEST_IGNORED_METRICS)[number];

const GUEST_IGNORED_METRIC_SET = new Set<string>(GUEST_IGNORED_METRICS);

export function normalizeGuestIgnoredMetrics(raw?: readonly string[] | null): GuestIgnoredMetric[] {
  if (!Array.isArray(raw) || raw.length === 0) return [];
  const seen = new Set<GuestIgnoredMetric>();
  for (const entry of raw) {
    if (typeof entry !== 'string') continue;
    const normalized = entry.trim().toLowerCase();
    if (GUEST_IGNORED_METRIC_SET.has(normalized)) {
      seen.add(normalized as GuestIgnoredMetric);
    }
  }
  return [...seen].sort() as GuestIgnoredMetric[];
}

export interface GuestMetadata extends ResourceMetadataRecord {
  ignoredMetrics?: GuestIgnoredMetric[];
}

const guestMetadataAPI = buildMetadataAPI<GuestMetadata>('/api/guests/metadata');

export class GuestMetadataAPI {
  // Get metadata for a specific guest
  static async getMetadata(guestId: string): Promise<GuestMetadata> {
    return guestMetadataAPI.getMetadata(guestId);
  }

  // Get all guest metadata
  static async getAllMetadata(): Promise<Record<string, GuestMetadata>> {
    return guestMetadataAPI.getAllMetadata();
  }

  // Update metadata for a guest
  static async updateMetadata(
    guestId: string,
    metadata: Partial<GuestMetadata>,
  ): Promise<GuestMetadata> {
    return guestMetadataAPI.updateMetadata(guestId, metadata);
  }

  // Delete metadata for a guest
  static async deleteMetadata(guestId: string): Promise<void> {
    await guestMetadataAPI.deleteMetadata(guestId);
  }
}
