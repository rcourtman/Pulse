import { cleanup, fireEvent, render, renderHook, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ApprovalRequest } from '@/api/ai';
import type { Connection } from '@/api/connections';
import { ConnectionsAPI } from '@/api/connections';
import { NodesAPI } from '@/api/nodes';
import type { PatrolRunRecord, PatrolStatus } from '@/api/patrol';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import {
  agentAttachmentProblem,
  connectionLastActivityText,
  lastActivityTextFromLastSeen,
} from '@/components/Settings/connectionsTableModel';
import { collectInfrastructureAgentDoctorTargets } from '@/components/Settings/infrastructureAgentUpdateCommandsModel';
import { useConnectionsLedger } from '@/components/Settings/useConnectionsLedger';
import { getGuestDrawerBackupPresentation } from '@/components/Workloads/guestDrawerModel';
import { ApprovalBanner } from '@/components/patrol/ApprovalBanner';
import { CountdownTimer } from '@/components/patrol/CountdownTimer';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import {
  classifyPatrolFindingWorkType,
  getFindingPatrolWorkflowPresentation,
  getPatrolFindingActionableState,
  getPatrolWorkTypeComposition,
  hasPendingInvestigationFixApproval,
} from '@/utils/aiFindingPresentation';
import { getApprovalExpiryStatusLabel } from '@/utils/approvalRiskPresentation';
import { isLivePendingApproval } from '@/utils/approvalState';
import { getPatrolRunCoverage } from '@/utils/patrolSummaryPresentation';
import {
  getServerNow,
  observeServerClockSample,
  resetServerClockOffset,
} from '@/utils/relativeTimeClock';

import {
  getMonitorContextPatrolProtectionPosture,
  getPatrolWorkspaceWorkGroups,
  isPatrolCoverageStale,
  resolvePatrolCheckReadinessState,
} from '../patrolControlPresentation';

const apiMocks = vi.hoisted(() => ({
  apiFetchJSON: vi.fn(),
  connectionsList: vi.fn(),
}));

vi.mock('@/utils/apiClient', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/utils/apiClient')>()),
  apiFetchJSON: apiMocks.apiFetchJSON,
}));

vi.mock('@/api/connections', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/connections')>();
  return {
    ...actual,
    ConnectionsAPI: {
      ...actual.ConnectionsAPI,
      list: apiMocks.connectionsList,
    },
  };
});

const [mockPendingApprovals, setMockPendingApprovals] = createSignal<ApprovalRequest[]>([]);

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get patrolPendingApprovals() {
      return mockPendingApprovals();
    },
    approvalsError: null,
    approvalsLoading: false,
    loadPendingApprovals: vi.fn(),
  },
}));

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; class?: string; children?: unknown }) => (
    <a href={props.href} class={props.class}>
      {props.children as string}
    </a>
  ),
}));

const SERVER_NOW_MS = Date.parse('2026-12-15T18:49:12.000Z');
const ONE_HOUR_MS = 60 * 60 * 1000;

const formatLocalInput = (ms: number): string => {
  const date = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
};

