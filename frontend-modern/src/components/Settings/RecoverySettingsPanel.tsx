import { InlineNotice } from '@/components/shared/InlineNotice';
import { Component, Show, For, Accessor, Setter, createUniqueId } from 'solid-js';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { FormSelect } from '@/components/shared/FormSelect';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { getShippedDocUrl } from '@/utils/docsLinks';
import {
  BACKUP_INTERVAL_MAX_MINUTES,
  BACKUP_INTERVAL_OPTIONS,
} from '@/utils/systemSettingsPresentation';
import { createBoundedIntegerInputHandlers } from './boundedIntegerInput';

export interface RecoverySettingsPanelProps {
  backupPollingEnabled: Accessor<boolean>;
  setBackupPollingEnabled: Setter<boolean>;
  backupPollingInterval: Accessor<number>;
  setBackupPollingInterval: Setter<number>;
  backupPollingCustomMinutes: Accessor<number>;
  setBackupPollingCustomMinutes: Setter<number>;
  backupPollingUseCustom: Accessor<boolean>;
  setBackupPollingUseCustom: Setter<boolean>;
  backupPollingEnvLocked: () => boolean;
  backupIntervalSelectValue: () => string;
  backupIntervalSummary: () => string;
  setHasUnsavedChanges: Setter<boolean>;

  // Export/Import handlers
  showExportDialog: Accessor<boolean>;
  setShowExportDialog: (open: boolean) => void;
  showImportDialog: Accessor<boolean>;
  setShowImportDialog: (open: boolean) => void;
}

