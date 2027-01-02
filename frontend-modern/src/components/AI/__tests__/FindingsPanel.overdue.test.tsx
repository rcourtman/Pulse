import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import type { JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { FindingsPanel } from '../FindingsPanel';

function makeFinding(overrides: Record<string, unknown>) {
  return {
    id: 'finding-1',
    source: 'ai-patrol',
    resourceId: 'node-a/storage/tank',
    resourceName: 'tank',
    resourceType: 'storage',
    category: 'capacity',
    severity: 'warning',
    title: 'Storage pool tank approaching threshold',
    description: 'Pool tank is filling up.',
    detectedAt: '2026-04-01T10:00:00Z',
    lastSeenAt: '2026-04-01T10:05:00Z',
    status: 'active',
    ...overrides,
  };
}

const mockState = vi.hoisted(() => {
  const loadFindings = vi.fn();
  const loadPatrolFindings = vi.fn();
  return {
    findings: [] as unknown[],
    loadFindings,
    loadPatrolFindings,
  };
});

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; children?: JSX.Element; [key: string]: unknown }) => (
    <a href={props.href} aria-label={props['aria-label'] as string} onClick={props.onClick as any}>
      {props.children}
    </a>
  ),
  useLocation: () => ({ hash: '' }),
}));

vi.mock('@/components/shared/Card', () => ({
  Card: (props: { children?: JSX.Element }) => <div>{props.children}</div>,
}));

vi.mock('@/components/patrol', () => ({
  InvestigationSection: () => null,
  ApprovalSection: () => null,
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    get: () => undefined,
  }),
}));

vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: {
    get findings() {
      return mockState.findings;
    },
    get findingsLoading() {
      return false;
    },
    get findingsError() {
      return null;
    },
    get patrolFindings() {
      return mockState.findings;
    },
    get patrolFindingsLoading() {
      return false;
    },
    get patrolFindingsError() {
      return null;
    },
    get findingsNeedingAttention() {
      return [];
    },
    get patrolFindingsNeedingAttention() {
      return [];
    },
    get findingsWithPendingApprovals() {
      return [];
    },
    get patrolFindingsWithPendingApprovals() {
      return [];
    },
    findingsSignal: () => mockState.findings,
    patrolFindingsSignal: () => mockState.findings,
    loadFindings: mockState.loadFindings,
    loadPatrolFindings: mockState.loadPatrolFindings,
  },
}));

beforeEach(() => {
  mockState.findings = [];
  mockState.loadFindings.mockClear();
  mockState.loadPatrolFindings.mockClear();
  if (typeof window.requestAnimationFrame !== 'function') {
    window.requestAnimationFrame = ((callback: FrameRequestCallback) =>
      window.setTimeout(
        () => callback(performance.now()),
        0,
      )) as typeof window.requestAnimationFrame;
  }
});

afterEach(() => {
  vi.clearAllMocks();
});