describe('server-clock anchoring for Patrol, Approvals, Connections, Proxmox setup, and Maintenance', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    resetServerClockOffset();
    apiMocks.apiFetchJSON.mockReset();
    apiMocks.connectionsList.mockReset();
    setMockPendingApprovals([]);
  });

  afterEach(() => {
    cleanup();
    resetServerClockOffset();
    vi.useRealTimers();
  });

  it('validates Proxmox setup command expiry against live server wall time under +1h browser skew', async () => {
    vi.setSystemTime(SERVER_NOW_MS + ONE_HOUR_MS);
    observeServerClockSample(SERVER_NOW_MS);

    const validExpiresUnix = Math.floor((SERVER_NOW_MS + 10 * 60 * 1000) / 1000);
    apiMocks.apiFetchJSON.mockResolvedValueOnce({
      type: 'pve',
      host: 'https://pve1.lan:8006',
      url: 'https://pulse.lan/setup?token=abc',
      downloadURL: 'https://pulse.lan/api/setup-script?id=1',
      scriptFileName: 'pulse-setup.sh',
      command: 'curl -fsSL https://pulse.lan/setup | bash',
      commandWithEnv: 'PULSE_TOKEN=1 curl -fsSL https://pulse.lan/setup | bash',
      setupToken: 'setup-secret-token',
      expires: validExpiresUnix,
      tokenHint: 'abcd...1234',
    });

    const result = await NodesAPI.getProxmoxSetupCommand({
      type: 'pve',
      host: 'https://pve1.lan:8006',
      backupPerms: true,
    });
    expect(result.expires).toBe(validExpiresUnix);

    const expiredUnix = Math.floor((SERVER_NOW_MS - 30 * 1000) / 1000);
    apiMocks.apiFetchJSON.mockResolvedValueOnce({
      type: 'pve',
      host: 'https://pve1.lan:8006',
      url: 'https://pulse.lan/setup?token=abc',
      downloadURL: 'https://pulse.lan/api/setup-script?id=2',
      scriptFileName: 'pulse-setup.sh',
      command: 'curl -fsSL https://pulse.lan/setup | bash',
      commandWithEnv: 'PULSE_TOKEN=1 curl -fsSL https://pulse.lan/setup | bash',
      setupToken: 'setup-secret-token',
      expires: expiredUnix,
      tokenHint: 'abcd...1234',
    });

    await expect(
      NodesAPI.getProxmoxSetupCommand({
        type: 'pve',
        host: 'https://pve1.lan:8006',
        backupPerms: true,
      }),
    ).rejects.toThrow('Invalid Proxmox setup response expiry');
  });

  it('anchors Connections activity ages and useConnectionsLedger rows to live server wall time', async () => {
    vi.setSystemTime(SERVER_NOW_MS + ONE_HOUR_MS);
    const twelveSecAgo = new Date(SERVER_NOW_MS - 12 * 1000).toISOString();
    const staleThreeMinAgo = new Date(SERVER_NOW_MS - 3 * 60 * 1000).toISOString();

    const connection: Connection = {
      id: 'pve-prod',
      type: 'pve',
      name: 'pve1.lan',
      address: 'https://pve1.lan:8006',
      state: 'active',
      stateReason: '',
      enabled: true,
      surfaces: ['proxmox'],
      scope: { vms: true },
      lastSeen: twelveSecAgo,
      lastError: null,
      source: 'manual',
      capabilities: { supportsPause: true, supportsScope: true, supportsTest: true },
    };

    const staleAgent: Connection = {
      ...connection,
      id: 'agent-1',
      type: 'agent',
      name: 'app-db-01',
      state: 'stale',
      lastSeen: staleThreeMinAgo,
    };

    apiMocks.connectionsList.mockResolvedValue({
      connections: [connection],
      systems: [
        {
          id: 'pve-prod',
          type: 'pve',
          components: [{ connectionId: 'pve-prod', type: 'pve', role: 'primary' }],
          members: [],
        },
      ],
    });

    const { result } = renderHook(() => useConnectionsLedger());
    await vi.advanceTimersByTimeAsync(0);
    expect(ConnectionsAPI.list).toHaveBeenCalledTimes(1);
    // Before server clock sample arrives, skewed local clock reports 1h ago.
    expect(result.rows()[0]?.lastActivityText).toBe('1h ago');

    // Once live HTTP Date / WebSocket pong establishes server wall time, rows recompute immediately.
    observeServerClockSample(SERVER_NOW_MS);
    expect(lastActivityTextFromLastSeen(twelveSecAgo)).toBe('12s ago');
    expect(connectionLastActivityText(connection)).toBe('12s ago');
    expect(agentAttachmentProblem(staleAgent)?.label).toBe('Agent offline · 3m ago');
    expect(result.rows()[0]?.lastActivityText).toBe('12s ago');
  });

  it('defaults Agent Doctor updaterApplyingNow and Guest Drawer backup age to server wall time', () => {
    vi.setSystemTime(SERVER_NOW_MS + ONE_HOUR_MS);
    observeServerClockSample(SERVER_NOW_MS);

    const agentConn: Connection = {
      id: 'agent-db',
      type: 'agent',
      name: 'db-01',
      address: '10.0.0.10',
      state: 'active',
      stateReason: '',
      enabled: true,
      surfaces: ['standalone'],
      scope: { host: true },
      lastSeen: new Date(SERVER_NOW_MS - 10_000).toISOString(),
      lastError: null,
      source: 'agent',
      agentVersion: '6.10.0',
      expectedAgentVersion: '6.11.0',
      agentIdentity: { hostname: 'db-01', platform: 'linux' },
      agentUpdate: {
        state: 'updating',
        autoUpdate: true,
        lastAttemptAt: new Date(SERVER_NOW_MS - 60_000).toISOString(),
      },
      capabilities: { supportsPause: false, supportsScope: false, supportsTest: false },
    };

    const targets = collectInfrastructureAgentDoctorTargets({
      rows: [],
      connections: [agentConn],
      diagnostics: [],
      diagnosticsAvailable: false,
      targetVersion: '6.11.0',
    });
    expect(targets).toHaveLength(1);
    expect(targets[0].commandBlockedReason).toContain('applying an update right now');

    const threeHoursAgoIso = new Date(SERVER_NOW_MS - 3 * ONE_HOUR_MS).toISOString();
    const backup = getGuestDrawerBackupPresentation(threeHoursAgoIso);
    expect(backup.ageLabel).toBe('3 hours ago');
  });

  it('pre-fills maintenance window scheduler from live server wall time under -1h slow browser clock', async () => {
    vi.setSystemTime(SERVER_NOW_MS - ONE_HOUR_MS);
    observeServerClockSample(SERVER_NOW_MS);
    apiMocks.apiFetchJSON.mockResolvedValue({ configured: false, state: null });

    render(() => <ResourceOperatorStateSection resourceId="pve-prod-pve1" />);
    await vi.advanceTimersByTimeAsync(0);

    await fireEvent.click(screen.getByRole('button', { name: 'Schedule window' }));

    const inputs = Array.from(
      document.querySelectorAll<HTMLInputElement>('input[type="datetime-local"]'),
    );
    expect(inputs).toHaveLength(2);
    expect(inputs[0].value).toBe(formatLocalInput(SERVER_NOW_MS));
    expect(inputs[1].value).toBe(formatLocalInput(SERVER_NOW_MS + ONE_HOUR_MS));
  });

  it('keeps Patrol CountdownTimer and ApprovalBanner aligned and reactive to server clock skew', () => {
    vi.setSystemTime(SERVER_NOW_MS + ONE_HOUR_MS);

    const fifteenMinAhead = new Date(SERVER_NOW_MS + 15 * 60 * 1000).toISOString();
    render(() => <CountdownTimer targetDate={fifteenMinAhead} prefix="Next check " />);
    expect(screen.getByText('Next check Due now')).toBeTruthy();

    observeServerClockSample(SERVER_NOW_MS);
    expect(screen.getByText('Next check 15:00')).toBeTruthy();

    cleanup();
    resetServerClockOffset();

    const twoHoursAhead = new Date(SERVER_NOW_MS + 2 * ONE_HOUR_MS).toISOString();
    setMockPendingApprovals([
      {
        id: 'appr-1',
        toolId: 'investigation_fix',
        targetId: 'finding-1',
        targetType: 'finding',
        targetName: 'app-db-01',
        status: 'pending',
        riskLevel: 'medium',
        command: 'journalctl --vacuum-time=7d',
        context: 'Reclaims journald space on app-db-01',
        requestedAt: new Date(SERVER_NOW_MS - 60_000).toISOString(),
        expiresAt: twoHoursAhead,
      },
    ]);

    render(() => <ApprovalBanner />);
    expect(screen.getByText(/expires 60m 0s/i)).toBeTruthy();

    observeServerClockSample(SERVER_NOW_MS);
    expect(screen.getByText(/expires 120m 0s/i)).toBeTruthy();
  });

  it('keeps Patrol coverage, readiness, run coverage, and pending approval helpers accurate under ±1h skew', () => {
    const tenMinAgo = new Date(SERVER_NOW_MS - 10 * 60 * 1000).toISOString();
    const fifteenMinAhead = new Date(SERVER_NOW_MS + 15 * 60 * 1000).toISOString();
    const twentyThreeHalfHoursAgo = new Date(SERVER_NOW_MS - 23.5 * ONE_HOUR_MS).toISOString();

    const patrolStatus: PatrolStatus = {
      running: false,
      enabled: true,
      healthy: true,
      runtime_state: 'active',
      interval_ms: 15 * 60 * 1000,
      last_patrol_at: tenMinAgo,
      last_duration_ms: 42_000,
      next_patrol_at: fifteenMinAhead,
      resources_checked: 24,
      findings_count: 0,
      fixed_count: 0,
      error_count: 0,
      summary: { critical: 0, warning: 0, watch: 0, info: 0 },
    };

    const latestRun: PatrolRunRecord = {
      id: 'run-1',
      started_at: new Date(SERVER_NOW_MS - 11 * 60 * 1000).toISOString(),
      completed_at: tenMinAgo,
      duration_ms: 42_000,
      type: 'full',
      trigger_reason: 'scheduled',
      status: 'healthy',
      resources_checked: 24,
      nodes_checked: 2,
      guests_checked: 18,
      docker_checked: 4,
      storage_checked: 0,
      hosts_checked: 0,
      truenas_checked: 0,
      pbs_checked: 0,
      pmg_checked: 0,
      kubernetes_checked: 0,
      new_findings: 0,
      existing_findings: 0,
      rejected_findings: 0,
      resolved_findings: 0,
      auto_fix_count: 0,
      findings_summary: 'No active findings.',
      error_count: 0,
      triage_flags: 0,
      tool_call_count: 0,
    };

    // +1h fast workstation clock
    vi.setSystemTime(SERVER_NOW_MS + ONE_HOUR_MS);
    observeServerClockSample(SERVER_NOW_MS);

    expect(isPatrolCoverageStale({ latestRun, patrolStatus })).toBe(false);
    expect(
      getPatrolWorkspaceWorkGroups({ latestRun, patrolStatus }).some(
        (group) => group.id === 'stale-protection',
      ),
    ).toBe(false);
    expect(
      getMonitorContextPatrolProtectionPosture({
        latestRun,
        patrolStatus,
        monitoredResourceCount: 24,
      }).length,
    ).toBeGreaterThan(0);
    expect(
      resolvePatrolCheckReadinessState({
        setupRequired: false,
        patrolEnabled: true,
        latestRun,
        patrolStatus,
      }),
    ).toBe('ready');

    expect(getPatrolRunCoverage([{ ...latestRun, completed_at: twentyThreeHalfHoursAgo }])).toBe(
      'complete',
    );

    // Genuinely overdue patrol relative to server time is still flagged stale.
    expect(
      isPatrolCoverageStale({
        latestRun,
        patrolStatus: {
          ...patrolStatus,
          next_patrol_at: new Date(SERVER_NOW_MS - 5 * 60 * 1000).toISOString(),
        },
      }),
    ).toBe(true);

    // Pending approval expiring 15m ahead of server time stays live under +1h fast clock.
    const approval: ApprovalRequest = {
      id: 'appr-live',
      toolId: 'investigation_fix',
      targetId: 'finding-live',
      targetType: 'finding',
      targetName: 'app-db-01',
      status: 'pending',
      riskLevel: 'medium',
      command: 'journalctl --vacuum-time=7d',
      context: 'Reclaims journald space on app-db-01',
      requestedAt: tenMinAgo,
      expiresAt: fifteenMinAhead,
    };

    expect(isLivePendingApproval(approval)).toBe(true);
    expect(getApprovalExpiryStatusLabel(approval.expiresAt)).toBe('expires 15m 0s');
    expect(hasPendingInvestigationFixApproval('finding-live', [approval])).toBe(true);

    const finding: UnifiedFinding = {
      id: 'finding-live',
      source: 'ai-patrol',
      status: 'active',
      severity: 'warning',
      category: 'capacity',
      resourceId: 'vm-101',
      resourceName: 'app-db-01',
      resourceType: 'vm',
      title: 'Disk usage rising',
      description: 'Journald growing',
      detectedAt: tenMinAgo,
      lastSeenAt: tenMinAgo,
      investigationStatus: 'completed',
      investigationOutcome: 'fix_queued',
    };

    expect(classifyPatrolFindingWorkType(finding, [approval])).toBe('approval');
    expect(getPatrolWorkTypeComposition([finding], 'ready', [approval]).approval).toBe(1);
    expect(getPatrolFindingActionableState(finding, [approval])?.label).toBe('Approval required');
    expect(getFindingPatrolWorkflowPresentation(finding, [approval])?.stage).toBe('approval');

    // -1h slow workstation clock must not revert a completed run back to pending_first_check.
    resetServerClockOffset();
    vi.setSystemTime(SERVER_NOW_MS - ONE_HOUR_MS);
    observeServerClockSample(SERVER_NOW_MS);
    expect(getServerNow()).toBe(SERVER_NOW_MS);
    expect(
      resolvePatrolCheckReadinessState({
        setupRequired: false,
        patrolEnabled: true,
        latestRun,
        patrolStatus,
      }),
    ).toBe('ready');
  });
});
