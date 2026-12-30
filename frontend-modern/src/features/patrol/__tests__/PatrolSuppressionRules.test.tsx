import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { eventBus } from '@/stores/events';
import * as presentation from '@/stores/sessionPresentationPolicy';
import { PatrolSuppressionRules } from '../PatrolSuppressionRules';
import {
  deleteManualSuppressionRule,
  getSuppressionRules,
  type PatrolSuppressionRule,
} from '@/api/patrol';

const context = vi.hoisted(() => ({ org: 'tenant-a' }));
vi.mock('@/utils/apiClient', () => ({ getOrgID: () => context.org }));
vi.mock('@/api/patrol', async (original) => ({
  ...(await original<typeof import('@/api/patrol')>()),
  getSuppressionRules: vi.fn(),
  deleteManualSuppressionRule: vi.fn(),
}));
const read = vi.mocked(getSuppressionRules);
const remove = vi.mocked(deleteManualSuppressionRule);
const manual: PatrolSuppressionRule = {
  id: 'rule_vm-101_backup_1',
  resource_id: 'vm-101',
  resource_name: 'Database VM',
  category: 'backup',
  description: 'Backups are held off-site',
  created_from: 'manual',
  created_at: '2026-10-05T12:00:00Z',
};
const broad: PatrolSuppressionRule = {
  ...manual,
  id: 'rule_any_any_2',
  resource_id: '',
  resource_name: '',
  category: '',
  description: 'Intentional maintenance',
};
const dismissed: PatrolSuppressionRule = {
  ...manual,
  id: 'finding_important',
  finding_id: 'important',
  created_from: 'dismissed',
};
const legacy: PatrolSuppressionRule = { ...manual, id: 'rule_legacy', created_from: 'suppress' };
const initial = [manual, broad, dismissed, legacy];