describe('FindingsPanel overdue commitments filter', () => {
  // The Overdue chip lets operators see will_fix_later commitments whose
  // RemindAt deadline has passed without waiting for the hourly sweep
  // (SweepWillFixLaterReminders) to re-surface them. The filter must
  // include only past-deadline will_fix_later findings and exclude
  // future-dated commitments and unrelated active findings.
  it('renders only past-deadline will_fix_later findings when Overdue chip is clicked', async () => {
    const past = '2026-01-01T00:00:00Z';
    const future = '2099-01-01T00:00:00Z';

    const overdue = makeFinding({
      id: 'overdue-1',
      title: 'Storage pool past remind deadline',
      status: 'dismissed',
      dismissedReason: 'will_fix_later',
      remindAt: past,
    });
    const pending = makeFinding({
      id: 'pending-1',
      title: 'CPU growth still within commitment window',
      status: 'dismissed',
      dismissedReason: 'will_fix_later',
      remindAt: future,
    });
    const active = makeFinding({
      id: 'active-1',
      title: 'Active finding with no dismissal',
    });

    mockState.findings = [overdue, pending, active];

    render(() => <FindingsPanel findingsSource="patrol" />);

    await waitFor(() => expect(mockState.loadPatrolFindings).toHaveBeenCalled());

    // The Overdue chip appears in the filter bar.
    const overdueChip = screen.getByRole('button', { name: /overdue commitments/i });
    expect(overdueChip).toHaveTextContent(/Overdue commitments \(1\)/);
    fireEvent.click(overdueChip);

    await waitFor(() => {
      expect(screen.getByText('Storage pool past remind deadline')).toBeInTheDocument();
    });
    expect(screen.queryByText('CPU growth still within commitment window')).not.toBeInTheDocument();
    expect(screen.queryByText('Active finding with no dismissal')).not.toBeInTheDocument();
  });

  it('wraps a finding title on a phone and keeps its buttons in one row', async () => {
    mockState.findings = [makeFinding({ id: 'active-1', title: 'Active finding' })];

    render(() => <FindingsPanel findingsSource="patrol" />);

    const title = await screen.findByText('Active finding');
    expect(title).toHaveClass('sm:truncate');
    expect(title).not.toHaveClass('truncate');
    const actions = screen.getByRole('button', { name: /^Review issue for/ }).parentElement;
    expect(actions).not.toHaveClass('flex-col');
  });

  it('hides the Overdue chip when no will_fix_later commitment is past its deadline', async () => {
    const future = '2099-01-01T00:00:00Z';
    mockState.findings = [
      makeFinding({
        id: 'pending-1',
        title: 'Future commitment',
        status: 'dismissed',
        dismissedReason: 'will_fix_later',
        remindAt: future,
      }),
      makeFinding({ id: 'active-1', title: 'Active finding' }),
    ];

    render(() => <FindingsPanel findingsSource="patrol" />);

    await waitFor(() => expect(mockState.loadPatrolFindings).toHaveBeenCalled());
    expect(screen.queryByRole('button', { name: /overdue commitments/i })).not.toBeInTheDocument();
  });

  it('honors filterOverride="overdue" so callers can land directly on the filter', async () => {
    const past = '2026-01-01T00:00:00Z';
    mockState.findings = [
      makeFinding({
        id: 'overdue-1',
        title: 'Only overdue should render',
        status: 'dismissed',
        dismissedReason: 'will_fix_later',
        remindAt: past,
      }),
      makeFinding({ id: 'active-1', title: 'Active finding with no dismissal' }),
    ];

    render(() => <FindingsPanel findingsSource="patrol" filterOverride="overdue" />);

    await waitFor(() => {
      expect(screen.getByText('Only overdue should render')).toBeInTheDocument();
    });
    expect(screen.queryByText('Active finding with no dismissal')).not.toBeInTheDocument();
  });

  it('provides accessible names on note and dismissal textareas and valid focus rings on finding controls', async () => {
    mockState.findings = [
      makeFinding({
        id: 'active-a11y',
        title: 'Storage pool tank approaching threshold',
      }),
    ];

    render(() => <FindingsPanel findingsSource="patrol" />);

    await waitFor(() => expect(mockState.loadPatrolFindings).toHaveBeenCalled());

    const openDetails = screen.getByRole('button', {
      name: /^(?!Finding options|Review issue).*Storage pool tank approaching threshold/i,
    });
    const optionsButton = screen.getByRole('button', {
      name: /Finding options for Storage pool tank approaching threshold/i,
    });
    const reviewButton = screen.getByRole('button', {
      name: /Review issue for Storage pool tank approaching threshold/i,
    });
    for (const control of [openDetails, optionsButton, reviewButton]) {
      expect(control).toHaveClass('focus-visible:ring-blue-500');
      expect(control.className).not.toContain('ring-primary');
    }

    fireEvent.click(optionsButton);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Add Note' })).toBeInTheDocument();
    });
    const closeReview = screen.getByRole('button', {
      name: /Close review panel for Storage pool tank approaching threshold/i,
    });
    expect(closeReview).toHaveClass('focus-visible:ring-blue-500');
    expect(closeReview.className).not.toContain('ring-primary');

    fireEvent.click(screen.getByRole('button', { name: 'Add Note' }));
    const note = screen.getByRole('textbox', { name: 'Context note for Patrol' });
    await waitFor(() => expect(note).toHaveFocus());

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.getByText('Resolve or dismiss')).toHaveFocus());
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss: Later' }));
    expect(screen.getByRole('textbox', { name: 'Optional dismissal note' })).toBeInTheDocument();
  });
});
