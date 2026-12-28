import { createSignal } from 'solid-js';
import { fireEvent, render, screen } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';

import { BackupGuestFreshnessOverridesCard } from '../BackupGuestFreshnessOverridesCard';
import {
  applyGuestBackupFreshnessUpdate,
  resolveGuestBackupFreshnessState,
} from '@/features/alerts/thresholds/guestBackupFreshnessModel';
import type { BackupAlertConfig, RawOverrideConfig } from '@/types/alerts';
import type { Override } from '@/features/alerts/thresholds/types';
import type { Resource as UnifiedResource } from '@/types/resource';

const makeGuest = (id: string, name: string, vmid: number, node = 'pve1'): UnifiedResource =>
  ({
    id,
    name,
    type: 'vm',
    status: 'running',
    platformId: 'cluster1',
    proxmox: { vmid, node, instance: 'cluster1' },
  }) as unknown as UnifiedResource;

const defaultBackupConfig: BackupAlertConfig = {
  enabled: true,
  warningDays: 7,
  criticalDays: 14,
  freshHours: 24,
  staleHours: 72,
  alertOrphaned: true,
  ignoreVMIDs: [],
};

describe('BackupGuestFreshnessOverridesCard', () => {
  it('adds a guest, saves custom Fresh/Stale Hours, validates inverted pairs with quick-fixes, and resets cleanly', () => {
    const guests = [
      makeGuest('cluster1:pve1:101', 'daily-app', 101),
      makeGuest('cluster1:pve1:105', 'weekly-archive', 105),
    ];

    const [overrides, setOverrides] = createSignal<Override[]>([]);
    const [rawOverridesConfig, setRawOverridesConfig] = createSignal<
      Record<string, RawOverrideConfig>
    >({});
    const [draftIds, setDraftIds] = createSignal<string[]>([]);

    const Harness = () => {
      const state = () =>
        resolveGuestBackupFreshnessState({
          guests,
          overrides: overrides(),
          rawOverridesConfig: rawOverridesConfig(),
          backupDefaults: defaultBackupConfig,
          draftStorageIds: draftIds(),
        });

      return (
        <BackupGuestFreshnessOverridesCard
          globalFreshHours={state().globalFreshHours}
          globalStaleHours={state().globalStaleHours}
          rows={state().rows}
          availableCandidates={state().availableCandidates}
          onAddDraft={(storageId) =>
            setDraftIds((prev) => (prev.includes(storageId) ? prev : [...prev, storageId]))
          }
          onUpdateFreshness={(target, freshHours, staleHours) => {
            setDraftIds((prev) =>
              prev.includes(target.storageId) ? prev : [...prev, target.storageId],
            );
            const next = applyGuestBackupFreshnessUpdate({
              overrides: overrides(),
              rawOverridesConfig: rawOverridesConfig(),
              backupDefaults: defaultBackupConfig,
              target,
              freshHours,
              staleHours,
            });
            setOverrides(next.overrides);
            setRawOverridesConfig(next.rawOverridesConfig);
          }}
          onResetFreshness={(target) => {
            setDraftIds((prev) => prev.filter((id) => id !== target.storageId));
            const next = applyGuestBackupFreshnessUpdate({
              overrides: overrides(),
              rawOverridesConfig: rawOverridesConfig(),
              backupDefaults: defaultBackupConfig,
              target,
              freshHours: undefined,
              staleHours: undefined,
            });
            setOverrides(next.overrides);
            setRawOverridesConfig(next.rawOverridesConfig);
          }}
        />
      );
    };

    render(() => <Harness />);

    expect(screen.getByTestId('backup-guest-freshness-empty')).toHaveTextContent(
      'All guests currently use Global Defaults (24h fresh, 72h stale).',
    );

    const picker = screen.getByLabelText(
      'Choose a guest to override backup freshness',
    ) as HTMLSelectElement;
    expect(picker.labels).toHaveLength(1);
    expect(picker.className).toContain('form-select-arrow');
    fireEvent.change(picker, { target: { value: 'guest:cluster1:105' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add guest' }));

    const freshInput = screen.getByLabelText(
      'Fresh Hours for cluster1 · weekly-archive (VM 105)',
    ) as HTMLInputElement;
    const staleInput = screen.getByLabelText(
      'Stale Hours for cluster1 · weekly-archive (VM 105)',
    ) as HTMLInputElement;

    fireEvent.input(freshInput, { target: { value: '192' } });
    expect(rawOverridesConfig()['guest:cluster1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
    });
    // Partial override shows effective stale clamped to Fresh Hours.
    expect(screen.getByText('Effective: 192h fresh · 192h stale')).toBeInTheDocument();

    // Inverted pair surfaces inline alert and 1-click quick-fix without clobbering Fresh Hours.
    fireEvent.input(staleInput, { target: { value: '120' } });
    expect(screen.getByRole('alert')).toHaveTextContent(
      'cluster1 · weekly-archive (VM 105): Stale Hours (120h) must be greater than or equal to Fresh Hours (192h).',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Set Stale Hours to 192' }));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(rawOverridesConfig()['guest:cluster1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      staleHours: 192,
    });

    fireEvent.input(staleInput, { target: { value: '216' } });
    expect(rawOverridesConfig()['guest:cluster1:105']?.backup?.staleHours).toBe(216);

    // Reset clears the override and returns to the empty state.
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Reset backup freshness override for cluster1 · weekly-archive (VM 105)',
      }),
    );
    expect(rawOverridesConfig()).toEqual({});
    expect(screen.getByTestId('backup-guest-freshness-empty')).toBeInTheDocument();
  });

  it('hides picker, Reset buttons, and disables inputs in read-only sessions', () => {
    const guests = [makeGuest('cluster1:pve1:105', 'weekly-archive', 105)];
    const state = resolveGuestBackupFreshnessState({
      guests,
      overrides: [],
      rawOverridesConfig: {
        'guest:cluster1:105': {
          backup: {
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 192,
            staleHours: 216,
          },
        },
      },
      backupDefaults: defaultBackupConfig,
    });

    render(() => (
      <BackupGuestFreshnessOverridesCard
        globalFreshHours={state.globalFreshHours}
        globalStaleHours={state.globalStaleHours}
        rows={state.rows}
        availableCandidates={state.availableCandidates}
        readOnly={true}
        onAddDraft={vi.fn()}
        onUpdateFreshness={vi.fn()}
        onResetFreshness={vi.fn()}
      />
    ));

    expect(screen.queryByLabelText('Choose a guest to override backup freshness')).toBeNull();
    expect(screen.queryByRole('button', { name: /Reset backup freshness/ })).toBeNull();
    expect(
      screen.getByLabelText('Fresh Hours for cluster1 · weekly-archive (VM 105)'),
    ).toBeDisabled();
    expect(
      screen.getByLabelText('Stale Hours for cluster1 · weekly-archive (VM 105)'),
    ).toBeDisabled();
  });

  it('identifies matching guests on same-named nodes before and after adding them', () => {
    const guests = ['east', 'west'].map((instance) => ({
      ...makeGuest(`${instance}:pve1:101`, 'db', 101),
      platformId: instance,
      proxmox: { instance, node: 'pve1', vmid: 101 },
    }));
    const [drafts, setDrafts] = createSignal<string[]>([]);
    const state = () =>
      resolveGuestBackupFreshnessState({
        guests,
        overrides: [],
        rawOverridesConfig: {},
        backupDefaults: defaultBackupConfig,
        draftStorageIds: drafts(),
      });
    render(() => (
      <BackupGuestFreshnessOverridesCard
        globalFreshHours={24}
        globalStaleHours={72}
        rows={state().rows}
        availableCandidates={state().availableCandidates}
        onAddDraft={(id) => setDrafts([...drafts(), id])}
        onUpdateFreshness={vi.fn()}
        onResetFreshness={vi.fn()}
      />
    ));
    for (const site of ['west', 'east']) {
      const label = `${site} · db (VM 101)`;
      const id = `guest:${site}:101`;
      expect(screen.getByRole('option', { name: label })).toHaveValue(id);
      fireEvent.change(screen.getByRole('combobox'), { target: { value: id } });
      fireEvent.click(screen.getByRole('button', { name: 'Add guest' }));
      const row = screen.getByTestId(`backup-guest-freshness-row-${id}`);
      expect(row).toHaveTextContent(`VM 101 · ${site} · pve1`);
      expect(row).toContainElement(screen.getByLabelText(`Fresh Hours for ${label}`));
    }
  });

  it('keeps the guest options in the page through updates that change nothing in them', () => {
    const [guests, setGuests] = createSignal([
      makeGuest('cluster1:pve1:101', 'app', 101),
      makeGuest('cluster1:pve2:102', 'db', 102, 'pve2'),
    ]);
    render(() => (
      <BackupGuestFreshnessOverridesCard
        globalFreshHours={24}
        globalStaleHours={72}
        rows={[]}
        availableCandidates={
          resolveGuestBackupFreshnessState({
            guests: guests(),
            overrides: [],
            rawOverridesConfig: {},
            backupDefaults: defaultBackupConfig,
          }).availableCandidates
        }
        onAddDraft={vi.fn()}
        onUpdateFreshness={vi.fn()}
        onResetFreshness={vi.fn()}
      />
    ));
    const options = () => screen.getAllByRole('option') as HTMLOptionElement[];
    const before = options();
    expect(before.map((option) => option.textContent)).toEqual([
      'cluster1 · app (VM 101)',
      'cluster1 · db (VM 102)',
    ]);

    setGuests([
      makeGuest('cluster1:pve1:101', 'app', 101),
      makeGuest('cluster1:pve2:102', 'db', 102, 'pve2'),
    ]);
    expect(options()[0]).toBe(before[0]);
    expect(options()[1]).toBe(before[1]);

    setGuests([
      makeGuest('cluster1:pve1:101', 'app', 101),
      makeGuest('cluster1:pve2:102', 'database', 102, 'pve2'),
      makeGuest('cluster1:pve2:103', 'mail', 103, 'pve2'),
    ]);
    expect(options()[0]).toBe(before[0]);
    expect(options().map((option) => option.textContent)).toEqual([
      'cluster1 · app (VM 101)',
      'cluster1 · database (VM 102)',
      'cluster1 · mail (VM 103)',
    ]);
    expect(options().map((option) => option.value)).toEqual([
      'guest:cluster1:101',
      'guest:cluster1:102',
      'guest:cluster1:103',
    ]);
  });
});
