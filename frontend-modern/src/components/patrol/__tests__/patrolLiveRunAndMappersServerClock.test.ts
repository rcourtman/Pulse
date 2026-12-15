import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRoot } from 'solid-js';
import type { Resource } from '@/types/resource';
import { toNodeFromProxmox } from '@/components/Infrastructure/resourceDetailMappers';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';

const patrolMocks = vi.hoisted(() => ({
  getPatrolStatus: vi.fn(),
  getPatrolRunHistory: vi.fn(),
  getPatrolAutonomySettings: vi.fn(),
  triggerPatrolRun: vi.fn(),
  updatePatrolAutonomySettings: vi.fn(),
  createPatrolAutopilotAcknowledgement: vi.fn(),
  revokePatrolAutopilotAcknowledgement: vi.fn(),
}));

vi.mock('@/api/patrol', () => patrolMocks);
vi.mock('@/api/ai', () => ({
  AIAPI: {
    getSettings: vi.fn().mockResolvedValue({}),
    getModels: vi.fn().mockResolvedValue([]),
  },
}));
vi.mock('@/api/workflowPrompts', () => ({
  PULSE_OPERATIONS_LOOP_WORKFLOW_PROMPT_NAME: 'operations-loop',
  PULSE_PATROL_CONTROL_WORKFLOW_PROMPT_SURFACE: 'patrol-control',
  recordWorkflowPromptActivity: vi.fn(),
}));
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    patrolFindings: [],
    patrolPendingApprovals: [],
    intelligenceSummary: null,
    loadFindings: vi.fn(),
    loadPendingApprovals: vi.fn(),
    loadIntelligenceSummary: vi.fn(),
  },
}));
vi.mock('@/stores/aiRuntimeState', () => ({
  aiRuntimeSettings: () => ({ patrol_enabled: true }),
  loadAIRuntimeModels: vi.fn().mockResolvedValue(undefined),
  loadAIRuntimeSettings: vi.fn().mockResolvedValue(undefined),
  syncAIRuntimeSettings: vi.fn(),
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
    warning: vi.fn(),
  },
}));
vi.mock('@/hooks/usePatrolStream', () => ({
  usePatrolStream: () => ({
    isStreaming: () => true,
    content: () => '',
    phase: () => 'analyzing',
    tokens: () => 0,
    error: () => null,
    reset: vi.fn(),
  }),
}));

import { usePatrolIntelligenceState } from '@/features/patrol/usePatrolIntelligenceState';

describe('server-anchored live Patrol run and Proxmox node fallback timestamps', () => {
  afterEach(() => {
    resetServerClockOffset();
    vi.useRealTimers();
    vi.clearAllMocks();
  });

  it('anchors fallback toNodeFromProxmox lastSeen to live server wall time', () => {
    vi.useFakeTimers();
    const serverNowMs = Date.parse('2026-12-15T18:49:00.000Z');
    const skewedLocalMs = Date.parse('2026-12-15T19:49:00.000Z');
    vi.setSystemTime(skewedLocalMs);
    observeServerClockSample(serverNowMs, { responseReceivedAtMs: skewedLocalMs });

    const resource = {
      id: 'pve-node-1',
      name: 'pve1',
      type: 'node',
      status: 'online',
      lastSeen: Number.NaN,
      platformData: {
        proxmox: {
          nodeName: 'pve1',
          clusterName: 'prod',
        },
      },
    } as unknown as Resource;

    const node = toNodeFromProxmox(resource);
    expect(node?.lastSeen).toBe('2026-12-15T18:49:00.000Z');
  });

  it('anchors synthetic live Patrol run started_at to live server wall time under skewed clocks', () => {
    vi.useFakeTimers();
    const serverNowMs = Date.parse('2026-12-15T18:49:00.000Z');
    const slowLocalMs = Date.parse('2026-12-15T17:49:00.000Z');
    vi.setSystemTime(slowLocalMs);
    observeServerClockSample(serverNowMs, { responseReceivedAtMs: slowLocalMs });

    patrolMocks.getPatrolStatus.mockResolvedValue({ running: true, enabled: true });
    patrolMocks.getPatrolRunHistory.mockResolvedValue([]);
    patrolMocks.getPatrolAutonomySettings.mockResolvedValue({ level: 'monitor' });

    let liveStartedAt = '';
    createRoot((dispose) => {
      const state = usePatrolIntelligenceState();
      const liveRun = state.displayRunHistory().find((run) => run.id === '__live__');
      liveStartedAt = liveRun?.started_at ?? '';
      dispose();
    });

    expect(liveStartedAt).toBe('2026-12-15T18:49:00.000Z');
  });
});
