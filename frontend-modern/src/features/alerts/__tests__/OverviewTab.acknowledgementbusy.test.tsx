import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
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

  it('locks group Acknowledge all during single-alert or global acknowledgement and keeps 44px phone touch targets', async () => {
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
