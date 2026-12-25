import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { protectionPolicy, protectionPosture } from '@/utils/__fixtures__/protectionPosture';
import type { WorkloadCoverageRow, WorkloadRecoveryPosture } from '../proxmoxBackupRecoveryModel';
import { buildBackupVerdict } from '../proxmoxBackupVerdict';
import { ProxmoxBackupsCoverageStrip } from '../ProxmoxBackupsCoverageStrip';

const row = (label: string, posture: WorkloadRecoveryPosture): WorkloadCoverageRow => ({
  key: `resource:${label}`,
  workload: {
    key: `resource:${label}`,
    resourceId: `vm:${label}`,
    type: 'vm',
    typeLabel: 'VM',
    vmid: '100',
    label,
    name: label,
  },
  artifacts: [],
  pbsCount: 0,
  archiveCount: 0,
  snapshotCount: 0,
  posture,
  postureRank: 0,
  protectionPosture:
    posture === 'checking' || posture === 'not-evaluated'
      ? undefined
      : {
          ...protectionPosture(`vm:${label}`),
          state: posture,
          reason: posture === 'unprotected' ? 'no-backup' : 'recent-verified',
        },
  isOrphaned: false,
});

const verdict = (...rows: WorkloadCoverageRow[]) => buildBackupVerdict(rows, protectionPolicy);

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('Backup health inventory context', () => {
  it('keeps one live summary through phone/desktop transfers without losing counts or controls', async () => {
    vi.stubGlobal('innerWidth', 390);
    const [failed, setFailed] = createSignal(1);
    const select = vi.fn();
    render(() => {
      // A caller may retain the same JSX node. Keep its computation owned by
      // the mounted tree; neither responsive location may duplicate it.
      const summary = (
        <span>2 completed restore points · 1 running · {failed()} failed · 1 unmatched</span>
      );
      return (
        <ProxmoxBackupsCoverageStrip
          title="Backup health"
          verdict={verdict(row('vm', 'unprotected'))}
          tail={summary}
          onSelectGroup={select}
          rule="Restore points older than 7 days need attention."
        />
      );
    });
    const currentSummary = () => screen.getByText(/2 completed restore points/);
    const ownedSummary = currentSummary();
    expect(currentSummary().closest('[data-backup-inventory-summary]')).not.toBeNull();
    expect(currentSummary()).toBeVisible();
    for (const width of [640, 390, 1440, 639]) {
      window.innerWidth = width;
      fireEvent(window, new Event('resize'));
      await waitFor(() => {
        expect(Boolean(currentSummary().closest('[data-backup-inventory-summary]'))).toBe(
          width < 640,
        );
      });
      expect(screen.getAllByText(/2 completed restore points/)).toHaveLength(1);
      expect(currentSummary()).toBe(ownedSummary);
      expect(currentSummary()).toBeVisible();
    }
    setFailed(2);
    expect(currentSummary()).toHaveTextContent('1 running · 2 failed · 1 unmatched');
    fireEvent.click(screen.getByRole('button', { name: '1 no successful backup' }));
    expect(select).toHaveBeenCalledExactlyOnceWith('no-backup');
    expect(screen.getByText('What the counts mean')).toBeVisible();
  });

  it('adds no empty inventory row when the caller has no summary', () => {
    vi.stubGlobal('innerWidth', 390);
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip title="Backup health" verdict={verdict()} />
    ));
    expect(view.container.querySelector('[data-backup-inventory-summary]')).toBeNull();
    expect(screen.getAllByText('Nothing to rate yet')).toHaveLength(2);
  });
});