async function openRules() {
  const view = render(() => <PatrolSuppressionRules />);
  const details = document.getElementById('patrol-suppression-rules') as HTMLDetailsElement;
  details.open = true;
  fireEvent(details, new Event('toggle'));
  await screen.findByRole('button', { name: 'Remove rule for Database VM, backup' });
  return view;
}
async function chooseManual() {
  fireEvent.click(screen.getByRole('button', { name: 'Remove rule for Database VM, backup' }));
  return screen.findByRole('dialog', { name: 'Remove suppression rule?' });
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

describe('Patrol manual-rule reversal', () => {
  beforeEach(() => {
    context.org = 'tenant-a';
    window.history.replaceState(null, '', '/patrol/activity');
    read.mockReset().mockResolvedValue(initial);
    remove.mockReset().mockResolvedValue(undefined);
  });
  afterEach(cleanup);

  it('does not load until requested; shows exact IDs, reasons, wildcard scope and non-manual distinction', async () => {
    render(() => <PatrolSuppressionRules />);
    expect(read).not.toHaveBeenCalled();
    const details = document.getElementById('patrol-suppression-rules') as HTMLDetailsElement;
    details.open = true;
    fireEvent(details, new Event('toggle'));
    await screen.findByText('Rule ID: rule_vm-101_backup_1');
    expect(screen.getByText('Resource ID: vm-101')).toBeInTheDocument();
    expect(screen.getByText('Backups are held off-site')).toBeInTheDocument();
    expect(
      screen.getByText('Broad rule: matches all resources in all categories.'),
    ).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Remove rule for/ })).toHaveLength(2);
    expect(screen.getByText(/2 other remembered decisions/)).toBeInTheDocument();
    expect(screen.queryByText('Rule ID: finding_important')).not.toBeInTheDocument();
    expect(read).toHaveBeenCalledWith('tenant-a', expect.any(AbortSignal));
  });

  it('keeps the reason and broad warning visible while exact IDs are available on demand', async () => {
    await openRules();
    const [row, wildcard] = screen.getAllByRole('listitem');
    const ids = within(row).getByText('Resource and rule IDs');
    const ruleId = within(row).getByText(`Rule ID: ${manual.id}`);
    const resourceId = within(row).getByText(`Resource ID: ${manual.resource_id}`);
    expect(ids).toBeVisible();
    expect(ruleId).not.toBeVisible();
    expect(resourceId).not.toBeVisible();
    expect(within(row).getByText(manual.description)).toBeVisible();
    expect(within(wildcard).getByText(/Broad rule: matches all resources/)).toBeVisible();
    fireEvent.click(ids);
    expect(ruleId).toBeVisible();
    expect(resourceId).toBeVisible();
    fireEvent.click(ids);
    expect(ruleId).not.toBeVisible();
    expect(read).toHaveBeenCalledTimes(1);
    expect(remove).not.toHaveBeenCalled();
  });

  it('distinguishes namesakes and repeated scopes before choosing the exact rule', async () => {
    const other = { ...manual, resource_id: 'vm-202', id: 'rule_vm-202_backup_2' };
    const repeat = { ...other, id: 'rule_vm-202_backup_3' };
    read.mockResolvedValueOnce([manual, other, repeat]);
    render(() => <PatrolSuppressionRules openForLink />);
    const rows = await screen.findAllByRole('listitem');
    const buttons = rows.map((row) =>
      within(row).getByRole('button', { name: /^Remove rule for/ }),
    );
    expect(within(rows[0]).getByText('Resource ID: vm-101')).toBeVisible();
    expect(buttons[0]).toHaveAccessibleName(/Database VM.*vm-101/);
    for (const [index, rule] of [other, repeat].entries()) {
      const row = within(rows[index + 1]);
      expect(row.getByText('Resource ID: vm-202')).toBeVisible();
      expect(row.getByText(`Rule ID: ${rule.id}`)).toBeVisible();
      expect(buttons[index + 1]).toHaveAccessibleName(new RegExp(rule.id));
    }
    fireEvent.click(buttons[2]);
    const confirmation = await screen.findByRole('dialog');
    expect(confirmation).toHaveAccessibleDescription(
      /Database VM.*vm-202.*backup.*rule_vm-202_backup_3/,
    );
    const dialog = within(confirmation);
    expect(dialog.getByText(repeat.id)).toBeVisible();
    expect(dialog.getByText('vm-202')).toBeVisible();
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(buttons[2]).toHaveFocus());
    expect(remove).not.toHaveBeenCalled();
  });

  it('puts the broad scope before a long reason in the confirmation', async () => {
    const reason = 'All systems are in maintenance. '.repeat(24);
    read.mockResolvedValueOnce([manual, { ...broad, description: reason }]);
    await openRules();
    fireEvent.click(screen.getByRole('button', { name: /Remove rule for All resources/ }));
    const dialog = await screen.findByRole('dialog');
    const warning = within(dialog).getByText(/This broad rule covers all resources/);
    const text = within(dialog).getByText(/All systems are in maintenance/);
    expect(warning.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(dialog).getByText(broad.id)).toBeVisible();
    expect(dialog).toHaveAccessibleDescription(/All resources.*All categories.*rule_any_any_2/);
    expect(dialog).not.toHaveAccessibleDescription(/All systems are in maintenance/);
    expect(remove).not.toHaveBeenCalled();
  });

  it('keeps IDs available without suggesting unavailable actions in a read-only session', async () => {
    const readOnly = vi.spyOn(presentation, 'presentationPolicyIsReadOnly').mockReturnValue(true);
    try {
      render(() => <PatrolSuppressionRules openForLink />);
      fireEvent.click(await screen.findByText('Resource and rule IDs'));
      expect(screen.getByText(`Rule ID: ${manual.id}`)).toBeVisible();
      expect(screen.getByText(/only view rules/)).toBeVisible();
      expect(screen.queryByRole('button', { name: /^Remove rule/ })).not.toBeInTheDocument();
      expect(screen.queryByText(/Reopen finding/)).not.toBeInTheDocument();
      expect(remove).not.toHaveBeenCalled();
    } finally {
      readOnly.mockRestore();
    }
  });

  it('confirms the exact scope with safe initial focus and permits cancellation without a mutation', async () => {
    await openRules();
    const trigger = screen.getByRole('button', { name: 'Remove rule for Database VM, backup' });
    trigger.focus();
    const dialog = await chooseManual();
    expect(within(dialog).getByText(manual.id)).toBeInTheDocument();
    expect(within(dialog).getByText(manual.description)).toBeInTheDocument();
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus(),
    );
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(remove).not.toHaveBeenCalled();
    expect(read).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it('keeps long reasons in a keyboard-scrollable region separate from the confirmation controls', async () => {
    const longReason = 'Keep the documented scope.\n'.repeat(30);
    read.mockResolvedValueOnce([{ ...manual, description: longReason }]);
    await openRules();
    const dialog = await chooseManual();
    const region = within(dialog).getByRole('region', { name: 'Rule scope and reason' });
    expect(region).toHaveAttribute('tabindex', '0');
    expect(within(region).getByText(manual.id)).toBeInTheDocument();
    expect(within(region).getByText(/Keep the documented scope/)).toBeInTheDocument();
    expect(region).not.toContainElement(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(region).not.toContainElement(
      within(dialog).getByRole('button', { name: 'Remove this rule' }),
    );
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus(),
    );
    expect(remove).not.toHaveBeenCalled();
  });

  it('revalidates, deletes one exact manual ID and confirms absence while keeping unrelated decisions', async () => {
    await openRules();
    const summary = screen.getByText('What Patrol ignores for good');
    const reveal = vi.fn();
    summary.scrollIntoView = reveal;
    read.mockResolvedValueOnce(initial).mockResolvedValueOnce([broad, dismissed, legacy]);
    await chooseManual();
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    await screen.findByRole('status');
    expect(remove).toHaveBeenCalledExactlyOnceWith(manual, 'tenant-a', expect.any(AbortSignal));
    expect(read).toHaveBeenCalledTimes(3);
    expect(screen.queryByText(`Rule ID: ${manual.id}`)).not.toBeInTheDocument();
    expect(screen.getByText(`Rule ID: ${broad.id}`)).toBeInTheDocument();
    expect(screen.getByText(/2 other remembered decisions/)).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(
      'Dismissed findings and history were not reopened or removed',
    );
    await waitFor(() =>
      expect(
        document.getElementById('patrol-suppression-rules')?.querySelector('summary'),
      ).toHaveFocus(),
    );
    expect(reveal).toHaveBeenCalled();
  });

  it('shows all-resource/all-category scope again at confirmation', async () => {
    await openRules();
    fireEvent.click(
      screen.getByRole('button', { name: 'Remove rule for All resources, All categories' }),
    );
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('All resources')).toBeInTheDocument();
    expect(within(dialog).getByText('All categories')).toBeInTheDocument();
    expect(
      within(dialog).getByText('This broad rule covers all resources in all categories.'),
    ).toBeInTheDocument();
  });

  it.each([
    ['scope changed', [{ ...manual, category: 'security' }, broad]],
    ['manual origin changed', [{ ...manual, created_from: 'finding' }, broad]],
    ['already removed', [broad]],
  ])('stops without DELETE when the confirmed rule is %s', async (_, changed) => {
    await openRules();
    read.mockResolvedValueOnce(changed);
    await chooseManual();
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    await screen.findByRole('alert');
    expect(remove).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: /^Remove rule for/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('invalidates the confirmation and old data on an organisation switch', async () => {
    await openRules();
    await chooseManual();
    context.org = 'tenant-b';
    eventBus.emit('org_switched', context.org);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText(`Rule ID: ${manual.id}`)).not.toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('Organisation or access changed');
    expect(remove).not.toHaveBeenCalled();
    read.mockResolvedValueOnce([]);
    fireEvent.click(screen.getByRole('button', { name: 'Reload rules' }));
    await screen.findByText('No manually created suppression rules.');
    expect(read).toHaveBeenLastCalledWith('tenant-b', expect.any(AbortSignal));
  });

  it('drops a late preflight after access revocation without deleting or reloading automatically', async () => {
    await openRules();
    const pending = deferred<PatrolSuppressionRule[]>();
    read.mockReturnValueOnce(pending.promise);
    await chooseManual();
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    const signal = read.mock.lastCall![1]!;
    eventBus.emit('organizations_changed');
    pending.resolve(initial);
    await waitFor(() => expect(signal.aborted).toBe(true));
    expect(remove).not.toHaveBeenCalled();
    expect(read).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('checks context even when a switch did not emit an event', async () => {
    await openRules();
    await chooseManual();
    context.org = 'tenant-b';
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    expect(remove).not.toHaveBeenCalled();
    expect(read).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('alert')).toHaveTextContent('Reload rules');
  });

  it.each(['transport', '403'])(
    'requires explicit readback after %s uncertainty and never retries DELETE',
    async () => {
      await openRules();
      remove.mockRejectedValueOnce(new Error('Uncertain or refused request'));
      await chooseManual();
      fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
      await screen.findByRole('alert');
      expect(remove).toHaveBeenCalledTimes(1);
      expect(read).toHaveBeenCalledTimes(2);
      expect(screen.getByRole('alert')).toHaveTextContent('Removal could not be confirmed');
      expect(screen.queryByRole('status')).not.toBeInTheDocument();
      read.mockResolvedValueOnce([]);
      fireEvent.click(screen.getByRole('button', { name: 'Reload rules' }));
      await screen.findByText('No manually created suppression rules.');
      expect(remove).toHaveBeenCalledTimes(1);
      expect(screen.queryByRole('status')).not.toBeInTheDocument();
    },
  );

  it('does not claim success when readback fails or still contains the deleted ID', async () => {
    await openRules();
    await chooseManual();
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    await screen.findByRole('alert');
    expect(remove).toHaveBeenCalledTimes(1);
    expect(read).toHaveBeenCalledTimes(3);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('prevents duplicate submission and aborts late readback on disposal', async () => {
    const view = await openRules();
    const pending = deferred<PatrolSuppressionRule[]>();
    read.mockResolvedValueOnce(initial).mockReturnValueOnce(pending.promise);
    await chooseManual();
    fireEvent.click(screen.getByRole('button', { name: 'Remove this rule' }));
    await waitFor(() => expect(read).toHaveBeenCalledTimes(3));
    expect(screen.getByRole('region', { name: 'Rule scope and reason' })).toHaveFocus();
    fireEvent.click(screen.getByRole('button', { name: 'Verifying removal…' }));
    expect(remove).toHaveBeenCalledTimes(1);
    const signal = read.mock.lastCall![1]!;
    view.unmount();
    expect(signal.aborted).toBe(true);
    pending.resolve([broad]);
  });

  it('opens a linked rule section on mount without making a mutation', async () => {
    window.history.replaceState(null, '', '/patrol/activity#patrol-suppression-rules');
    render(() => <PatrolSuppressionRules />);
    await screen.findByText(`Rule ID: ${manual.id}`);
    expect(document.getElementById('patrol-suppression-rules')).toHaveAttribute('open');
    expect(remove).not.toHaveBeenCalled();
  });

  it('honours router hash state before browser history has caught up', async () => {
    // Solid Router can mount the Activity view before its pushState effect.
    expect(window.location.hash).toBe('');
    render(() => <PatrolSuppressionRules openForLink />);
    await screen.findByText(`Rule ID: ${manual.id}`);
    expect(document.getElementById('patrol-suppression-rules')).toHaveAttribute('open');
    expect(read).toHaveBeenCalledTimes(1);
    expect(remove).not.toHaveBeenCalled();
  });
});
