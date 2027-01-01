import { Component, For, Show } from 'solid-js';
import InfoIcon from 'lucide-solid/icons/info';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { Toggle } from '@/components/shared/Toggle';
import type { ToggleChangeEvent } from '@/components/shared/Toggle';
import {
  getDiscoverySubnetInvalidFormatMessage,
  getDiscoverySubnetRequiredMessage,
  getNetworkDiscoveryModePresentation,
  getNetworkDiscoveryPriorityNotice,
  getNetworkDiscoverySectionPresentation,
  getNetworkDiscoverySubnetPresentation,
} from '@/utils/infrastructureSettingsPresentation';
import { COMMON_DISCOVERY_SUBNETS } from '@/utils/systemSettingsPresentation';
import { restoreFocusAfterBusy } from '@/utils/focusIfLost';
import type { DiscoverySettingsFormProps } from './discoverySettingsModel';

export const DiscoverySettingsForm: Component<DiscoverySettingsFormProps> = (props) => {
  restoreFocusAfterBusy(props.savingDiscoverySettings);
  const priorityNotice = getNetworkDiscoveryPriorityNotice();
  const sectionPresentation = () =>
    getNetworkDiscoverySectionPresentation(props.discoveryEnabled());
  const autoModePresentation = getNetworkDiscoveryModePresentation('auto');
  const customModePresentation = getNetworkDiscoveryModePresentation('custom');
  const subnetPresentation = () => getNetworkDiscoverySubnetPresentation(props.discoveryMode());
  const scanScopeLocked = () =>
    Boolean(props.envOverrides().discoverySubnet || props.savingDiscoverySettings());
  const scanScopeOptionClass = (mode: 'auto' | 'custom') =>
    `flex w-full items-start gap-3 rounded-md border p-2 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-60 ${
      props.discoveryMode() === mode
        ? 'border-blue-200 bg-blue-50 dark:border-blue-700 dark:bg-blue-900/25'
        : scanScopeLocked()
          ? 'border-transparent'
          : 'border-transparent hover:border-border'
    }`;
  const scanScopeIndicatorClass = (mode: 'auto' | 'custom') =>
    `mt-1 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors sm:h-4 sm:w-4 ${
      props.discoveryMode() === mode
        ? 'border-blue-600 bg-blue-600 dark:border-blue-400 dark:bg-blue-500'
        : 'border-slate-300 bg-surface'
    }`;
  const selectDiscoveryMode = (mode: 'auto' | 'custom') => {
    if (scanScopeLocked() || props.discoveryMode() === mode) {
      return;
    }
    void props.handleDiscoveryModeChange(mode);
  };
  const handleScanScopeKeyDown = (
    event: KeyboardEvent & { currentTarget: HTMLButtonElement },
    currentMode: 'auto' | 'custom',
  ) => {
    const direction =
      event.key === 'ArrowRight' || event.key === 'ArrowDown'
        ? 1
        : event.key === 'ArrowLeft' || event.key === 'ArrowUp'
          ? -1
          : 0;
    if (direction === 0) return;

    event.preventDefault();
    const modes = ['auto', 'custom'] as const;
    const currentIndex = modes.indexOf(currentMode);
    const targetMode = modes[(currentIndex + direction + modes.length) % modes.length];
    const target = event.currentTarget
      .closest('[role="radiogroup"]')
      ?.querySelector<HTMLButtonElement>(`[role="radio"][data-scan-scope="${targetMode}"]`);
    // Before saving: both options are disabled while it runs.
    target?.focus();
    selectDiscoveryMode(targetMode);
    // Choosing Custom moves focus to its subnet field, so take it back for arrow keys.
    queueMicrotask(() => target?.focus());
  };

  return (
    <div class="space-y-5">
      <CalloutCard
        tone="warning"
        scale="compact"
        padding="md"
        title={priorityNotice.title}
        icon={<InfoIcon class="h-5 w-5" />}
      >
        <ul class="space-y-1 text-sm">
          <For each={priorityNotice.items}>{(item) => <li>• {item}</li>}</For>
        </ul>
      </CalloutCard>

      <section class="space-y-5">
        <SectionHeader
          title={sectionPresentation().headerTitle}
          description={sectionPresentation().headerDescription}
          size="sm"
          align="left"
        />

        <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div class="text-sm text-muted">
            <p class="font-medium text-base-content">{sectionPresentation().toggleTitle}</p>
            <p id="discovery-toggle-description" class="text-xs text-muted">
              {sectionPresentation().toggleDescription}
            </p>
          </div>
          <Toggle
            checked={props.discoveryEnabled()}
            onChange={async (e: ToggleChangeEvent) => {
              if (props.envOverrides().discoveryEnabled || props.savingDiscoverySettings()) {
                e.preventDefault();
                return;
              }
              const success = await props.handleDiscoveryEnabledChange(e.currentTarget.checked);
              if (!success) {
                e.currentTarget.checked = props.discoveryEnabled();
              }
            }}
            disabled={props.envOverrides().discoveryEnabled || props.savingDiscoverySettings()}
            containerClass="gap-2"
            ariaLabel={sectionPresentation().toggleTitle}
            ariaDescribedBy="discovery-toggle-description"
            label={
              <span class="text-xs font-medium text-muted">
                {sectionPresentation().toggleStateLabel}
              </span>
            }
          />
        </div>

        <Show when={props.discoveryEnabled()}>
          <div class="space-y-4 rounded-md border border-border bg-surface p-3">
            <fieldset class="space-y-2">
              <legend class="text-xs font-medium text-base-content">
                {sectionPresentation().scanScopeLabel}
              </legend>
              <div
                class="space-y-2"
                role="radiogroup"
                aria-label={sectionPresentation().scanScopeLabel}
              >
                <button
                  type="button"
                  role="radio"
                  aria-checked={props.discoveryMode() === 'auto'}
                  data-scan-scope="auto"
                  tabIndex={props.discoveryMode() === 'auto' ? 0 : -1}
                  disabled={scanScopeLocked()}
                  onClick={() => selectDiscoveryMode('auto')}
                  onKeyDown={(event) => handleScanScopeKeyDown(event, 'auto')}
                  class={scanScopeOptionClass('auto')}
                >
                  <span class={scanScopeIndicatorClass('auto')} aria-hidden="true">
                    <Show when={props.discoveryMode() === 'auto'}>
                      <span class="h-2 w-2 rounded-full bg-white" />
                    </Show>
                  </span>
                  <div class="space-y-1">
                    <p class="text-sm font-medium text-base-content">
                      {autoModePresentation.label}
                    </p>
                    <p class="text-xs text-muted">{autoModePresentation.description}</p>
                  </div>
                </button>

                <button
                  type="button"
                  role="radio"
                  aria-checked={props.discoveryMode() === 'custom'}
                  data-scan-scope="custom"
                  tabIndex={props.discoveryMode() === 'custom' ? 0 : -1}
                  disabled={scanScopeLocked()}
                  onClick={() => selectDiscoveryMode('custom')}
                  onKeyDown={(event) => handleScanScopeKeyDown(event, 'custom')}
                  class={scanScopeOptionClass('custom')}
                >
                  <span class={scanScopeIndicatorClass('custom')} aria-hidden="true">
                    <Show when={props.discoveryMode() === 'custom'}>
                      <span class="h-2 w-2 rounded-full bg-white" />
                    </Show>
                  </span>
                  <div class="space-y-1">
                    <p class="text-sm font-medium text-base-content">
                      {customModePresentation.label}
                    </p>
                    <p class="text-xs text-muted">{customModePresentation.description}</p>
                  </div>
                </button>

                <Show when={props.discoveryMode() === 'custom'}>
                  <div
                    role="group"
                    aria-label={sectionPresentation().commonNetworksLabel}
                    class="flex flex-wrap items-center gap-2 pl-9 pr-2"
                  >
                    <span class="text-[0.68rem] uppercase tracking-wide text-muted">
                      {sectionPresentation().commonNetworksLabel}:
                    </span>
                    <For each={COMMON_DISCOVERY_SUBNETS}>
                      {(preset) => {
                        // Read the draft on each use: <For> runs this callback once per
                        // preset, so a captured list would drop earlier picks.
                        const currentSelections = () =>
                          props.parseSubnetList(props.currentDraftSubnetValue());
                        const isActive = () => currentSelections().includes(preset);
                        return (
                          <button
                            type="button"
                            aria-pressed={isActive()}
                            class={`rounded border px-2.5 py-1 text-[0.7rem] transition-colors ${
                              isActive()
                                ? 'border-blue-500 bg-blue-600 text-white dark:border-blue-400 dark:bg-blue-500'
                                : 'border-border text-base-content hover:border-blue-400 hover:bg-blue-50 dark:hover:border-blue-500 dark:hover:bg-blue-900/25'
                            }`}
                            onClick={async () => {
                              if (scanScopeLocked()) {
                                return;
                              }
                              let selections = [...currentSelections()];
                              if (isActive()) {
                                selections = selections.filter((item) => item !== preset);
                              } else {
                                selections.push(preset);
                              }

                              if (selections.length === 0) {
                                props.setDiscoverySubnetDraft('');
                                props.setLastCustomSubnet('');
                                props.setDiscoverySubnetError(getDiscoverySubnetRequiredMessage());
                                return;
                              }

                              const updatedValue = props.normalizeSubnetList(selections.join(', '));
                              props.setDiscoveryMode('custom');
                              props.setDiscoverySubnetDraft(updatedValue);
                              props.setLastCustomSubnet(updatedValue);
                              props.setDiscoverySubnetError(undefined);
                              await props.commitDiscoverySubnet(updatedValue);
                            }}
                            disabled={scanScopeLocked()}
                            classList={{
                              'cursor-not-allowed opacity-60': scanScopeLocked(),
                            }}
                          >
                            {preset}
                          </button>
                        );
                      }}
                    </For>
                  </div>
                </Show>
              </div>
            </fieldset>

            <div class="space-y-2">
              <div class="flex items-center justify-between gap-2">
                <label for="discoverySubnetInput" class="text-xs font-medium text-base-content">
                  {subnetPresentation().label}
                </label>
                <span
                  class="text-slate-400 hover:text-muted"
                  title={subnetPresentation().helpTooltip}
                >
                  <svg
                    aria-hidden="true"
                    class="h-5 w-5 sm:h-4 sm:w-4"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                  >
                    <circle cx="12" cy="12" r="10"></circle>
                    <path d="M12 16v-4"></path>
                    <path d="M12 8h.01"></path>
                  </svg>
                </span>
              </div>
              <input
                id="discoverySubnetInput"
                ref={props.discoverySubnetInputRef}
                type="text"
                value={props.discoverySubnetDraft()}
                placeholder={subnetPresentation().placeholder}
                class={`w-full min-h-10 rounded-md border px-3 py-2.5 text-sm transition-colors focus:outline-hidden focus:ring-2 focus:ring-blue-500 sm:min-h-10 ${
                  props.envOverrides().discoverySubnet
                    ? 'cursor-not-allowed border-amber-300 bg-amber-50 text-amber-800 opacity-60 dark:border-amber-600 dark:bg-amber-900/25 dark:text-amber-200'
                    : 'border-border bg-surface'
                }`}
                disabled={props.envOverrides().discoverySubnet}
                aria-invalid={props.discoverySubnetError() ? 'true' : undefined}
                aria-describedby={
                  props.discoverySubnetError() ? 'discovery-subnet-error' : 'discovery-subnet-help'
                }
                onInput={(e) => {
                  if (props.envOverrides().discoverySubnet) {
                    return;
                  }
                  const rawValue = e.currentTarget.value;
                  props.setDiscoverySubnetDraft(rawValue);
                  if (props.discoveryMode() !== 'custom') {
                    props.setDiscoveryMode('custom');
                  }
                  props.setLastCustomSubnet(rawValue);
                  const trimmed = rawValue.trim();
                  if (!trimmed) {
                    props.setDiscoverySubnetError(undefined);
                    return;
                  }
                  if (!props.isValidCIDR(trimmed)) {
                    props.setDiscoverySubnetError(getDiscoverySubnetInvalidFormatMessage());
                  } else {
                    props.setDiscoverySubnetError(undefined);
                  }
                }}
                onBlur={async (e) => {
                  if (props.envOverrides().discoverySubnet || props.discoveryMode() !== 'custom') {
                    return;
                  }
                  const rawValue = e.currentTarget.value;
                  props.setDiscoverySubnetDraft(rawValue);
                  const trimmed = rawValue.trim();
                  if (!trimmed) {
                    props.setDiscoverySubnetError(getDiscoverySubnetRequiredMessage());
                    return;
                  }
                  if (!props.isValidCIDR(trimmed)) {
                    props.setDiscoverySubnetError(getDiscoverySubnetInvalidFormatMessage());
                    return;
                  }
                  props.setDiscoverySubnetError(undefined);
                  await props.commitDiscoverySubnet(rawValue);
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    (e.currentTarget as HTMLInputElement).blur();
                  }
                }}
              />
              <Show when={props.discoverySubnetError()}>
                <p
                  id="discovery-subnet-error"
                  role="alert"
                  class="text-xs text-red-600 dark:text-red-400"
                >
                  {props.discoverySubnetError()}
                </p>
              </Show>
              <Show when={!props.discoverySubnetError() && props.discoveryMode() === 'auto'}>
                <p id="discovery-subnet-help" class="text-xs text-muted">
                  {subnetPresentation().guidance}
                </p>
              </Show>
              <Show when={!props.discoverySubnetError() && props.discoveryMode() === 'custom'}>
                <p id="discovery-subnet-help" class="text-xs text-muted">
                  {subnetPresentation().guidance}
                </p>
              </Show>
            </div>
          </div>
        </Show>

        <Show when={props.envOverrides().discoveryEnabled || props.envOverrides().discoverySubnet}>
          <div class="rounded-md border border-amber-200 bg-amber-100 p-3 text-xs text-amber-800 dark:border-amber-700 dark:bg-amber-900/25 dark:text-amber-200">
            {sectionPresentation().environmentOverrideMessage}
          </div>
        </Show>
      </section>
    </div>
  );
};
