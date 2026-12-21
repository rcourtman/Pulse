import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getPaymentFailedNotice, PULSE_PRO_MANAGE_BILLING_URL } from '@/utils/licensePresentation';

const commercialPostureMock = vi.hoisted(() => vi.fn());
const commercialPostureLoadedMock = vi.hoisted(() => vi.fn());
const loadCommercialPostureMock = vi.hoisted(() => vi.fn());
const sessionPresentationPolicyResolvedMock = vi.hoisted(() => vi.fn());

vi.mock('@/stores/licenseCommercial', () => ({
  commercialPosture: () => commercialPostureMock(),
  commercialPostureLoaded: () => commercialPostureLoadedMock(),
  loadCommercialPosture: (force?: boolean) => loadCommercialPostureMock(force),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  sessionPresentationPolicyResolved: () => sessionPresentationPolicyResolvedMock(),
}));

vi.mock('@/utils/logger', () => ({
  logger: { debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn() },
}));

const GRACE_END = '2099-12-12T09:00:00Z';

async function renderBanner() {
  const { PaymentFailedBanner } = await import('../PaymentFailedBanner');
  render(() => <PaymentFailedBanner />);
}

describe('getPaymentFailedNotice', () => {
  const now = new Date('2026-12-05T12:00:00Z');

  it('returns nothing unless a payment failed', () => {
    expect(getPaymentFailedNotice(null, now)).toBeNull();
    expect(getPaymentFailedNotice({}, now)).toBeNull();
    expect(getPaymentFailedNotice({ payment_grace_end: GRACE_END }, now)).toBeNull();
  });

  it('says when Pro stops and where to update the payment method', () => {
    const notice = getPaymentFailedNotice(
      { payment_failed: true, payment_grace_end: '2026-12-12T09:00:00Z' },
      now,
    );
    expect(notice?.title).toBe('Your last Pulse Pro payment failed');
    expect(notice?.body).toMatch(/^Pro features stay on until .*2026\.$/);
    expect(notice?.actionLabel).toBe('Update your payment method');
    expect(notice?.actionUrl).toBe(PULSE_PRO_MANAGE_BILLING_URL);
  });

  it('does not promise a date that is missing, unreadable or already past', () => {
    for (const end of [undefined, 'not-a-date', '2026-12-01T00:00:00Z']) {
      const notice = getPaymentFailedNotice({ payment_failed: true, payment_grace_end: end }, now);
      expect(notice?.body).toBe('Pro features switch off soon.');
    }
  });
});

describe('PaymentFailedBanner', () => {
  beforeEach(() => {
    commercialPostureMock.mockReset();
    commercialPostureMock.mockReturnValue(null);
    commercialPostureLoadedMock.mockReset();
    commercialPostureLoadedMock.mockReturnValue(true);
    loadCommercialPostureMock.mockReset();
    sessionPresentationPolicyResolvedMock.mockReset();
    sessionPresentationPolicyResolvedMock.mockReturnValue(true);
    sessionStorage.clear();
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
  });

  it('stays hidden for a licence with no failed payment', async () => {
    commercialPostureMock.mockReturnValue({ tier: 'pro', subscription_state: 'active' });
    await renderBanner();
    expect(screen.queryByText(/payment failed/i)).toBeNull();
  });

  it('stays hidden for a grace period that is not a failed payment', async () => {
    commercialPostureMock.mockReturnValue({ tier: 'pro', subscription_state: 'grace' });
    await renderBanner();
    expect(screen.queryByText(/payment failed/i)).toBeNull();
  });

  it('shows the failed payment with a link to update the payment method', async () => {
    commercialPostureMock.mockReturnValue({
      tier: 'pro',
      subscription_state: 'grace',
      payment_failed: true,
      payment_grace_end: GRACE_END,
    });
    await renderBanner();

    expect(screen.getByText('Your last Pulse Pro payment failed.')).toBeTruthy();
    expect(screen.getByText(/Pro features stay on until/)).toBeTruthy();
    expect(screen.getByText(/to keep them\./)).toBeTruthy();
    const link = screen.getByRole('link', { name: 'Update your payment method' });
    expect(link.getAttribute('href')).toBe(PULSE_PRO_MANAGE_BILLING_URL);
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
  });

  it('loads commercial posture when the shell has not', async () => {
    commercialPostureLoadedMock.mockReturnValue(false);
    await renderBanner();
    expect(loadCommercialPostureMock).toHaveBeenCalled();
  });

  it('stays dismissed for the session, but returns for a new grace window', async () => {
    commercialPostureMock.mockReturnValue({
      tier: 'pro',
      payment_failed: true,
      payment_grace_end: GRACE_END,
    });
    await renderBanner();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss failed payment notice' }));
    expect(screen.queryByText(/payment failed/i)).toBeNull();

    cleanup();
    await renderBanner();
    expect(screen.queryByText(/payment failed/i)).toBeNull();

    cleanup();
    commercialPostureMock.mockReturnValue({
      tier: 'pro',
      payment_failed: true,
      payment_grace_end: '2100-01-20T09:00:00Z',
    });
    await renderBanner();
    expect(screen.getByText('Your last Pulse Pro payment failed.')).toBeTruthy();
  });

  it('re-checks while a payment is failed so the banner clears after a fix', async () => {
    vi.useFakeTimers();
    commercialPostureMock.mockReturnValue({
      tier: 'pro',
      payment_failed: true,
      payment_grace_end: GRACE_END,
    });
    await renderBanner();
    loadCommercialPostureMock.mockClear();

    vi.advanceTimersByTime(60_000);
    expect(loadCommercialPostureMock).toHaveBeenCalledWith(true);

    commercialPostureMock.mockReturnValue({ tier: 'pro', subscription_state: 'active' });
    loadCommercialPostureMock.mockClear();
    vi.advanceTimersByTime(60_000);
    expect(loadCommercialPostureMock).not.toHaveBeenCalled();
  });
});
