import { For, Show, createMemo, createSignal, createUniqueId } from 'solid-js';
import RotateCcw from 'lucide-solid/icons/rotate-ccw';

import { Button } from '@/components/shared/Button';
import { Card } from '@/components/shared/Card';
import { FormSelect } from '@/components/shared/FormSelect';
import { ThresholdPairValidationBanner } from './Thresholds/ThresholdPairValidationBanner';
import {
  MAX_BACKUP_FRESHNESS_HOURS,
  MIN_BACKUP_FRESHNESS_HOURS,
  type GuestBackupFreshnessCandidate,
  type GuestBackupFreshnessRow,
  type GuestBackupFreshnessTarget,
} from '@/features/alerts/thresholds/guestBackupFreshnessModel';
import {
  getBackupFreshStaleValidationError,
  type ThresholdPairIssue,
} from '@/features/alerts/thresholds/helpers';

interface BackupGuestFreshnessOverridesCardProps {
  globalFreshHours: number;
  globalStaleHours: number;
  rows: GuestBackupFreshnessRow[];
  availableCandidates: GuestBackupFreshnessCandidate[];
  readOnly?: boolean;
  onAddDraft: (storageId: string) => void;
  onUpdateFreshness: (
    target: GuestBackupFreshnessTarget,
    freshHours: number | undefined,
    staleHours: number | undefined,
  ) => void;
  onResetFreshness: (target: GuestBackupFreshnessTarget) => void;
}

function GuestHoursInput(props: {
  label: string;
  guestName: string;
  value: number | undefined;
  placeholder: number;
  readOnly?: boolean;
  autoFocus?: boolean;
  onChange: (value: number | undefined) => void;
}) {
  const [outOfRange, setOutOfRange] = createSignal(false);
  const inputId = `guest-backup-hours-${createUniqueId()}`;
  const shownValue = () => (props.value !== undefined ? String(props.value) : '');

  return (
    <div class="flex flex-col gap-1">
      <label
        for={inputId}
        class="text-[11px] font-medium uppercase tracking-wide text-muted sm:sr-only"
      >
        {props.label}
      </label>
      <div class="flex items-center gap-1">
        <input
          id={inputId}
          ref={(input) => {
            queueMicrotask(() => {
              if (!props.autoFocus || !input.isConnected) return;
              input.focus();
              input.select();
            });
          }}
          type="number"
          min={MIN_BACKUP_FRESHNESS_HOURS}
          max={MAX_BACKUP_FRESHNESS_HOURS}
          step={1}
          disabled={Boolean(props.readOnly)}
          aria-label={`${props.label} for ${props.guestName}`}
          aria-invalid={outOfRange() ? 'true' : undefined}
          placeholder={String(props.placeholder)}
          title={
            outOfRange()
              ? `Enter ${MIN_BACKUP_FRESHNESS_HOURS} to ${MAX_BACKUP_FRESHNESS_HOURS} hours`
              : `Leave blank to inherit Global Defaults (${props.placeholder}h)`
          }
          value={shownValue()}
          class={`min-h-11 w-20 rounded-sm border px-2 py-1 text-center text-sm tabular-nums sm:min-h-0 sm:py-0.5 ${
            outOfRange()
              ? 'border-red-500 bg-surface text-base-content focus:border-red-500 focus:outline-hidden focus:ring-1 focus:ring-red-500'
              : 'border-border bg-surface text-base-content focus:border-blue-500 focus:outline-hidden focus:ring-1 focus:ring-blue-500'
          } ${props.readOnly ? 'cursor-not-allowed opacity-70' : ''}`.trim()}
          onInput={(event) => {
            if (props.readOnly) return;
            const raw = event.currentTarget.value.trim();
            if (raw === '') {
              setOutOfRange(false);
              props.onChange(undefined);
              return;
            }
            const parsed = Number(raw);
            if (!Number.isFinite(parsed)) return;
            if (parsed < MIN_BACKUP_FRESHNESS_HOURS) {
              setOutOfRange(true);
              return;
            }
            setOutOfRange(false);
            const clamped = Math.min(MAX_BACKUP_FRESHNESS_HOURS, Math.round(parsed));
            if (parsed > MAX_BACKUP_FRESHNESS_HOURS) {
              event.currentTarget.value = String(clamped);
            }
            props.onChange(clamped);
          }}
          onBlur={(event) => {
            if (!outOfRange()) return;
            setOutOfRange(false);
            event.currentTarget.value = shownValue();
          }}
        />
        <span class="text-xs text-muted" aria-hidden="true">
          h
        </span>
      </div>
    </div>
  );
}

