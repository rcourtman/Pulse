import { buildMetadataAPI, type ResourceMetadataRecord } from './metadataClient';

/** Mirrors MaxHostSensorHistory in internal/config/host_metadata.go. */
export const MAX_SENSOR_HISTORY = 6;

export interface SensorPreference {
  name?: string;
  history?: boolean;
}

/** Choices for native temperature sensors, keyed by sensor ID ("<chip>/<channel>"). */
export type SensorPreferences = Record<string, SensorPreference>;

export type AgentMetadata = ResourceMetadataRecord & {
  customDisplayName?: string;
  sensorPreferences?: SensorPreferences;
};

const agentMetadataAPI = buildMetadataAPI<AgentMetadata>('/api/agents/metadata');

export class AgentMetadataAPI {
  // Get metadata for a specific agent
  static async getMetadata(agentId: string): Promise<AgentMetadata> {
    return agentMetadataAPI.getMetadata(agentId);
  }

  // Get all agent metadata
  static async getAllMetadata(): Promise<Record<string, AgentMetadata>> {
    return agentMetadataAPI.getAllMetadata();
  }

  // Update metadata for an agent
  static async updateMetadata(
    agentId: string,
    metadata: Partial<AgentMetadata>,
  ): Promise<AgentMetadata> {
    return agentMetadataAPI.updateMetadata(agentId, metadata);
  }

  // Delete metadata for an agent
  static async deleteMetadata(agentId: string): Promise<void> {
    await agentMetadataAPI.deleteMetadata(agentId);
  }
}