export const RecoverySettingsPanel: Component<RecoverySettingsPanelProps> = (props) => {
  const backupPollingTitleId = `settings-recovery-${createUniqueId()}-backup-polling-title`;
  const customIntervalInput = createBoundedIntegerInputHandlers({
    min: 1,
    max: BACKUP_INTERVAL_MAX_MINUTES,
    current: () => props.backupPollingCustomMinutes(),
    commit: (minutes) => {
      if (props.backupPollingEnvLocked()) return;
      props.setBackupPollingCustomMinutes(minutes);
      props.setBackupPollingInterval(minutes * 60);
      props.setHasUnsavedChanges(true);
    },
  });

  return (
    <SettingsPanel title="Recovery" noPadding hideTitle bodyClass="divide-y divide-border">
      {/* Backup Polling Section */}
      <div class="p-4 sm:p-6">
        <section class="space-y-3">
          <h3 class="flex items-center gap-2 text-sm font-medium text-base-content">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor">
              <circle cx="12" cy="12" r="9" stroke-width="2" />
              <path
                d="M12 7v5l3 3"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            Backup polling
          </h3>
          <p class="text-xs text-muted">
            How often Pulse reads Proxmox backups and snapshots. Longer intervals reduce disk and
            API load.
          </p>

          <div class="space-y-3">
            {/* Enable toggle */}
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <p id={backupPollingTitleId} class="text-sm font-medium text-base-content">
                  Enable backup polling
                </p>
                <p id={`${backupPollingTitleId}-help`} class="text-xs text-muted">
                  Required for workload backup status, storage snapshots, and alerting.
                </p>
              </div>
              <label class="relative inline-flex items-center cursor-pointer">
                <input
                  type="checkbox"
                  class="sr-only peer"
                  checked={props.backupPollingEnabled()}
                  disabled={props.backupPollingEnvLocked()}
                  aria-labelledby={backupPollingTitleId}
                  aria-describedby={`${backupPollingTitleId}-help`}
                  onChange={(e) => {
                    props.setBackupPollingEnabled(e.currentTarget.checked);
                    if (!props.backupPollingEnvLocked()) {
                      props.setHasUnsavedChanges(true);
                    }
                  }}
                />
                <div class="w-11 h-6 bg-slate-300 dark:bg-slate-600 peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-blue-600 dark:peer-focus-visible:outline-blue-400 rounded-full peer peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:rounded-full after:h-5 after:w-5 after:transition-all peer-checked:bg-blue-600 peer-disabled:opacity-50"></div>
              </label>
            </div>

            {/* Polling interval options */}
            <Show when={props.backupPollingEnabled()}>
              <div class="space-y-3 rounded-md border border-border p-3">
                <FormSelect
                  id="recovery-backup-polling-interval"
                  label={
                    <span>
                      <span class="block text-sm font-medium text-base-content">
                        Polling interval
                      </span>
                      <span aria-hidden="true" class="block text-xs font-normal text-muted">
                        {props.backupIntervalSummary()}
                      </span>
                    </span>
                  }
                  value={props.backupIntervalSelectValue()}
                  disabled={props.backupPollingEnvLocked()}
                  onChange={(e) => {
                    const value = e.currentTarget.value;
                    if (value === 'custom') {
                      props.setBackupPollingUseCustom(true);
                      const minutes = Math.max(1, props.backupPollingCustomMinutes());
                      props.setBackupPollingInterval(minutes * 60);
                    } else {
                      props.setBackupPollingUseCustom(false);
                      const seconds = parseInt(value, 10);
                      if (!Number.isNaN(seconds)) {
                        props.setBackupPollingInterval(seconds);
                        if (seconds > 0) {
                          props.setBackupPollingCustomMinutes(
                            Math.max(1, Math.round(seconds / 60)),
                          );
                        }
                      }
                    }
                    if (!props.backupPollingEnvLocked()) {
                      props.setHasUnsavedChanges(true);
                    }
                  }}
                  fieldBaseClass="flex"
                  fieldClass="flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
                  selectBaseClass="w-full sm:w-auto min-h-10 sm:min-h-9 px-3 py-2.5 text-sm border border-border rounded-md bg-surface disabled:opacity-50"
                >
                  <For each={BACKUP_INTERVAL_OPTIONS}>
                    {(option) => <option value={String(option.value)}>{option.label}</option>}
                  </For>
                  <option value="custom">Custom interval...</option>
                </FormSelect>

                {/* Custom interval input */}
                <Show when={props.backupIntervalSelectValue() === 'custom'}>
                  <div class="space-y-2">
                    <label
                      for="backup-custom-interval-minutes"
                      class="text-xs font-medium text-base-content"
                    >
                      Custom interval (minutes)
                    </label>
                    <div class="flex flex-col sm:flex-row sm:items-center gap-3">
                      <input
                        id="backup-custom-interval-minutes"
                        type="number"
                        min="1"
                        max={BACKUP_INTERVAL_MAX_MINUTES}
                        aria-describedby="backup-custom-interval-range"
                        value={props.backupPollingCustomMinutes()}
                        disabled={props.backupPollingEnvLocked()}
                        onInput={customIntervalInput.onInput}
                        onChange={customIntervalInput.onChange}
                        class="w-full sm:w-24 min-h-10 sm:min-h-9 px-3 py-2.5 text-sm border border-border rounded-md bg-surface disabled:opacity-50"
                      />
                      <span id="backup-custom-interval-range" class="text-xs text-muted">
                        1 - {BACKUP_INTERVAL_MAX_MINUTES} minutes (~7 days max)
                      </span>
                    </div>
                  </div>
                </Show>
              </div>
            </Show>

            {/* Env override warning */}
            <Show when={props.backupPollingEnvLocked()}>
              <div class="flex items-start gap-2 rounded-md border border-amber-200 bg-amber-50 dark:border-amber-700 dark:bg-amber-900/25 p-3 text-xs text-amber-700 dark:text-amber-200">
                <svg
                  class="w-4 h-4 shrink-0 mt-0.5"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z"
                  />
                </svg>
                <div>
                  <p class="font-medium">Environment override detected</p>
                  <p class="mt-1">
                    The <code class="font-mono">ENABLE_BACKUP_POLLING</code> or{' '}
                    <code class="font-mono">BACKUP_POLLING_INTERVAL</code> environment variables are
                    set. Remove them and restart Pulse to manage backup polling here.
                  </p>
                </div>
              </div>
            </Show>
          </div>
        </section>
      </div>

      {/* Backup & Restore Section */}
      <div class="p-4 sm:p-6">
        <SectionHeader
          title="Configuration backup & restore"
          description="An encrypted export of this workspace’s settings, not a full-server backup."
          size="md"
          class="mb-4"
        />
        <p class="mb-4 text-sm text-muted">
          History, availability checks, AI and Patrol settings, TrueNAS/vSphere connections, local
          login credentials and agent enrolment state are not included. See the{' '}
          <ExternalTextLink href={getShippedDocUrl('MIGRATION.md')} class="underline">
            migration guide
          </ExternalTextLink>
          .
        </p>

        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
          {/* Export Section */}
          <div class="rounded-md border border-border bg-surface-alt p-4">
            <div class="flex items-start gap-4">
              <div class="shrink-0 w-12 h-12 bg-blue-500 rounded-md flex items-center justify-center shadow-xs shadow-blue-500">
                {/* Archive/Download Box Icon */}
                <svg
                  class="w-6 h-6 text-white"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                  stroke-width="2"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    d="M20 7l-8-4-8 4m16 0l-8 4m8-4v10l-8 4m0-10L4 7m8 4v10M4 7v10l8 4"
                  />
                </svg>
              </div>
              <div class="flex-1 min-w-0">
                <h3 class="text-base font-semibold text-base-content mb-1">Export Configuration</h3>
                <p class="text-sm text-muted mb-3">Create an encrypted backup package</p>

                {/* Feature list */}
                <ul class="space-y-1 mb-4">
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg
                      class="w-3.5 h-3.5 text-emerald-400"
                      fill="currentColor"
                      viewBox="0 0 20 20"
                    >
                      <path
                        fill-rule="evenodd"
                        d="M16.707 5.293a1 1 0 010 1.414l-8 8a1 1 0 01-1.414 0l-4-4a1 1 0 011.414-1.414L8 12.586l7.293-7.293a1 1 0 011.414 0z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>Proxmox connections & credentials</span>
                  </li>
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg
                      class="w-3.5 h-3.5 text-emerald-400"
                      fill="currentColor"
                      viewBox="0 0 20 20"
                    >
                      <path
                        fill-rule="evenodd"
                        d="M16.707 5.293a1 1 0 010 1.414l-8 8a1 1 0 01-1.414 0l-4-4a1 1 0 011.414-1.414L8 12.586l7.293-7.293a1 1 0 011.414 0z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>Alert thresholds & overrides</span>
                  </li>
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg
                      class="w-3.5 h-3.5 text-emerald-400"
                      fill="currentColor"
                      viewBox="0 0 20 20"
                    >
                      <path
                        fill-rule="evenodd"
                        d="M16.707 5.293a1 1 0 010 1.414l-8 8a1 1 0 01-1.414 0l-4-4a1 1 0 011.414-1.414L8 12.586l7.293-7.293a1 1 0 011.414 0z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>AES-256 encryption</span>
                  </li>
                </ul>

                <button
                  type="button"
                  onClick={() => props.setShowExportDialog(true)}
                  class="w-full sm:w-auto min-h-10 sm:min-h-9 px-4 py-2.5 bg-blue-600 text-white text-sm font-medium rounded-md hover:bg-blue-700 transition-all duration-200 inline-flex items-center justify-center gap-2 shadow-xs hover:shadow-xs"
                >
                  <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4"
                    />
                  </svg>
                  Create Backup
                </button>
              </div>
            </div>
          </div>

          {/* Import Section */}
          <div class="rounded-md border border-border bg-surface-alt p-4">
            <div class="flex items-start gap-4">
              <div class="shrink-0 w-12 h-12 bg-slate-500 rounded-md flex items-center justify-center shadow-xs shadow-gray-500">
                {/* Upload/Restore Icon */}
                <svg
                  class="w-6 h-6 text-white"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                  stroke-width="2"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12"
                  />
                </svg>
              </div>
              <div class="flex-1 min-w-0">
                <h3 class="text-base font-semibold text-base-content mb-1">
                  Restore Configuration
                </h3>
                <p class="text-sm text-muted mb-3">
                  Import from an encrypted configuration file. Back up the destination first.
                </p>

                {/* Feature list */}
                <ul class="space-y-1 mb-4">
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg class="w-3.5 h-3.5 text-blue-500" fill="currentColor" viewBox="0 0 20 20">
                      <path
                        fill-rule="evenodd"
                        d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>Replaces included settings and API-token records</span>
                  </li>
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg class="w-3.5 h-3.5 text-blue-500" fill="currentColor" viewBox="0 0 20 20">
                      <path
                        fill-rule="evenodd"
                        d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>Validates backup before applying</span>
                  </li>
                  <li class="flex items-center gap-2 text-xs text-muted">
                    <svg class="w-3.5 h-3.5 text-blue-500" fill="currentColor" viewBox="0 0 20 20">
                      <path
                        fill-rule="evenodd"
                        d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z"
                        clip-rule="evenodd"
                      />
                    </svg>
                    <span>Requires original passphrase</span>
                  </li>
                </ul>

                <button
                  type="button"
                  onClick={() => props.setShowImportDialog(true)}
                  class="w-full sm:w-auto min-h-10 sm:min-h-9 px-4 py-2.5 bg-slate-600 text-white text-sm font-medium rounded-md hover:bg-slate-700 transition-all duration-200 inline-flex items-center justify-center gap-2 shadow-xs hover:shadow-xs"
                >
                  <svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12"
                    />
                  </svg>
                  Restore Backup
                </button>
              </div>
            </div>
          </div>
        </div>

        <InlineNotice tone="warning" class="mt-4">
          An export holds encrypted credentials. Use a strong passphrase of 12 or more characters,
          and never share it with the file.
        </InlineNotice>
      </div>
    </SettingsPanel>
  );
};
