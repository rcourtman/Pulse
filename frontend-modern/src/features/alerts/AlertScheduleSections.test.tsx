import { createSignal } from 'solid-js';
import { createMemoryHistory, MemoryRouter, Route, useLocation } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AlertCooldownSection } from './AlertCooldownSection';
import { AlertDeliveryRoutingSection } from './AlertDeliveryRoutingSection';
import { AlertEscalationSection } from './AlertEscalationSection';
import { AlertGroupingSection } from './AlertGroupingSection';
import { AlertQuietHoursSection } from './AlertQuietHoursSection';
import { AlertRecoverySection } from './AlertRecoverySection';
import type { CooldownConfig, EscalationConfig, GroupingConfig, QuietHoursConfig } from './types';

function makeQuietHours(overrides: Partial<QuietHoursConfig> = {}): QuietHoursConfig {
  return {
    enabled: true,
    start: '22:00',
    end: '07:00',
    timezone: 'UTC',
    days: {
      monday: true,
      tuesday: true,
      wednesday: true,
      thursday: true,
      friday: true,
      saturday: false,
      sunday: false,
    },
    suppress: {
      performance: true,
      storage: true,
      offline: false,
    },
    ...overrides,
  };
}

describe('Alert schedule sections', () => {
  afterEach(() => {
    cleanup();
  });

  it('associates visible labels with quiet-hours controls', () => {
    render(() => (
      <AlertQuietHoursSection
        quietHours={makeQuietHours()}
        quietHourSuppressOptions={[
          { key: 'performance', label: 'Performance', description: 'CPU and memory alerts' },
          { key: 'storage', label: 'Storage', description: 'Disk alerts' },
          { key: 'offline', label: 'Offline', description: 'Connectivity alerts' },
        ]}
        setQuietHoursEnabled={vi.fn()}
        setQuietHoursStart={vi.fn()}
        setQuietHoursEnd={vi.fn()}
        setQuietHoursTimezone={vi.fn()}
        toggleQuietDay={vi.fn()}
        setQuietSuppressCategory={vi.fn()}
      />
    ));

    expect(screen.getByRole('button', { name: 'Quiet hours Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByLabelText('Start time')).toHaveAttribute('type', 'time');
    expect(screen.getByLabelText('End time')).toHaveAttribute('type', 'time');
    const timezoneSelect = screen.getByRole('combobox', { name: 'Timezone' });
    expect(timezoneSelect).toBeInTheDocument();
    expect(timezoneSelect.closest('.sm\\:col-span-2')).not.toBeNull();
    const performanceCard = screen.getByText('Performance').closest('label');
    expect(performanceCard).toHaveClass('w-full', 'focus-within:ring-2', 'dark:bg-blue-900/25');
    expect(performanceCard).not.toHaveClass('dark:bg-blue-500');
    expect(performanceCard?.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    const mondayButton = screen.getByRole('button', { name: 'Monday' });
    expect(mondayButton).toHaveTextContent('Mon');
    expect(mondayButton).toHaveAttribute('aria-pressed', 'true');
    expect(mondayButton).toHaveClass('min-h-11', 'sm:min-h-0', 'focus-visible:ring-2');
    expect(screen.getByRole('button', { name: 'Thursday' })).toHaveTextContent('Thu');
    expect(screen.getByRole('button', { name: 'Saturday' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    expect(
      screen.getByText('Active days: Weekdays (Mon–Fri) · 00:00–07:00 and 22:00–23:59 each day'),
    ).toBeInTheDocument();
  });

  it('shows per-day split intervals only for valid overnight quiet-hours windows', () => {
    const [quietHours, setQuietHours] = createSignal(
      makeQuietHours({
        start: '22:00',
        end: '07:00',
        days: {
          monday: true,
          tuesday: false,
          wednesday: false,
          thursday: false,
          friday: false,
          saturday: false,
          sunday: false,
        },
      }),
    );

    render(() => (
      <AlertQuietHoursSection
        quietHours={quietHours()}
        quietHourSuppressOptions={[
          { key: 'performance', label: 'Performance', description: 'CPU and memory alerts' },
        ]}
        setQuietHoursEnabled={vi.fn()}
        setQuietHoursStart={vi.fn()}
        setQuietHoursEnd={vi.fn()}
        setQuietHoursTimezone={vi.fn()}
        toggleQuietDay={vi.fn()}
        setQuietSuppressCategory={vi.fn()}
      />
    ));

    expect(
      screen.getByText('Active days: Mon · 00:00–07:00 and 22:00–23:59 each day'),
    ).toBeInTheDocument();

    setQuietHours((current) => ({ ...current, start: '09:00', end: '17:00' }));
    expect(screen.getByText('Active days: Mon')).toBeInTheDocument();
    expect(screen.queryByText(/each day/)).not.toBeInTheDocument();

    setQuietHours((current) => ({ ...current, start: '22:00', end: '22:00' }));
    expect(screen.getByText('Active days: Mon')).toBeInTheDocument();
    expect(screen.queryByText(/each day/)).not.toBeInTheDocument();

    setQuietHours((current) => ({ ...current, start: '22:00', end: '' }));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Start and end times are required for quiet hours.',
    );
    expect(screen.getByText('Active days: Mon')).toBeInTheDocument();
    expect(screen.queryByText(/each day/)).not.toBeInTheDocument();
  });

  it('associates visible labels with cooldown controls', () => {
    const cooldown: CooldownConfig = { enabled: true, minutes: 30, maxAlerts: 3 };

    render(() => (
      <AlertCooldownSection
        cooldown={cooldown}
        setCooldownEnabled={vi.fn()}
        setCooldownMinutes={vi.fn()}
        setCooldownMaxAlerts={vi.fn()}
      />
    ));

    expect(screen.getByRole('button', { name: 'Alert cooldown Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('spinbutton', { name: 'Cooldown period' })).toBeInTheDocument();
    expect(screen.getByRole('spinbutton', { name: 'Max alerts / hour' })).toBeInTheDocument();
  });

  it('associates visible labels with grouping controls and updates live on slider input', () => {
    const grouping: GroupingConfig = { enabled: true, window: 10, byNode: true, byGuest: false };
    const setGroupingWindow = vi.fn();

    render(() => (
      <AlertGroupingSection
        grouping={grouping}
        setGroupingEnabled={vi.fn()}
        setGroupingWindow={setGroupingWindow}
        setGroupingByNode={vi.fn()}
        setGroupingByGuest={vi.fn()}
      />
    ));

    expect(screen.getByRole('button', { name: 'Smart grouping Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    const slider = screen.getByRole('slider', { name: 'Grouping window' });
    expect(slider).toHaveAttribute('aria-valuetext', '10 minutes');
    fireEvent.input(slider, { target: { value: '15' } });
    expect(setGroupingWindow).toHaveBeenCalledWith('15');
    const byNode = screen.getByRole('checkbox', { name: 'By node' });
    expect(byNode).toBeInTheDocument();
    const byNodeCard = byNode.closest('label');
    expect(byNodeCard).toHaveClass('cursor-pointer', 'focus-within:ring-2');
    expect(byNodeCard?.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    expect(screen.getByRole('checkbox', { name: 'By workload' })).toBeInTheDocument();
  });

  it('associates visible labels with escalation controls', () => {
    const escalation: EscalationConfig = {
      enabled: true,
      levels: [{ after: 15, notify: 'email', destinationIds: ['email'] }],
      repeatCritical: true,
      repeatEvery: 30,
    };

    render(() => (
      <AlertEscalationSection
        escalation={escalation}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={vi.fn()}
        destinations={[
          { id: 'email', label: 'Email', kind: 'email', enabled: true },
          { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: false },
        ]}
        setEscalationDestinationIds={vi.fn()}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={vi.fn()}
        removeEscalationLevel={vi.fn()}
        addEscalationLevel={vi.fn()}
      />
    ));

    expect(screen.getByRole('button', { name: 'Alert escalation Enabled' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByText('Level 1')).toBeInTheDocument();
    expect(screen.getByRole('spinbutton', { name: 'After' })).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'Notify' })).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Email' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: /Apprise/ })).not.toBeChecked();
    expect(
      screen.getByRole('button', { name: 'Repeat critical escalation until acknowledged' }),
    ).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('spinbutton', { name: 'Repeat every' })).toHaveValue(30);
    const removeButton = screen.getByRole('button', { name: 'Remove escalation level 1' });
    expect(removeButton).toHaveClass('min-h-11', 'min-w-11', 'sm:min-h-0', 'sm:min-w-0');
    expect(removeButton.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
    const addButton = screen.getByRole('button', { name: 'Add Escalation Level' });
    expect(addButton).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(addButton.querySelector('svg')).toHaveAttribute('aria-hidden', 'true');
  });

  it('associates the initial delivery selector and exposes every destination type', () => {
    render(() => (
      <AlertDeliveryRoutingSection initialNotify="webhook" setInitialNotifyTarget={vi.fn()} />
    ));

    expect(screen.getByRole('combobox', { name: 'Send initial alerts to' })).toHaveValue('webhook');
    expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual([
      'All channels',
      'Email',
      'Webhooks',
      'Apprise',
    ]);
  });

  it('associates the visible recovery heading with its status toggle', () => {
    render(() => (
      <AlertRecoverySection notifyOnResolve={false} setNotifyOnResolveEnabled={vi.fn()} />
    ));

    expect(screen.getByRole('button', { name: 'Recovery notifications Disabled' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });

  it('preserves unlisted IANA timezones and surfaces inline quiet-hours validation errors', () => {
    render(() => (
      <AlertQuietHoursSection
        quietHours={makeQuietHours({ timezone: 'America/Detroit', start: '' })}
        quietHourSuppressOptions={[
          { key: 'performance', label: 'Performance', description: 'CPU and memory alerts' },
        ]}
        setQuietHoursEnabled={vi.fn()}
        setQuietHoursStart={vi.fn()}
        setQuietHoursEnd={vi.fn()}
        setQuietHoursTimezone={vi.fn()}
        toggleQuietDay={vi.fn()}
        setQuietSuppressCategory={vi.fn()}
      />
    ));

    const timezoneSelect = screen.getByRole('combobox', { name: 'Timezone' }) as HTMLSelectElement;
    expect(timezoneSelect.value).toBe('America/Detroit');
    expect(screen.getByRole('option', { name: 'America/Detroit' })).toBeInTheDocument();
    expect(screen.getByLabelText('Start time')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByLabelText('End time')).not.toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Start and end times are required for quiet hours.',
    );
  });

  it('applies dark-mode contrast, focus rings, and 44px mobile targets to escalation and grouping controls', () => {
    render(() => (
      <>
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [{ after: 15, notify: 'all', destinationIds: ['email'] }],
            repeatCritical: false,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[{ id: 'email', label: 'Email', kind: 'email', enabled: true }]}
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
        <AlertGroupingSection
          grouping={{ enabled: true, window: 5, byNode: true, byGuest: false }}
          setGroupingEnabled={vi.fn()}
          setGroupingWindow={vi.fn()}
          setGroupingByNode={vi.fn()}
          setGroupingByGuest={vi.fn()}
        />
      </>
    ));

    const removeButton = screen.getByRole('button', { name: 'Remove escalation level 1' });
    expect(removeButton).toHaveClass('text-red-600', 'dark:text-red-400');

    const emailCheckbox = screen.getByRole('checkbox', { name: 'Email' });
    expect(emailCheckbox).toHaveClass('focus-visible:ring-2', 'focus-visible:ring-blue-500');
    expect(emailCheckbox.closest('label')).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
      'focus-within:ring-2',
    );

    const slider = screen.getByRole('slider', { name: 'Grouping window' });
    expect(slider).toHaveClass('min-h-11', 'sm:min-h-0', 'focus-visible:outline-blue-500');
  });

  it('surfaces immediate grouping, escalation empty/and disabled warnings', () => {
    render(() => (
      <>
        <AlertGroupingSection
          grouping={{ enabled: true, window: 0, byNode: true, byGuest: false }}
          setGroupingEnabled={vi.fn()}
          setGroupingWindow={vi.fn()}
          setGroupingByNode={vi.fn()}
          setGroupingByGuest={vi.fn()}
        />
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [],
            repeatCritical: false,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[]}
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
      </>
    ));

    expect(screen.getByRole('slider', { name: 'Grouping window' })).toHaveAttribute(
      'aria-valuetext',
      '0 minutes (send immediately)',
    );
    expect(screen.getByText('Immediate')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('No escalation levels configured yet.');

    cleanup();

    render(() => (
      <>
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [
              { after: 15, notify: 'email', destinationIds: ['email'] },
              { after: 45, notify: 'webhook', destinationIds: ['webhook:pager'] },
            ],
            repeatCritical: true,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[
            { id: 'email', label: 'Email', kind: 'email', enabled: false },
            { id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true },
          ]}
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
      </>
    ));

    expect(screen.getByText('Level 1')).toBeInTheDocument();
    expect(screen.getByText('Level 2')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove escalation level 1' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Remove escalation level 2' })).toBeInTheDocument();
    expect(
      screen.getByText(/All selected destinations for this level are currently disabled/),
    ).toBeInTheDocument();
  });

  it('warns on disabled initial delivery with one-click All channels recovery and Notifications link', () => {
    const setInitialNotifyTarget = vi.fn();

    render(() => (
      <AlertDeliveryRoutingSection
        initialNotify="email"
        setInitialNotifyTarget={setInitialNotifyTarget}
        destinations={[
          { id: 'email', label: 'Email', kind: 'email', enabled: false },
          { id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true },
        ]}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent(
      'Email is currently disabled, so initial and recovery alerts will not be sent.',
    );
    const switchButton = screen.getByRole('button', { name: 'Switch to All channels' });
    expect(switchButton).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(switchButton);
    expect(setInitialNotifyTarget).toHaveBeenCalledWith('all');

    const notificationsLink = screen.getByRole('link', { name: /Open Notifications/ });
    expect(notificationsLink).toHaveAttribute('href', '/alerts/notifications#email-notifications');
    expect(notificationsLink).toHaveClass('min-h-11', 'sm:min-h-0');

    cleanup();

    render(() => (
      <AlertDeliveryRoutingSection
        initialNotify="email"
        setInitialNotifyTarget={vi.fn()}
        destinations={[{ id: 'email', label: 'Email', kind: 'email', enabled: false }]}
      />
    ));

    expect(
      screen.queryByRole('button', { name: 'Switch to All channels' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Open Notifications/ })).toBeInTheDocument();
  });

  it('warns on out-of-order and duplicate escalation delays, sorts levels, and syncs clamped inputs', () => {
    const sortEscalationLevelsByDelay = vi.fn();
    const setEscalationAfter = vi.fn();
    const setEscalationRepeatEvery = vi.fn();

    render(() => (
      <AlertEscalationSection
        escalation={{
          enabled: true,
          levels: [
            { after: 5, notify: 'webhook', destinationIds: ['webhook:pager'] },
            { after: 30, notify: 'webhook', destinationIds: ['webhook:pager'] },
            { after: 15, notify: 'webhook', destinationIds: ['webhook:pager'] },
          ],
          repeatCritical: true,
          repeatEvery: 5,
        }}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={setEscalationAfter}
        destinations={[
          { id: 'email', label: 'Email', kind: 'email', enabled: false },
          { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: false },
          { id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true },
        ]}
        setEscalationDestinationIds={vi.fn()}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={setEscalationRepeatEvery}
        removeEscalationLevel={vi.fn()}
        addEscalationLevel={vi.fn()}
        sortEscalationLevelsByDelay={sortEscalationLevelsByDelay}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent(
      'A level with a shorter delay after a longer one fires first and skips earlier levels.',
    );
    const sortButton = screen.getByRole('button', { name: 'Sort levels by delay' });
    expect(sortButton).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(sortButton);
    expect(sortEscalationLevelsByDelay).toHaveBeenCalledTimes(1);

    const appriseCheckbox = screen.getAllByRole('checkbox', { name: /Apprise/ })[0];
    expect(appriseCheckbox.closest('label')?.parentElement).toHaveClass(
      'sm:grid-cols-2',
      'xl:grid-cols-1',
      '2xl:grid-cols-2',
    );

    const afterInput = screen.getAllByRole('spinbutton', { name: 'After' })[0] as HTMLInputElement;
    afterInput.value = '1';
    fireEvent.change(afterInput);
    expect(setEscalationAfter).toHaveBeenCalledWith(0, '1');
    expect(afterInput.value).toBe('5');
    expect(screen.getByText(/Level 1 delay adjusted to 5 min/)).toBeInTheDocument();

    const repeatInput = screen.getByRole('spinbutton', {
      name: 'Repeat every',
    }) as HTMLInputElement;
    repeatInput.value = '999';
    fireEvent.change(repeatInput);
    expect(setEscalationRepeatEvery).toHaveBeenCalledWith('999');
    expect(repeatInput.value).toBe('180');
    expect(screen.getByText(/Repeat every adjusted to 180 min/)).toBeInTheDocument();
  });

  it('syncs clamped cooldown inputs back to backend bounds and warns on same-time quiet hours', () => {
    const setCooldownMinutes = vi.fn();
    const setCooldownMaxAlerts = vi.fn();

    render(() => (
      <>
        <AlertCooldownSection
          cooldown={{ enabled: true, minutes: 5, maxAlerts: 1 }}
          setCooldownEnabled={vi.fn()}
          setCooldownMinutes={setCooldownMinutes}
          setCooldownMaxAlerts={setCooldownMaxAlerts}
        />
        <AlertQuietHoursSection
          quietHours={makeQuietHours({ start: '22:00', end: '22:00' })}
          quietHourSuppressOptions={[
            { key: 'performance', label: 'Performance', description: 'CPU and memory alerts' },
          ]}
          setQuietHoursEnabled={vi.fn()}
          setQuietHoursStart={vi.fn()}
          setQuietHoursEnd={vi.fn()}
          setQuietHoursTimezone={vi.fn()}
          toggleQuietDay={vi.fn()}
          setQuietSuppressCategory={vi.fn()}
        />
      </>
    ));

    const minutesInput = screen.getByRole('spinbutton', {
      name: 'Cooldown period',
    }) as HTMLInputElement;
    minutesInput.value = '1';
    fireEvent.change(minutesInput);
    expect(setCooldownMinutes).toHaveBeenCalledWith('1');
    expect(minutesInput.value).toBe('5');
    expect(screen.getByText(/Cooldown period adjusted to 5 minutes/)).toBeInTheDocument();

    const maxAlertsInput = screen.getByRole('spinbutton', {
      name: 'Max alerts / hour',
    }) as HTMLInputElement;
    maxAlertsInput.value = '0';
    fireEvent.change(maxAlertsInput);
    expect(setCooldownMaxAlerts).toHaveBeenCalledWith('0');
    expect(maxAlertsInput.value).toBe('1');
    expect(screen.getByText(/Max alerts \/ hour adjusted to 1 alerts/)).toBeInTheDocument();

    expect(
      screen.getByText(/Matching times only pause alerts for that single minute/),
    ).toBeInTheDocument();
  });

  it('preserves escalation targets without false disabled warnings when destinationsAvailable is false', () => {
    render(() => (
      <AlertEscalationSection
        escalation={{
          enabled: true,
          levels: [
            { after: 15, notify: 'webhook', destinationIds: ['webhook:pager', 'email'] },
            { after: 45, notify: 'all' },
          ],
          repeatCritical: false,
          repeatEvery: 30,
        }}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={vi.fn()}
        destinations={[]}
        destinationsAvailable={false}
        setEscalationDestinationIds={vi.fn()}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={vi.fn()}
        removeEscalationLevel={vi.fn()}
        addEscalationLevel={vi.fn()}
      />
    ));

    expect(screen.getByText('2 configured destinations')).toBeInTheDocument();
    expect(screen.getByText('All channels')).toBeInTheDocument();
    expect(
      screen.getAllByText(/Notification destination details require organization-manager/),
    ).toHaveLength(2);
    expect(screen.queryByText(/All selected destinations/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Unavailable \(webhook:pager\)/)).not.toBeInTheDocument();
  });

  it('surfaces legacy empty-channel, and removed-destination warnings with one-click recovery actions', () => {
    const setEscalationDestinationIds = vi.fn();

    render(() => (
      <>
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [
              { after: 15, notify: 'webhook' },
              { after: 30, notify: 'webhook', destinationIds: ['webhook:deleted'] },
              {
                after: 45,
                notify: 'all',
                destinationIds: ['apprise', 'webhook:stale-one'],
              },
            ],
            repeatCritical: false,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[
            { id: 'email', label: 'Email', kind: 'email', enabled: false },
            { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: true },
          ]}
          setEscalationDestinationIds={setEscalationDestinationIds}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
      </>
    ));

    expect(
      screen.getByText(
        'No webhooks are currently configured, so this level will not send notifications.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'All selected destinations for this level have been removed, so this level will not send notifications.',
      ),
    ).toBeInTheDocument();
    expect(screen.getAllByText('removed').length).toBeGreaterThanOrEqual(2);

    const useEnabledButtons = screen.getAllByRole('button', { name: 'Use enabled destinations' });
    expect(useEnabledButtons).toHaveLength(2);
    expect(useEnabledButtons[0]).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(useEnabledButtons[0]);
    expect(setEscalationDestinationIds).toHaveBeenCalledWith(0, ['apprise']);
    fireEvent.click(useEnabledButtons[1]);
    expect(setEscalationDestinationIds).toHaveBeenCalledWith(1, ['apprise']);

    const removeUnavailableFromMixed = screen.getByRole('button', { name: 'Remove unavailable' });
    expect(removeUnavailableFromMixed).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(removeUnavailableFromMixed);
    expect(setEscalationDestinationIds).toHaveBeenCalledWith(2, ['apprise']);

    const notificationsLinks = screen.getAllByRole('link', { name: /Open Notifications/ });
    expect(notificationsLinks.length).toBeGreaterThanOrEqual(2);
    expect(notificationsLinks[0]).toHaveAttribute(
      'href',
      '/alerts/notifications#webhook-notifications',
    );
    expect(notificationsLinks[0]).toHaveClass('min-h-11', 'sm:min-h-0');

    cleanup();
    setEscalationDestinationIds.mockReset();

    render(() => (
      <AlertEscalationSection
        escalation={{
          enabled: true,
          levels: [
            {
              after: 15,
              notify: 'all',
              destinationIds: ['apprise', 'email', 'webhook:stale-one'],
            },
          ],
          repeatCritical: false,
          repeatEvery: 30,
        }}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={vi.fn()}
        destinations={[
          { id: 'email', label: 'Email', kind: 'email', enabled: false },
          { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: true },
        ]}
        setEscalationDestinationIds={setEscalationDestinationIds}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={vi.fn()}
        removeEscalationLevel={vi.fn()}
        addEscalationLevel={vi.fn()}
      />
    ));

    expect(
      screen.getByText('This level still references 1 removed destination.'),
    ).toBeInTheDocument();
    const removeUnavailableButton = screen.getByRole('button', { name: 'Remove unavailable' });
    expect(removeUnavailableButton).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(removeUnavailableButton);
    expect(setEscalationDestinationIds).toHaveBeenCalledWith(0, ['apprise', 'email']);
  });

  it('distinguishes destination load errors and loading states from permission restrictions without false warnings', () => {
    render(() => (
      <>
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [{ after: 15, notify: 'webhook', destinationIds: ['webhook:pager'] }],
            repeatCritical: false,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[]}
          destinationsAvailable={false}
          destinationsStatus="error"
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
        <AlertEscalationSection
          escalation={{
            enabled: true,
            levels: [{ after: 30, notify: 'email', destinationIds: ['email'] }],
            repeatCritical: false,
            repeatEvery: 30,
          }}
          setEscalationEnabled={vi.fn()}
          setEscalationAfter={vi.fn()}
          destinations={[]}
          destinationsAvailable={false}
          destinationsStatus="loading"
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={vi.fn()}
          setEscalationRepeatEvery={vi.fn()}
          removeEscalationLevel={vi.fn()}
          addEscalationLevel={vi.fn()}
        />
      </>
    ));

    expect(screen.getByText(/Notification destinations could not be loaded/)).toBeInTheDocument();
    expect(screen.getByText(/Loading notification destinations/)).toBeInTheDocument();
    expect(
      screen.queryByText(/require organization-manager or administrator access/),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/have been removed/)).not.toBeInTheDocument();
  });

  it('keeps the keyboard on an escalation field when its level changes', () => {
    const [escalation, setEscalation] = createSignal<EscalationConfig>({
      enabled: true,
      levels: [{ after: 15, notify: 'all', destinationIds: ['email'] }],
      repeatCritical: false,
      repeatEvery: 30,
    });
    const update = (change: Partial<EscalationConfig['levels'][number]>) =>
      setEscalation((prev) => ({ ...prev, levels: [{ ...prev.levels[0], ...change }] }));
    render(() => (
      <AlertEscalationSection
        escalation={escalation()}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={(_index, value) => update({ after: Number(value) })}
        destinations={[
          { id: 'email', label: 'Email', kind: 'email', enabled: true },
          { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: true },
        ]}
        setEscalationDestinationIds={(_index, destinationIds) => update({ destinationIds })}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={vi.fn()}
        removeEscalationLevel={vi.fn()}
        addEscalationLevel={vi.fn()}
      />
    ));

    const apprise = screen.getByRole('checkbox', { name: 'Apprise' });
    apprise.focus();
    fireEvent.click(apprise);
    expect(apprise).toBeChecked();
    expect(apprise).toHaveFocus();

    const after = screen.getByRole('spinbutton', { name: 'After' });
    after.focus();
    fireEvent.change(after, { target: { value: '20' } });
    expect(after).toHaveValue(20);
    expect(after).toHaveFocus();
  });

  it('clears stale clamp notices when cooldown or escalation state resets, toggles, or reorders', () => {
    const [cooldown, setCooldown] = createSignal<CooldownConfig>({
      enabled: true,
      minutes: 30,
      maxAlerts: 3,
    });
    const [escalation, setEscalation] = createSignal<EscalationConfig>({
      enabled: true,
      levels: [
        { after: 30, notify: 'webhook', destinationIds: ['webhook:pager'] },
        { after: 15, notify: 'webhook', destinationIds: ['webhook:pager'] },
      ],
      repeatCritical: true,
      repeatEvery: 30,
    });

    render(() => (
      <>
        <AlertCooldownSection
          cooldown={cooldown()}
          setCooldownEnabled={(enabled) => setCooldown((prev) => ({ ...prev, enabled }))}
          setCooldownMinutes={(raw) =>
            setCooldown((prev) => ({
              ...prev,
              minutes: Math.min(120, Math.max(5, Number.parseInt(raw, 10) || prev.minutes)),
            }))
          }
          setCooldownMaxAlerts={(raw) =>
            setCooldown((prev) => ({
              ...prev,
              maxAlerts: Math.min(10, Math.max(1, Number.parseInt(raw, 10) || prev.maxAlerts)),
            }))
          }
        />
        <AlertEscalationSection
          escalation={escalation()}
          setEscalationEnabled={(enabled) => setEscalation((prev) => ({ ...prev, enabled }))}
          setEscalationAfter={(index, raw) =>
            setEscalation((prev) => ({
              ...prev,
              levels: prev.levels.map((level, currentIndex) =>
                currentIndex === index
                  ? { ...level, after: Math.min(180, Math.max(5, Number.parseInt(raw, 10) || 5)) }
                  : level,
              ),
            }))
          }
          destinations={[{ id: 'webhook:pager', label: 'Pager', kind: 'webhook', enabled: true }]}
          setEscalationDestinationIds={vi.fn()}
          setEscalationRepeatCritical={(repeatCritical) =>
            setEscalation((prev) => ({ ...prev, repeatCritical }))
          }
          setEscalationRepeatEvery={(raw) =>
            setEscalation((prev) => ({
              ...prev,
              repeatEvery: Math.min(180, Math.max(5, Number.parseInt(raw, 10) || 30)),
            }))
          }
          removeEscalationLevel={(index) =>
            setEscalation((prev) => ({
              ...prev,
              levels: prev.levels.filter((_, currentIndex) => currentIndex !== index),
            }))
          }
          addEscalationLevel={() =>
            setEscalation((prev) => ({
              ...prev,
              levels: [
                ...prev.levels,
                { after: 60, notify: 'webhook', destinationIds: ['webhook:pager'] },
              ],
            }))
          }
          sortEscalationLevelsByDelay={() =>
            setEscalation((prev) => ({
              ...prev,
              levels: [...prev.levels].sort((a, b) => a.after - b.after),
            }))
          }
        />
      </>
    ));

    const cooldownInput = screen.getByRole('spinbutton', {
      name: 'Cooldown period',
    }) as HTMLInputElement;
    cooldownInput.value = '1';
    fireEvent.change(cooldownInput);
    expect(screen.getByText(/Cooldown period adjusted to 5 minutes/)).toBeInTheDocument();

    // External reset (such as Reset to defaults or Discard) clears stale cooldown clamp notice.
    setCooldown({ enabled: true, minutes: 30, maxAlerts: 3 });
    expect(screen.queryByText(/Cooldown period adjusted/)).not.toBeInTheDocument();

    const firstAfter = screen.getAllByRole('spinbutton', { name: 'After' })[0] as HTMLInputElement;
    firstAfter.value = '999';
    fireEvent.change(firstAfter);
    expect(screen.getByText(/Level 1 delay adjusted to 180 min/)).toBeInTheDocument();

    // Sorting levels clears stale notice referencing pre-sort level index.
    fireEvent.click(screen.getByRole('button', { name: 'Sort levels by delay' }));
    expect(screen.queryByText(/Level 1 delay adjusted/)).not.toBeInTheDocument();

    // Toggling escalation off and back on does not revive a stale notice.
    const repeatInput = screen.getByRole('spinbutton', {
      name: 'Repeat every',
    }) as HTMLInputElement;
    repeatInput.value = '1';
    fireEvent.change(repeatInput);
    expect(screen.getByText(/Repeat every adjusted to 5 min/)).toBeInTheDocument();

    const escalationToggle = screen.getByRole('button', { name: 'Alert escalation Enabled' });
    fireEvent.click(escalationToggle);
    fireEvent.click(screen.getByRole('button', { name: 'Alert escalation Disabled' }));
    expect(screen.queryByText(/Repeat every adjusted/)).not.toBeInTheDocument();

    // External reset (such as Reset to defaults or Discard) clears stale escalation notice.
    const secondAfter = screen.getAllByRole('spinbutton', { name: 'After' })[0] as HTMLInputElement;
    secondAfter.value = '999';
    fireEvent.change(secondAfter);
    expect(screen.getByText(/Level 1 delay adjusted to 180 min/)).toBeInTheDocument();

    setEscalation({ enabled: true, levels: [], repeatCritical: false, repeatEvery: 30 });
    expect(screen.queryByText(/Level 1 delay adjusted/)).not.toBeInTheDocument();

    // External reload/Discard with a fresh object still at the same boundary value also clears notices.
    setCooldown({ enabled: true, minutes: 5, maxAlerts: 1 });
    cooldownInput.value = '1';
    fireEvent.change(cooldownInput);
    expect(screen.getByText(/Cooldown period adjusted to 5 minutes/)).toBeInTheDocument();
    setCooldown({ enabled: true, minutes: 5, maxAlerts: 1 });
    expect(screen.queryByText(/Cooldown period adjusted/)).not.toBeInTheDocument();

    setEscalation({
      enabled: true,
      levels: [{ after: 5, notify: 'webhook', destinationIds: ['webhook:pager'] }],
      repeatCritical: true,
      repeatEvery: 5,
    });
    const boundaryAfter = screen.getByRole('spinbutton', { name: 'After' }) as HTMLInputElement;
    boundaryAfter.value = '1';
    fireEvent.change(boundaryAfter);
    expect(screen.getByText(/Level 1 delay adjusted to 5 min/)).toBeInTheDocument();
    setEscalation({
      enabled: true,
      levels: [{ after: 5, notify: 'webhook', destinationIds: ['webhook:pager'] }],
      repeatCritical: true,
      repeatEvery: 5,
    });
    expect(screen.queryByText(/Level 1 delay adjusted/)).not.toBeInTheDocument();
  });

  it('navigates in-app to the matching Notifications section from Initial delivery and Alert escalation', async () => {
    const history = createMemoryHistory();
    history.set({ value: '/alerts/schedule' });
    let observedPath = '';
    const LocationObserver = () => {
      const loc = useLocation();
      return (
        <div data-testid="notifications-route">
          {(() => {
            observedPath = `${loc.pathname}${loc.hash}`;
            return observedPath;
          })()}
        </div>
      );
    };

    render(() => (
      <MemoryRouter history={history}>
        <Route
          path="/alerts/schedule"
          component={() => (
            <>
              <AlertDeliveryRoutingSection
                initialNotify="email"
                setInitialNotifyTarget={vi.fn()}
                destinations={[
                  { id: 'email', label: 'Email', kind: 'email', enabled: false },
                  { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: false },
                ]}
              />
              <AlertEscalationSection
                escalation={{
                  enabled: true,
                  levels: [
                    { after: 15, notify: 'apprise', destinationIds: ['apprise'] },
                    { after: 30, notify: 'all', destinationIds: ['email', 'apprise'] },
                  ],
                  repeatCritical: false,
                  repeatEvery: 30,
                }}
                setEscalationEnabled={vi.fn()}
                setEscalationAfter={vi.fn()}
                destinations={[
                  { id: 'email', label: 'Email', kind: 'email', enabled: false },
                  { id: 'apprise', label: 'Apprise', kind: 'apprise', enabled: false },
                ]}
                setEscalationDestinationIds={vi.fn()}
                setEscalationRepeatCritical={vi.fn()}
                setEscalationRepeatEvery={vi.fn()}
                removeEscalationLevel={vi.fn()}
                addEscalationLevel={vi.fn()}
              />
            </>
          )}
        />
        <Route path="/alerts/notifications" component={LocationObserver} />
      </MemoryRouter>
    ));

    const links = screen.getAllByRole('link', { name: /Open Notifications/ });
    expect(links.map((link) => link.getAttribute('href'))).toEqual([
      '/alerts/notifications#email-notifications',
      '/alerts/notifications#apprise-notifications',
      '/alerts/notifications',
    ]);

    fireEvent.click(links[0]);
    expect(await screen.findByTestId('notifications-route')).toHaveTextContent(
      '/alerts/notifications#email-notifications',
    );
    expect(observedPath).toBe('/alerts/notifications#email-notifications');

    history.set({ value: '/alerts/schedule' });
    const linksAgain = await screen.findAllByRole('link', { name: /Open Notifications/ });
    fireEvent.click(linksAgain[1]);
    expect(await screen.findByTestId('notifications-route')).toHaveTextContent(
      '/alerts/notifications#apprise-notifications',
    );
    expect(observedPath).toBe('/alerts/notifications#apprise-notifications');
  });

  it('moves to the last level left when the focused one is removed', async () => {
    const [levels, setLevels] = createSignal<EscalationConfig['levels']>([
      { after: 15, notify: 'all' },
      { after: 30, notify: 'all' },
    ]);
    render(() => (
      <AlertEscalationSection
        escalation={{
          enabled: true,
          levels: levels(),
          repeatCritical: false,
          repeatEvery: 30,
        }}
        setEscalationEnabled={vi.fn()}
        setEscalationAfter={vi.fn()}
        destinations={[]}
        setEscalationDestinationIds={vi.fn()}
        setEscalationRepeatCritical={vi.fn()}
        setEscalationRepeatEvery={vi.fn()}
        removeEscalationLevel={(index) =>
          setLevels((current) => current.filter((_, at) => at !== index))
        }
        addEscalationLevel={vi.fn()}
      />
    ));
    expect(screen.getByRole('group', { name: 'Level 2' })).toBeInTheDocument();
    const remove = screen.getByRole('button', { name: 'Remove escalation level 2' });
    remove.focus();
    fireEvent.click(remove);
    await vi.waitFor(() =>
      expect(screen.getByRole('button', { name: 'Remove escalation level 1' })).toHaveFocus(),
    );
  });
});