const formatGuestMeta = (row: GuestBackupFreshnessRow): string => {
  const parts: string[] = [];
  if (row.vmid !== undefined) {
    parts.push(`${row.resourceType} ${row.vmid}`);
  } else if (row.resourceType !== 'Guest') {
    parts.push(row.resourceType);
  }
  if (row.instance && row.instance !== row.node) parts.push(row.instance);
  if (row.node) parts.push(row.node);
  if (row.isOfflineOrMissing) {
    parts.push('saved override');
  }
  return parts.join(' · ');
};

const guestLabel = ({ instance, name, vmid, resourceType }: GuestBackupFreshnessTarget) => {
  const label = instance ? `${instance} · ${name}` : name;
  return vmid === undefined ? label : `${label} (${resourceType} ${vmid})`;
};

interface GuestOption {
  storageId: string;
  label: string;
}

interface GuestOptionGroup {
  label: string;
  items: GuestOption[];
}

const sameGuestOptions = (left: GuestOption[], right: GuestOption[]): boolean =>
  left.length === right.length &&
  left.every(
    (option, index) =>
      option.storageId === right[index].storageId && option.label === right[index].label,
  );

export function BackupGuestFreshnessOverridesCard(props: BackupGuestFreshnessOverridesCardProps) {
  const [selectedStorageId, setSelectedStorageId] = createSignal('');
  const [focusStorageId, setFocusStorageId] = createSignal<string | null>(null);
  const pickerId = `backup-guest-freshness-picker-${createUniqueId()}`;

  // There is an option for every guest, and every live update sends new candidate
  // objects. A node whose guests still read the same keeps its group, so its
  // options stay in the page instead of being built again.
  const groupedCandidates = createMemo<GuestOptionGroup[]>((previous) => {
    const groups = new Map<string, GuestOption[]>();
    for (const candidate of props.availableCandidates) {
      const option = { storageId: candidate.storageId, label: guestLabel(candidate) };
      const existing = groups.get(candidate.groupLabel);
      if (existing) {
        existing.push(option);
      } else {
        groups.set(candidate.groupLabel, [option]);
      }
    }
    const previousByLabel = new Map(previous.map((group) => [group.label, group]));
    return Array.from(groups, ([label, items]) => {
      const kept = previousByLabel.get(label);
      return kept && sameGuestOptions(kept.items, items) ? kept : { label, items };
    });
  }, []);

  const resolvedSelectedId = createMemo(() => {
    const current = selectedStorageId();
    if (current && props.availableCandidates.some((candidate) => candidate.storageId === current)) {
      return current;
    }
    return props.availableCandidates[0]?.storageId ?? '';
  });

  const handleAddGuest = () => {
    if (props.readOnly) return;
    const storageId = resolvedSelectedId();
    if (!storageId) return;
    setFocusStorageId(storageId);
    props.onAddDraft(storageId);
    setSelectedStorageId('');
  };

  const rowPairIssues = createMemo<ThresholdPairIssue[]>(() => {
    const issues: ThresholdPairIssue[] = [];
    for (const row of props.rows) {
      const error = getBackupFreshStaleValidationError(row.freshHours, row.staleHours);
      if (!error || row.freshHours === undefined || row.staleHours === undefined) continue;
      const fresh = row.freshHours;
      const stale = row.staleHours;
      issues.push({
        id: `guest-backup-fresh-stale-${row.storageId}`,
        message: `${guestLabel(row)}: Stale Hours (${stale}h) must be greater than or equal to Fresh Hours (${fresh}h).`,
        quickFixes: [
          {
            label: `Set Stale Hours to ${fresh}`,
            apply: () => props.onUpdateFreshness(row, fresh, fresh),
          },
          {
            label: `Set Fresh Hours to ${stale}`,
            apply: () => props.onUpdateFreshness(row, stale, stale),
          },
        ],
      });
    }
    return issues;
  });

  const totalGuestsAvailable = () => props.rows.length + props.availableCandidates.length;

  // Key rows by stable storageId so typing in Fresh/Stale Hours updates the
  // reactive row in place without remounting inputs or losing focus.
  const rowByStorageId = createMemo(() => {
    const map = new Map<string, GuestBackupFreshnessRow>();
    for (const row of props.rows) {
      map.set(row.storageId, row);
    }
    return map;
  });
  const rowStorageIds = createMemo(() => props.rows.map((row) => row.storageId), [], {
    equals: (prev, next) =>
      prev.length === next.length && prev.every((id, index) => id === next[index]),
  });

  return (
    <Card padding="md" tone="card" class="mt-6" data-testid="backup-guest-freshness-overrides-card">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div class="min-w-0 flex-1">
          <h3 class="text-sm font-semibold text-base-content">Per-guest backup freshness</h3>
          <p class="mt-1 text-xs leading-relaxed text-muted">
            For guests on a different backup cycle, such as weekly VMs. Coverage and Patrol use the
            guest's Stale Hours too. Blank fields use Global Defaults, and backup-age alerts keep
            their own schedule.
          </p>
        </div>

        <Show when={!props.readOnly && props.availableCandidates.length > 0}>
          <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:shrink-0">
            <FormSelect
              id={pickerId}
              label="Choose a guest to override backup freshness"
              labelClass="sr-only"
              density="compact"
              fieldClass="w-full sm:w-56"
              value={resolvedSelectedId()}
              onChange={(event) => setSelectedStorageId(event.currentTarget.value)}
            >
              <For each={groupedCandidates()}>
                {(group) => (
                  <optgroup label={group.label}>
                    <For each={group.items}>
                      {(candidate) => (
                        <option value={candidate.storageId}>{candidate.label}</option>
                      )}
                    </For>
                  </optgroup>
                )}
              </For>
            </FormSelect>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11 shrink-0 sm:min-h-0"
              onClick={handleAddGuest}
            >
              Add guest
            </Button>
          </div>
        </Show>
      </div>

      <Show
        when={props.rows.length > 0}
        fallback={
          <p class="mt-4 text-xs text-muted" data-testid="backup-guest-freshness-empty">
            {totalGuestsAvailable() > 0
              ? `All guests currently use Global Defaults (${props.globalFreshHours}h fresh, ${props.globalStaleHours}h stale).`
              : 'No Proxmox VMs or containers found yet.'}
          </p>
        }
      >
        <div class="mt-4 overflow-hidden rounded-md border border-border">
          <div
            class="hidden grid-cols-[minmax(0,1fr)_auto_auto_auto] items-center gap-3 border-b border-border bg-surface-alt px-3 py-2 text-[11px] font-semibold uppercase tracking-wide text-muted sm:grid"
            aria-hidden="true"
          >
            <span>Guest</span>
            <span class="w-24 text-center">Fresh Hours</span>
            <span class="w-24 text-center">Stale Hours</span>
            <Show when={!props.readOnly} fallback={<span />}>
              <span class="w-20 text-right">Action</span>
            </Show>
          </div>

          <ul
            class="divide-y divide-border"
            data-testid="backup-guest-freshness-list"
            aria-label="Per-guest backup freshness overrides"
          >
            <For each={rowStorageIds()}>
              {(storageId) => {
                const row = () => rowByStorageId().get(storageId);
                return (
                  <Show when={row()}>
                    {(currentRow) => {
                      const meta = () => formatGuestMeta(currentRow());
                      const showEffectiveHint = () =>
                        currentRow().hasSavedOverride &&
                        (currentRow().freshHours === undefined ||
                          currentRow().staleHours === undefined);
                      const isInverted = () =>
                        currentRow().freshHours !== undefined &&
                        currentRow().staleHours !== undefined &&
                        currentRow().freshHours! > currentRow().staleHours!;

                      return (
                        <li
                          class="flex flex-col gap-3 px-3 py-3 sm:grid sm:grid-cols-[minmax(0,1fr)_auto_auto_auto] sm:items-center sm:gap-3"
                          data-testid={`backup-guest-freshness-row-${storageId}`}
                        >
                          <div class="min-w-0">
                            <div class="flex flex-wrap items-center gap-1.5">
                              <span class="truncate text-sm font-medium text-base-content">
                                {currentRow().name}
                              </span>
                              <Show when={currentRow().hasSavedOverride}>
                                <span class="rounded-sm bg-blue-100 px-1.5 py-0.5 text-[11px] font-medium text-blue-800 dark:bg-blue-900/40 dark:text-blue-200">
                                  Custom
                                </span>
                              </Show>
                            </div>
                            <Show when={meta()}>
                              <p class="mt-0.5 break-words text-xs text-muted">{meta()}</p>
                            </Show>
                            <Show when={showEffectiveHint() && !isInverted()}>
                              <p class="mt-0.5 text-xs text-muted">
                                Effective: {currentRow().effectiveFreshHours}h fresh ·{' '}
                                {currentRow().effectiveStaleHours}h stale
                              </p>
                            </Show>
                          </div>

                          <div class="flex flex-wrap items-end gap-3 sm:contents">
                            <div class="sm:flex sm:w-24 sm:justify-center">
                              <GuestHoursInput
                                label="Fresh Hours"
                                guestName={guestLabel(currentRow())}
                                value={currentRow().freshHours}
                                placeholder={props.globalFreshHours}
                                readOnly={props.readOnly}
                                autoFocus={focusStorageId() === storageId}
                                onChange={(nextFresh) => {
                                  const latest = currentRow();
                                  props.onUpdateFreshness(latest, nextFresh, latest.staleHours);
                                }}
                              />
                            </div>

                            <div class="sm:flex sm:w-24 sm:justify-center">
                              <GuestHoursInput
                                label="Stale Hours"
                                guestName={guestLabel(currentRow())}
                                value={currentRow().staleHours}
                                placeholder={props.globalStaleHours}
                                readOnly={props.readOnly}
                                onChange={(nextStale) => {
                                  const latest = currentRow();
                                  props.onUpdateFreshness(latest, latest.freshHours, nextStale);
                                }}
                              />
                            </div>

                            <Show when={!props.readOnly} fallback={<div class="hidden sm:block" />}>
                              <div class="ml-auto flex sm:ml-0 sm:w-20 sm:justify-end">
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  class="min-h-11 sm:min-h-0"
                                  aria-label={
                                    currentRow().hasSavedOverride
                                      ? `Reset backup freshness override for ${guestLabel(currentRow())}`
                                      : `Remove ${guestLabel(currentRow())} from backup freshness overrides`
                                  }
                                  onClick={() => {
                                    if (focusStorageId() === storageId) {
                                      setFocusStorageId(null);
                                    }
                                    props.onResetFreshness(currentRow());
                                  }}
                                >
                                  <RotateCcw class="mr-1 h-3.5 w-3.5" aria-hidden="true" />
                                  {currentRow().hasSavedOverride ? 'Reset' : 'Remove'}
                                </Button>
                              </div>
                            </Show>
                          </div>
                        </li>
                      );
                    }}
                  </Show>
                );
              }}
            </For>
          </ul>
        </div>
      </Show>

      <ThresholdPairValidationBanner
        issues={rowPairIssues()}
        hideQuickFixes={Boolean(props.readOnly)}
      />
    </Card>
  );
}
