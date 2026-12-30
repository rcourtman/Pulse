import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import type { Alert, AlertDeliveryDiagnosis } from '@/types/api';
import {
  getAlertOverviewAcknowledgedToggleLabel,
  getAlertOverviewBulkAcknowledgeLabel,
  getAlertOverviewGroupAcknowledgeLabel,
  getAlertOverviewGroupDisclosureLabel,
  getAlertOverviewPrimaryActionLabel,
} from '@/utils/alertOverviewPresentation';

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ hash: '', pathname: '/alerts', search: '', query: {} }),
  A: (props: Record<string, unknown>) => props.children,
}));

type BulkAcknowledgeResult = {
  results: Array<{ alertIdentifier: string; success: boolean; error?: string }>;
};

const getDeliveryDiagnoses = vi.fn<() => Promise<AlertDeliveryDiagnosis[]>>();
const acknowledge = vi.fn<(alertIdentifier: string) => Promise<void>>();
const bulkAcknowledge = vi.fn<(alertIdentifiers: string[]) => Promise<BulkAcknowledgeResult>>();

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    get getDeliveryDiagnoses() {
      return getDeliveryDiagnoses;
    },
    get acknowledge() {
      return acknowledge;
    },
    get bulkAcknowledge() {
      return bulkAcknowledge;
    },
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));

vi.mock('@/utils/logger', () => ({
  logger: { error: vi.fn() },
}));

vi.mock('@/components/Alerts/InvestigateAlertButton', () => ({
  InvestigateAlertButton: () => null,
}));

import { OverviewTab } from '../OverviewTab';

function makeAlert(id: string, overrides: Partial<Alert> = {}): Alert {
  return {
    id,
    resourceId: `vm-${id}`,
    resourceName: `VM ${id}`,
    type: 'cpu',
    level: 'warning',
    message: `High CPU on VM ${id}`,
    startTime: new Date().toISOString(),
    acknowledged: false,
    node: 'node1',
    ...overrides,
  } as Alert;
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((settle) => {
    resolve = settle;
  });
  return { promise, resolve };
}

function defaultProps(overrides: Record<string, unknown> = {}) {
  return {
    overrides: [] as never[],
    activeAlerts: {} as Record<string, Alert>,
    updateAlert: vi.fn(),
    acknowledgementRequests: createAlertAcknowledgementRequests(),
    showQuickTip: () => false,
    dismissQuickTip: vi.fn(),
    showAcknowledged: () => true,
    setShowAcknowledged: vi.fn(),
    alertsDisabled: () => false,
    ...overrides,
  };
}

const acknowledgeLabel = () =>
  getAlertOverviewPrimaryActionLabel({ acknowledged: false, processing: false });
const processingLabel = () =>
  getAlertOverviewPrimaryActionLabel({ acknowledged: false, processing: true });