describe('Backup health unrated counts', () => {
  it('does not hide checking or unevaluated targets behind a protected ratio', () => {
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(
          row('protected', 'protected'),
          row('reading', 'checking'),
          row('host', 'not-evaluated'),
          { ...row('orphan', 'not-evaluated'), isOrphaned: true },
        )}
      />
    ));

    expect(view.container.querySelector('[data-backup-verdict="checking"]')).toHaveTextContent(
      '1 / 1 protected (rated only)',
    );
    expect(screen.getByText('1 of 1 rated workload protected')).toBeInTheDocument();
    for (const label of [/1 checking/, /1 not evaluated/]) {
      const count = screen.getByText(label);
      expect(count).toBeVisible();
      // JSDOM does not apply Tailwind's responsive CSS. Reject base hiding
      // here; source-bound desktop/phone browser proof must check real layout.
      expect(count.closest('[hidden], .hidden, .invisible')).toBeNull();
    }
    expect(screen.queryByText(/2 not evaluated/)).not.toBeInTheDocument();
    // A phone wraps a row's label instead of cutting it.
    expect(view.container.querySelector('.text-left.truncate')).toBeNull();
    expect(view.container.querySelector('.text-left.sm\\:truncate')).not.toBeNull();
    expect(view.container.querySelector('[data-backup-protected-row]')).toHaveTextContent('100%');
  });

  it('shows the unassessed count when no target can be rated yet', () => {
    render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(row('first', 'checking'), row('second', 'checking'))}
      />
    ));
    expect(screen.getByText(/2 checking/)).toBeVisible();
    expect(screen.queryByText(/not evaluated/)).not.toBeInTheDocument();
    expect(screen.getAllByText('Checking backups…')).toHaveLength(2);
  });

  it('keeps unevaluated distinct from checking and from unknown assessments', () => {
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(row('host', 'not-evaluated'), row('unknown', 'unknown'))}
      />
    ));
    expect(screen.getByText(/1 not evaluated/)).toBeVisible();
    expect(screen.queryByText(/checking/)).not.toBeInTheDocument();
    expect(screen.getByText('Status unknown')).toBeVisible();
    expect(view.container.querySelector('[data-backup-verdict]')).toHaveTextContent(
      '0 / 1 protected (rated only)',
    );
  });

  it('restores whole-estate success only when no workload is left out', () => {
    const [current, setCurrent] = createSignal(verdict(row('vm', 'checking')));
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip title="Backup health" verdict={current()} />
    ));
    expect(screen.getByText(/1 checking/)).toBeVisible();
    setCurrent(verdict(row('vm', 'protected'), row('host', 'not-evaluated')));
    expect(view.container.querySelector('[data-backup-verdict="unknown"]')).toHaveTextContent(
      '1 / 1 protected (rated only)',
    );
    expect(screen.getByText(/1 not evaluated/)).toBeVisible();
    setCurrent(verdict(row('vm', 'protected')));
    expect(screen.queryByText(/checking|not evaluated|rated only/)).not.toBeInTheDocument();
    expect(view.container.querySelector('[data-backup-verdict="protected"]')).toHaveTextContent(
      '1 / 1 protected',
    );
    expect(view.container.textContent).not.toContain('·');
    setCurrent(verdict());
    expect(screen.getAllByText('Nothing to rate yet')).toHaveLength(2);
    expect(view.container.querySelector('[data-backup-protected-row]')).toBeNull();
  });

  it('preserves exception selection, rules and datastore controls beside the counts', () => {
    const onSelectGroup = vi.fn();
    const onSelectDatastoreProblem = vi.fn();
    render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(row('vm', 'unprotected'), row('host', 'not-evaluated'))}
        rule="Restore points older than 7 days need attention."
        onSelectGroup={onSelectGroup}
        isGroupPressed={() => true}
        datastoreProblems={[
          { family: 'verify', label: 'Verification failed', datastores: ['main'] },
        ]}
        onSelectDatastoreProblem={onSelectDatastoreProblem}
      />
    ));
    expect(screen.getByText(/1 not evaluated/)).toBeVisible();
    const exception = screen.getByRole('button', { name: '1 no successful backup' });
    expect(exception).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(exception);
    expect(onSelectGroup).toHaveBeenCalledExactlyOnceWith('no-backup');
    fireEvent.click(
      screen.getByRole('button', { name: 'Verification failed on 1 datastore: main' }),
    );
    expect(onSelectDatastoreProblem).toHaveBeenCalledOnce();
    expect(screen.getByText('What the counts mean')).toBeVisible();
    expect(
      screen.getByText('Restore points older than 7 days need attention.'),
    ).toBeInTheDocument();
  });

  it('qualifies the retained protected count without losing the known backup exceptions', () => {
    const [staleNotice, setStaleNotice] = createSignal<string | null>('PBS polling stopped');
    const select = vi.fn();
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(row('first', 'protected'), row('second', 'unprotected'))}
        staleNotice={staleNotice()}
        onSelectGroup={select}
      />
    ));
    const protectedRow = view.container.querySelector('[data-backup-protected-row]');
    expect(screen.getByText('Protected at last read')).toBeVisible();
    expect(protectedRow?.children[2]).toHaveTextContent(/^1$/);
    expect(protectedRow?.children[3]).toHaveTextContent(/^50%$/);
    const exception = screen.getByRole('button', { name: '1 no successful backup' });
    fireEvent.click(exception);
    expect(select).toHaveBeenCalledExactlyOnceWith('no-backup');
    expect(view.container.querySelector('[data-backup-verdict]')).toHaveAttribute(
      'data-backup-verdict',
      'unprotected',
    );

    setStaleNotice(null);
    expect(screen.queryByText('Protected at last read')).not.toBeInTheDocument();
    expect(screen.getByText('Protected')).toBeVisible();
    expect(protectedRow?.children[2]).toHaveTextContent(/^1$/);
    expect(protectedRow?.children[3]).toHaveTextContent(/^50%$/);
    expect(screen.getByRole('button', { name: '1 no successful backup' })).toBe(exception);
  });

  it('keeps current protected guests green when only some readings are old', () => {
    const [retained, setRetained] = createSignal(1);
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(
          row('first', 'protected'),
          row('second', 'protected'),
          row('third', 'protected'),
          row('fourth', 'protected'),
        )}
        staleNotice="pve-1 stopped reporting"
        retainedProtected={retained()}
      />
    ));
    const current = () => view.container.querySelector('[data-backup-protected-row]');
    const old = () => view.container.querySelector('[data-backup-retained-row]');
    expect(current()).toHaveTextContent(/^Protected375%$/);
    expect(old()).toHaveTextContent(/^Protected at last read125%$/);
    // The header total is unchanged and still not reassuringly green.
    expect(view.container.querySelector('[data-backup-verdict]')).toHaveAttribute(
      'data-backup-verdict',
      'attention',
    );

    // A quiet source that holds no protected guest leaves the whole count current.
    setRetained(0);
    expect(current()).toHaveTextContent(/^Protected4100%$/);
    expect(old()).toBeNull();

    setRetained(4);
    expect(current()).toHaveTextContent(/^Protected at last read4100%$/);
    expect(old()).toBeNull();
  });

  it('shows excluded count beside a green protected verdict without qualifying it as rated-only', () => {
    const view = render(() => (
      <ProxmoxBackupsCoverageStrip
        title="Backup health"
        verdict={verdict(
          row('app-1', 'protected'),
          row('app-2', 'protected'),
          row('pbs-vm', 'excluded'),
        )}
      />
    ));
    const header = view.container.querySelector('[data-backup-verdict="protected"]');
    expect(header).toHaveTextContent('2 / 2 protected');
    expect(header).not.toHaveTextContent('(rated only)');
    expect(view.container.querySelector('[data-backup-excluded-count]')).toHaveTextContent(
      '· 1 excluded',
    );
    expect(view.container.querySelector('[data-backup-protected-row]')).toHaveTextContent('100%');
  });
});
