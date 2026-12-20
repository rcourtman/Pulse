import { createEffect, Show } from 'solid-js';
import { useLocation } from '@solidjs/router';
import {
  ALERT_CONFIG_SCHEDULING_DESCRIPTION,
  ALERT_CONFIG_SCHEDULING_TITLE,
  getAlertConfigQuietHourSuppressOptions,
  getAlertConfigResetDefaultsLabel,
  getAlertConfigResetDefaultsTitle,
} from '@/utils/alertConfigPresentation';
import { AlertCooldownSection } from '../AlertCooldownSection';
import { AlertEscalationSection } from '../AlertEscalationSection';
import { AlertGroupingSection } from '../AlertGroupingSection';
import { AlertDeliveryRoutingSection } from '../AlertDeliveryRoutingSection';
import { AlertQuietHoursSection } from '../AlertQuietHoursSection';
import { AlertRecoverySection } from '../AlertRecoverySection';
import { AlertScheduleSummarySection } from '../AlertScheduleSummarySection';
import { useAlertScheduleState } from '../useAlertScheduleState';
import type { QuietHoursConfig } from '../types';
import type { ScheduleTabProps } from './ScheduleTab';

function ScheduleTabContent(props: ScheduleTabProps) {
  let location: ReturnType<typeof useLocation> | undefined;
  try {
    location = useLocation();
  } catch {
    location = undefined;
  }
  const quietHourSuppressOptions = getAlertConfigQuietHourSuppressOptions().map((option) => ({
    ...option,
  }));
  const scheduleState = useAlertScheduleState(props);
  const destinationsAvailable = () => props.destinationsAvailable?.() !== false;
  const destinationsStatus = () =>
    props.destinationsStatus?.() ?? (destinationsAvailable() ? 'ready' : 'restricted');
  const canWritePolicy = () => props.canWritePolicy?.() !== false;

  createEffect(() => {
    const hash = location?.hash?.replace(/^#/, '') || '';
    if (!hash) return;
    queueMicrotask(() => {
      const target = document.getElementById(hash);
      if (target?.isConnected) {
        target.scrollIntoView?.({ block: 'start' });
      }
    });
  });

  return (
    <div class="space-y-6">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h3 class="text-base font-semibold text-base-content">{ALERT_CONFIG_SCHEDULING_TITLE}</h3>
          <p class="mt-1 text-sm text-muted">{ALERT_CONFIG_SCHEDULING_DESCRIPTION}</p>
        </div>
        <Show when={canWritePolicy()}>
          <button
            type="button"
            onClick={scheduleState.resetToDefaults}
            class="inline-flex min-h-11 items-center gap-2 self-start rounded-md border border-border bg-surface px-3 py-2 text-sm font-medium shadow-xs transition-colors hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:focus-visible:ring-offset-surface"
            title={getAlertConfigResetDefaultsTitle()}
          >
            <svg
              aria-hidden="true"
              class="h-4 w-4"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
              />
            </svg>
            {getAlertConfigResetDefaultsLabel()}
          </button>
        </Show>
      </div>

      <fieldset
        disabled={!canWritePolicy()}
        class="m-0 grid min-w-0 items-start gap-6 border-0 p-0 xl:grid-cols-2 disabled:[&_button]:cursor-not-allowed disabled:[&_button]:opacity-50 disabled:[&_input]:cursor-not-allowed disabled:[&_input]:opacity-65 disabled:[&_select]:cursor-not-allowed disabled:[&_select]:opacity-65"
      >
        <AlertQuietHoursSection
          quietHours={props.quietHours()}
          quietHourSuppressOptions={quietHourSuppressOptions}
          weekdaysOnly={scheduleState.weekdaysOnly()}
          weekendsOnly={scheduleState.weekendsOnly()}
          setQuietHoursEnabled={scheduleState.setQuietHoursEnabled}
          setQuietHoursStart={scheduleState.setQuietHoursStart}
          setQuietHoursEnd={scheduleState.setQuietHoursEnd}
          setQuietHoursTimezone={scheduleState.setQuietHoursTimezone}
          toggleQuietDay={(day: keyof QuietHoursConfig['days']) =>
            scheduleState.toggleQuietDay(day as Parameters<typeof scheduleState.toggleQuietDay>[0])
          }
          setQuietSuppressCategory={scheduleState.setQuietSuppressCategory}
        />

        <AlertCooldownSection
          cooldown={props.cooldown()}
          setCooldownEnabled={scheduleState.setCooldownEnabled}
          setCooldownMinutes={scheduleState.setCooldownMinutes}
          setCooldownMaxAlerts={scheduleState.setCooldownMaxAlerts}
        />

        <AlertGroupingSection
          grouping={props.grouping()}
          setGroupingEnabled={scheduleState.setGroupingEnabled}
          setGroupingWindow={scheduleState.setGroupingWindow}
          setGroupingByNode={scheduleState.setGroupingByNode}
          setGroupingByGuest={scheduleState.setGroupingByGuest}
        />

        <AlertDeliveryRoutingSection
          initialNotify={props.initialNotify()}
          setInitialNotifyTarget={scheduleState.setInitialNotifyTarget}
          destinations={destinationsAvailable() ? props.escalationDestinations() : undefined}
        />

        <AlertRecoverySection
          notifyOnResolve={props.notifyOnResolve()}
          setNotifyOnResolveEnabled={scheduleState.setNotifyOnResolveEnabled}
        />

        <AlertEscalationSection
          escalation={props.escalation()}
          setEscalationEnabled={scheduleState.setEscalationEnabled}
          setEscalationAfter={scheduleState.setEscalationAfter}
          setEscalationNotify={scheduleState.setEscalationNotify}
          destinations={props.escalationDestinations()}
          destinationsAvailable={destinationsAvailable()}
          destinationsStatus={destinationsStatus()}
          setEscalationDestinationIds={scheduleState.setEscalationDestinationIds}
          setEscalationRepeatCritical={scheduleState.setEscalationRepeatCritical}
          setEscalationRepeatEvery={scheduleState.setEscalationRepeatEvery}
          removeEscalationLevel={scheduleState.removeEscalationLevel}
          addEscalationLevel={scheduleState.addEscalationLevel}
          sortEscalationLevelsByDelay={scheduleState.sortEscalationLevelsByDelay}
        />

        <AlertScheduleSummarySection
          quietHours={props.quietHours()}
          cooldown={props.cooldown()}
          grouping={props.grouping()}
          initialNotify={props.initialNotify()}
          notifyOnResolve={props.notifyOnResolve()}
          escalation={props.escalation()}
          quietHourSuppressOptions={quietHourSuppressOptions}
          destinations={destinationsAvailable() ? props.escalationDestinations() : undefined}
        />
      </fieldset>
    </div>
  );
}

export default ScheduleTabContent;