describe('OverviewTab cards during a global acknowledgement', () => {
  beforeEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
    getDeliveryDiagnoses.mockReset();
    getDeliveryDiagnoses.mockResolvedValue([]);
    acknowledge.mockReset();
    bulkAcknowledge.mockReset();
  });

  afterEach(() => {
    cleanup();
    setActiveLocale(DEFAULT_LOCALE);
  });

  it.each(['primary', 'related'])(
    'keeps the %s Snooze dialog only for the same occurrence',
    async (role) => {
      const a1 = makeAlert('a1', { level: 'critical' });
      const a2 = makeAlert('a2', { resourceId: a1.resourceId, type: 'disk' });
      const [active, setActive] = createSignal({ a1, a2 });
      const props = defaultProps();
      render(() => <OverviewTab {...props} activeAlerts={active()} />);

      if (role === 'related') {
        fireEvent.click(
          screen.getByRole('button', {
            name: getAlertOverviewGroupDisclosureLabel({
              count: 1,
              correlated: false,
              expanded: false,
            }),
          }),
        );
      }
      const id = role === 'primary' ? 'a1' : 'a2';
      const expand = screen.getByRole('button', { name: new RegExp('^More: VM ' + id + ',') });
      fireEvent.click(expand);
      const snooze = screen.getByRole('button', { name: 'Snooze' });
      snooze.focus();
      fireEvent.click(snooze);
      const dialog = screen.getByRole('dialog', { name: 'Snooze this alert' });
      const choice = screen.getByRole('button', { name: /^For 2 hours/ });
      choice.focus();

      setActive({ a1: { ...a1 }, a2: { ...a2 } });
      expect(screen.getByRole('dialog')).toBe(dialog);
      expect(choice).toHaveFocus();
      setActive((before) => ({
        ...before,
        [id]: { ...before[id], resourceName: 'updated-name' },
      }));
      expect(dialog).toHaveTextContent('updated-name');
      expect(choice).toHaveFocus();

      setActive((before) => ({
        ...before,
        [id]: { ...before[id], startTime: new Date(Date.now() + 1000).toISOString() },
      }));
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(snooze).not.toBeInTheDocument();
    },
  );

  it('uses the row action alone when one alert needs acknowledgement', async () => {
    const activeAlerts = { a1: makeAlert('a1') };
    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    expect(
      screen.queryByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(1, false) }),
    ).toBeNull();
    const single = screen.getByRole('button', { name: acknowledgeLabel() });
    fireEvent.click(single);
    await waitFor(() => expect(acknowledge).toHaveBeenCalledTimes(1));
    expect(bulkAcknowledge).not.toHaveBeenCalled();
  });

  it('keeps the initiating button focused and prevents a second acknowledgement', async () => {
    const response = deferred<void>();
    acknowledge.mockReturnValueOnce(response.promise);
    const activeAlerts = { a1: makeAlert('a1') };
    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    const action = screen.getByRole('button', { name: acknowledgeLabel() });
    action.focus();
    fireEvent.click(action);
    expect(action).toHaveFocus();
    expect(action).toBeEnabled();
    expect(action).toHaveAttribute('aria-disabled', 'true');
    expect(action).toHaveAttribute('aria-busy', 'true');
    fireEvent.click(action);
    expect(acknowledge).toHaveBeenCalledOnce();
    response.resolve();
    await waitFor(() =>
      expect(screen.getByText('Alert acknowledged')).toHaveAttribute('role', 'status'),
    );
    expect(action).toHaveFocus();
  });

  it('keeps a failed action on its own row while the other alert changes', async () => {
    const a1 = makeAlert('a1', { level: 'critical' });
    const a2 = makeAlert('a2');
    const [active, setActive] = createSignal({ a1, a2 });
    const props = defaultProps();
    render(() => <OverviewTab {...props} activeAlerts={active()} />);
    acknowledge.mockRejectedValueOnce(new Error('refused'));
    fireEvent.click(screen.getAllByRole('button', { name: acknowledgeLabel() })[0]);
    const failure = await screen.findByText('Failed to acknowledge alert');
    expect(failure).toHaveAttribute('role', 'alert');
    expect(failure.parentElement).toHaveTextContent('VM a1');
    expect(failure.parentElement).not.toHaveTextContent('VM a2');
    setActive({ a1: { ...a1 }, a2: { ...a2, acknowledged: true } });
    expect(failure).toBeVisible();
    setActive({ a1: { ...a1, acknowledged: true }, a2 });
    expect(failure).not.toBeInTheDocument();
  });

  it('keeps a group failure with its remaining alert when the primary disappears', async () => {
    const a1 = makeAlert('a1', { level: 'critical' });
    const a2 = makeAlert('a2', { resourceId: a1.resourceId, type: 'memory' });
    const a3 = makeAlert('a3');
    const [active, setActive] = createSignal<Record<string, Alert>>({ a1, a2, a3 });
    const props = defaultProps({
      showAcknowledged: () => false,
      updateAlert: (id: string, fields: Partial<Alert>) =>
        setActive((current) => ({ ...current, [id]: { ...current[id], ...fields } })),
    });
    render(() => <OverviewTab {...props} activeAlerts={active()} />);
    const group = screen.getByRole('button', { name: getAlertOverviewGroupAcknowledgeLabel(2) });
    bulkAcknowledge.mockRejectedValueOnce(new Error('refused'));
    vi.useFakeTimers();
    try {
      fireEvent.click(group);
      await vi.advanceTimersByTimeAsync(0);
      expect(group).toBeDisabled();
      await vi.advanceTimersByTimeAsync(1500);
      expect(group).toBeEnabled();
    } finally {
      vi.useRealTimers();
    }
    const failure = screen.getByText('Failed to acknowledge alerts');
    expect(failure.parentElement).toHaveTextContent('VM a1');
    expect(failure.parentElement).not.toHaveTextContent('VM a3');
    expect(failure.parentElement).toContainElement(group);

    bulkAcknowledge.mockResolvedValueOnce({
      results: [
        { alertIdentifier: 'a1', success: true },
        { alertIdentifier: 'a2', success: false },
      ],
    });
    fireEvent.click(group);
    const partial = await screen.findByText('1 acknowledged, 1 failed.');
    expect(failure).not.toBeInTheDocument();
    expect(group).not.toBeInTheDocument();
    expect(partial).toHaveAttribute('role', 'alert');
    expect(partial.parentElement).toHaveTextContent('VM a2');
    expect(partial.parentElement).not.toHaveTextContent('VM a3');
    expect(active().a3.acknowledged).toBe(false);
  });

  it('reports a partial bulk change once and clears it on retry', async () => {
    const activeAlerts = { a1: makeAlert('a1'), a2: makeAlert('a2') };
    bulkAcknowledge.mockResolvedValueOnce({
      results: [
        { alertIdentifier: 'a1', success: true },
        { alertIdentifier: 'a2', success: false },
      ],
    });
    const [active, setActive] = createSignal<Record<string, Alert>>(activeAlerts);
    const props = defaultProps({
      updateAlert: (id: string, fields: Partial<Alert>) =>
        setActive((current) => ({ ...current, [id]: { ...current[id], ...fields } })),
    });
    render(() => <OverviewTab {...props} activeAlerts={active()} />);
    fireEvent.click(
      screen.getByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(2, false) }),
    );
    const failure = await screen.findByText('1 acknowledged, 1 failed.');
    expect(failure).toHaveAttribute('role', 'alert');
    const response = deferred<void>();
    acknowledge.mockReturnValueOnce(response.promise);
    fireEvent.click(screen.getByRole('button', { name: acknowledgeLabel() }));
    expect(acknowledge).toHaveBeenCalledWith('a2', undefined, {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(failure).not.toBeInTheDocument();
    response.resolve();
    await waitFor(() =>
      expect(screen.getByText('Alert acknowledged')).toHaveAttribute('role', 'status'),
    );
    expect(active().a1.acknowledged).toBe(true);
    expect(active().a2.acknowledged).toBe(true);
  });

  it('shows the cards it carries as processing until it settles', async () => {
    const response = deferred<BulkAcknowledgeResult>();
    bulkAcknowledge.mockReturnValueOnce(response.promise);
    const activeAlerts = { a1: makeAlert('a1'), a2: makeAlert('a2') };

    render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);
    expect(screen.getAllByRole('button', { name: acknowledgeLabel() })).toHaveLength(2);

    fireEvent.click(
      screen.getByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(2, false) }),
    );
    expect(bulkAcknowledge).toHaveBeenCalledWith(['a1', 'a2'], undefined, {
      expectedOrgID: 'default',
      retry: false,
    });
    const busyCards = screen.getAllByRole('button', { name: processingLabel() });
    expect(busyCards).toHaveLength(2);
    busyCards.forEach((button) => expect((button as HTMLButtonElement).disabled).toBe(true));
    expect(
      screen.getByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(2, true) }),
    ).toBeTruthy();

    // Both fail, so both cards stay; a settled global request holds neither.
    response.resolve({
      results: [
        { alertIdentifier: 'a1', success: false },
        { alertIdentifier: 'a2', success: false },
      ],
    });
    await waitFor(
      () => expect(screen.getAllByRole('button', { name: acknowledgeLabel() })).toHaveLength(2),
      { timeout: 500 },
    );
    expect(screen.queryAllByRole('button', { name: processingLabel() })).toHaveLength(0);
  });

  it('shows a global acknowledgement from before a remount as still in progress', async () => {
    const response = deferred<BulkAcknowledgeResult>();
    bulkAcknowledge.mockReturnValueOnce(response.promise);
    const a1 = makeAlert('a1');
    const props = defaultProps({ activeAlerts: { a1, a2: makeAlert('a2') } });

    render(() => <OverviewTab {...props} />);
    fireEvent.click(
      screen.getByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(2, false) }),
    );
    cleanup();

    // Only one alert remains when the overview mounts over the same request.
    render(() => <OverviewTab {...props} activeAlerts={{ a1 }} />);
    const busyCard = screen.getByRole('button', { name: processingLabel() });
    expect((busyCard as HTMLButtonElement).disabled).toBe(true);
    const globalButton = screen.getByRole('button', {
      name: getAlertOverviewBulkAcknowledgeLabel(1, true),
    }) as HTMLButtonElement;
    expect(globalButton.disabled).toBe(true);

    response.resolve({
      results: [
        { alertIdentifier: 'a1', success: false },
        { alertIdentifier: 'a2', success: false },
      ],
    });
    await waitFor(
      () => expect(screen.getByRole('button', { name: acknowledgeLabel() })).toBeTruthy(),
      { timeout: 500 },
    );
    expect(
      screen.queryByRole('button', { name: getAlertOverviewBulkAcknowledgeLabel(1, false) }),
    ).toBeNull();
    expect(bulkAcknowledge).toHaveBeenCalledTimes(1);
  });

  it('offers a group action only for a distinct set of two or more alerts', () => {
    const a1 = makeAlert('a1', { level: 'critical' });
    const a2 = makeAlert('a2', { resourceId: a1.resourceId, type: 'memory' });
    const peer = makeAlert('peer');
    const [active, setActive] = createSignal<Record<string, Alert>>({ a1, a2 });
    const props = defaultProps();
    render(() => <OverviewTab {...props} activeAlerts={active()} />);

    const all = (count: number) =>
      screen.getByRole('button', {
        name: getAlertOverviewBulkAcknowledgeLabel(count, false),
      });
    const group = (count: number) =>
      screen.queryByRole('button', {
        name: getAlertOverviewGroupAcknowledgeLabel(count),
      });
    expect(all(2)).toBeInTheDocument();
    expect(group(2)).toBeNull();
    setActive({ a1, a2, peer });
    expect(all(3)).toBeInTheDocument();
    expect(group(2)).toBeInTheDocument();
    setActive({ a1, a2: { ...a2, acknowledged: true }, peer });
    expect(all(2)).toBeInTheDocument();
    expect(group(1)).toBeNull();
    expect(screen.getAllByRole('button', { name: acknowledgeLabel() })).toHaveLength(2);
    setActive({ a1, a2, peer: { ...peer, acknowledged: true } });
    expect(all(2)).toBeInTheDocument();
    expect(group(2)).toBeNull();
  });

  it('locks the group action during single-alert or global acknowledgement and keeps 44px phone touch targets', async () => {
    vi.useFakeTimers();
    try {
      const singleAck = deferred<void>();
      acknowledge.mockReturnValueOnce(singleAck.promise);
      const activeAlerts = {
        g1: makeAlert('g1', {
          resourceId: 'vm-shared',
          resourceName: 'db-primary',
          type: 'cpu',
          level: 'critical',
        }),
        g2: makeAlert('g2', {
          resourceId: 'vm-shared',
          resourceName: 'db-primary',
          type: 'memory',
          level: 'warning',
        }),
        other1: makeAlert('other1', {
          resourceId: 'vm-other',
          resourceName: 'worker-01',
          type: 'disk',
          level: 'warning',
        }),
        ack1: makeAlert('ack1', {
          resourceId: 'vm-cache',
          resourceName: 'cache-01',
          acknowledged: true,
        }),
      };

      render(() => <OverviewTab {...defaultProps({ activeAlerts })} />);

      const headerToggle = screen.getByRole('button', {
        name: getAlertOverviewAcknowledgedToggleLabel(true),
      });
      const globalAck = screen.getByRole('button', {
        name: getAlertOverviewBulkAcknowledgeLabel(3, false),
      });
      const groupDisclosure = screen.getByRole('button', {
        name: getAlertOverviewGroupDisclosureLabel({
          count: 1,
          correlated: false,
          expanded: false,
        }),
      });
      const groupAck = screen.getByRole('button', {
        name: getAlertOverviewGroupAcknowledgeLabel(2),
      }) as HTMLButtonElement;

      for (const control of [headerToggle, globalAck, groupDisclosure, groupAck]) {
        expect(control).toHaveClass('min-h-11', 'sm:min-h-0', 'focus-visible:ring-2');
      }
      expect(globalAck).toHaveAttribute('aria-busy', 'false');
      expect(groupAck.disabled).toBe(false);
      expect(groupAck).toHaveAttribute('aria-busy', 'false');

      fireEvent.click(screen.getAllByRole('button', { name: acknowledgeLabel() })[0]);
      expect(acknowledge).toHaveBeenCalledWith('g1', undefined, {
        expectedOrgID: 'default',
        retry: false,
      });
      expect(groupAck.disabled).toBe(true);
      expect(groupAck).toHaveAttribute('aria-busy', 'true');

      fireEvent.click(groupAck);
      expect(bulkAcknowledge).not.toHaveBeenCalled();

      singleAck.resolve(undefined);
      await Promise.resolve();
      await Promise.resolve();
      await vi.advanceTimersByTimeAsync(1500);
      expect(groupAck.disabled).toBe(false);
      expect(groupAck).toHaveAttribute('aria-busy', 'false');

      const bulk = deferred<BulkAcknowledgeResult>();
      bulkAcknowledge.mockReturnValueOnce(bulk.promise);
      fireEvent.click(globalAck);
      expect(globalAck).toHaveAttribute('aria-busy', 'true');
      expect(groupAck.disabled).toBe(true);
      expect(groupAck).toHaveAttribute('aria-busy', 'true');

      bulk.resolve({
        results: [
          { alertIdentifier: 'g1', success: false },
          { alertIdentifier: 'g2', success: false },
          { alertIdentifier: 'other1', success: false },
        ],
      });
      await Promise.resolve();
      await Promise.resolve();
      expect(groupAck.disabled).toBe(false);
      expect(globalAck).toHaveAttribute('aria-busy', 'false');
    } finally {
      vi.useRealTimers();
    }
  });
});
