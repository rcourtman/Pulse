import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { getPatrolRounds } from '@/api/patrol';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { PatrolRoundsPanel } from '../PatrolRoundsPanel';

const findings = vi.hoisted(() => [] as Partial<UnifiedFinding>[]);
vi.mock('@/api/patrol', () => ({ getPatrolRounds: vi.fn() }));
vi.mock('@/stores/patrolAvailability', () => ({
  patrolIsOffered: () => true,
  summaryListsNeeds: () => false,
}));
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    patrolFindings: findings,
    patrolPendingApprovals: [],
    approvalsReadState: 'ready',
  },
}));
vi.mock('@/hooks/useResources', () => ({ useResources: () => ({ resources: () => [] }) }));

const finding = (id: string, resourceName: string): Partial<UnifiedFinding> => ({
  id,
  resourceId: `vm:${id}`,
  resourceName,
  resourceType: 'vm',
  title: 'Queue worker stopped responding',
  status: 'active',
  severity: 'critical',
});

function showPanel() {
  const Panel = () => <PatrolRoundsPanel review={(item) => <p>Review {item.id}</p>} />;
  render(() => (
    <Router>
      <Route path="*" component={Panel} />
    </Router>
  ));
}

afterEach(() => {
  cleanup();
  findings.length = 0;
  patrolRoundsStore.clear();
});

describe('Patrol Overview findings', () => {
  it('names the affected resources before opening either review and keeps each finding distinct', () => {
    findings.push(finding('east', 'web-101'), finding('west', 'batch-102'));
    showPanel();

    const summaries = screen.getByTestId('patrol-rounds').querySelectorAll('summary');
    expect(summaries).toHaveLength(2);
    expect(summaries[0]).toHaveTextContent('web-101');
    expect(summaries[0]).not.toHaveTextContent('batch-102');
    expect(summaries[1]).toHaveTextContent('batch-102');
    expect(summaries[1]).not.toHaveTextContent('web-101');
    expect(screen.getAllByText('Queue worker stopped responding')).toHaveLength(2);
    expect(screen.queryByText(/^Review /)).toBeNull();

    const row = summaries[1].closest('details')!;
    row.open = true;
    fireEvent(row, new Event('toggle'));
    expect(screen.getByText('Review west')).toBeInTheDocument();
    expect(screen.queryByText('Review east')).toBeNull();
  });

  it('distinguishes shared names by resource ID and falls back to the ID for a blank name', () => {
    findings.push(finding('east', 'worker'), finding('west', 'worker'), finding('third', '  '));
    showPanel();
    const summaries = screen.getByTestId('patrol-rounds').querySelectorAll('summary');
    expect(summaries[0]).toHaveTextContent('worker (vm:east)');
    expect(summaries[1]).toHaveTextContent('worker (vm:west)');
    expect(summaries[2]).toHaveTextContent('vm:third');
  });

  it('withholds the all-clear after a failed refresh until a fresh round arrives', async () => {
    vi.mocked(getPatrolRounds).mockResolvedValue({
      enabled: true,
      completed_at: '2026-12-30T13:00:00Z',
      total: 1,
      attention: 0,
      checks: [{ id: 'disk', ok: 1, notes: 0, attention: 0, unknown: 0 }],
      resources: [{ resource_id: 'vm:1', name: 'web-101', type: 'vm', state: 'ok' }],
    });
    const success = 'Everything Patrol checked is in order.';
    await patrolRoundsStore.refresh();
    showPanel();
    expect(screen.getByText(success)).toBeInTheDocument();

    vi.mocked(getPatrolRounds).mockRejectedValueOnce({ status: 503 });
    await patrolRoundsStore.refresh();
    expect(patrolRoundsStore.forResource('vm:1')?.name).toBe('web-101');
    expect(screen.queryByText(success)).toBeNull();

    await patrolRoundsStore.refresh();
    expect(screen.getByText(success)).toBeInTheDocument();
  });
});
