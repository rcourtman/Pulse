import { afterEach, describe, expect, it, vi } from 'vitest';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';

import {
  ALERT_DESTINATION_TEST_DETAILS_LABEL,
  ALERT_DESTINATION_TEST_FAILED_LABEL,
  ALERT_DESTINATION_TEST_PASSED_LABEL,
  ALERT_DESTINATION_TEST_STALE_NOTE,
  createAlertDestinationTestSentResult,
  getAlertEmailTestGuidance,
} from '@/utils/alertDestinationsPresentation';

import { AlertDestinationTestResultBanner } from './AlertDestinationTestResultBanner';

describe('AlertDestinationTestResultBanner', () => {
  afterEach(() => {
    cleanup();
  });

  it('says which email setting to change when the mail server has no STARTTLS', () => {
    const result = {
      status: 'error' as const,
      message: 'Test email failed.',
      detail: 'STARTTLS failed: 502 "5.5.1 Error: command not implemented"',
      failureClass: 'configuration' as const,
    };
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={result}
        guidance={getAlertEmailTestGuidance(result)}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent('set Security to TLS/SSL');
    expect(screen.getByRole('alert')).not.toHaveTextContent('Webhooks');
    expect(
      getAlertEmailTestGuidance({ ...result, detail: 'STARTTLS failed: x509: unknown authority' }),
    ).toBeUndefined();
    expect(getAlertEmailTestGuidance(result, 'inline')).toContain(
      'This mail server does not accept STARTTLS. Set Security to TLS/SSL',
    );
    expect(getAlertEmailTestGuidance(result, 'inline')).not.toContain('Show advanced options');
    expect(getAlertEmailTestGuidance(result, 'manual-provider')).toContain(
      'Choose Another mail server above and set Security to TLS/SSL',
    );
  });

  it('says how to allow a receiver on the home network', () => {
    const blocked = {
      status: 'error' as const,
      message:
        'webhook URL validation failed: webhook URL resolves to private IP 192.168.1.20; private networks are not allowed by default.',
      failureClass: 'configuration' as const,
    };
    render(() => <AlertDestinationTestResultBanner destinationType="webhook" result={blocked} />);
    const banner = screen.getByRole('alert');
    expect(banner).toHaveTextContent('Private address blocked');
    expect(banner).toHaveTextContent('add 192.168.1.20 to the allowed private IP ranges');
    expect(banner).not.toHaveTextContent('Check the address and required fields');
    const link = screen.getByRole('link', { name: 'Open network settings' });
    expect(link).toHaveAttribute('href', '/settings/system-network');
    expect(link).toHaveAttribute('target', '_blank');
    cleanup();

    // Someone who cannot open that page is told who can help.
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: true, systemSettingsRead: false } as never,
    });
    render(() => <AlertDestinationTestResultBanner destinationType="webhook" result={blocked} />);
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Ask the person who runs it to allow 192.168.1.20, or use a public address.',
    );
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
    cleanup();
    syncSessionSettingsCapabilities({ requiresAuth: false });

    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="webhook"
        result={{ ...blocked, message: 'webhook URL is required' }}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent('Configuration problem');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it.each(['webhook', 'apprise'] as const)('confirms a %s test in one line', (type) => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType={type}
        result={createAlertDestinationTestSentResult(type)}
      />
    ));

    const banner = screen.getByRole('status');
    expect(banner.textContent).toBe(ALERT_DESTINATION_TEST_PASSED_LABEL);
    expect(banner.querySelector('p')).toBeNull();
  });

  it('keeps the inbox check beside the email test result', () => {
    const onDismiss = vi.fn();
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={createAlertDestinationTestSentResult('email')}
        destinationLabel="Email"
        onDismiss={onDismiss}
      />
    ));

    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-test-status')).toBe('success');
    expect(screen.getByText(ALERT_DESTINATION_TEST_PASSED_LABEL)).toBeTruthy();
    expect(screen.getByText('Check your inbox.')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss test result for Email' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('renders a warning status banner when a test succeeds while delivery is paused', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="apprise"
        result={createAlertDestinationTestSentResult('apprise', true)}
        destinationLabel="Apprise"
      />
    ));

    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-test-status')).toBe('paused');
    expect(screen.getByText('Test sent, delivery paused')).toBeTruthy();
    expect(screen.getByText(/Turn on delivery/)).toBeTruthy();
    expect(screen.queryByText(ALERT_DESTINATION_TEST_PASSED_LABEL)).toBeNull();
  });

  it('keeps the cause and action visible and the retry policy with the server response', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={{
          status: 'error',
          message: 'Authentication failed: check username and password',
          detail: '535 5.7.8 Error: authentication failed',
          failureClass: 'authentication',
          staleAfterEdit: true,
        }}
        destinationLabel="Email"
      />
    ));

    const banner = screen.getByRole('alert');
    expect(banner.getAttribute('data-test-status')).toBe('error');
    expect(screen.getByText(ALERT_DESTINATION_TEST_FAILED_LABEL)).toBeTruthy();
    expect(screen.getByText('Authentication failure')).toBeTruthy();
    expect(screen.getByText('Not retried')).not.toBeVisible();
    expect(screen.getByText(/Check the login, token and permissions/)).toBeTruthy();
    expect(screen.getByText(ALERT_DESTINATION_TEST_STALE_NOTE)).toBeTruthy();
    expect(screen.getByText(ALERT_DESTINATION_TEST_DETAILS_LABEL)).toBeTruthy();
    const detail = banner.querySelector('details')!;
    expect(detail.open).toBe(false);
    expect(detail).toHaveTextContent('535 5.7.8 Error: authentication failed');
    expect(detail).toHaveTextContent('Authentication failed: check username and password');
    detail.open = true;
    expect(screen.getByText('Not retried')).toBeVisible();
  });

  it('shows the refused sender as the single test heading', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={{
          status: 'error',
          message: '550 Check the recipient address',
          failureClass: 'rejected',
          emailRefusal: 'sender',
        }}
      />
    ));
    const banner = screen.getByRole('alert');
    expect(screen.getByText('Sender refused')).toBeVisible();
    expect(screen.getByText('Use a From address this mail server allows.')).toBeVisible();
    expect(banner).not.toHaveTextContent(/Test failed|Rejected by destination|size limit/);
    expect(screen.getByText(/550 Check the recipient/)).not.toBeVisible();
    expect(banner.querySelectorAll('p')).toHaveLength(1);
  });

  it('gives a refused email one mail-specific action and keeps the SMTP error in details', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={{
          status: 'error',
          failureClass: 'rejected',
          message: 'Mail server declined the message (SMTP 552)',
        }}
      />
    ));

    const banner = screen.getByRole('alert');
    expect(banner).toHaveTextContent('Check the sender, recipients and message size limit.');
    expect(banner).not.toHaveTextContent(/URL|HTTP|template/);
    expect(banner.querySelector('details pre')).toHaveTextContent('SMTP 552');
    expect(banner.querySelectorAll('p')).toHaveLength(1);
  });

  it('points to refused addresses without claiming the whole test failed', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={{
          status: 'error',
          message: 'The mail server accepted the test for only some recipients.',
          detail: '550 gone@example.test',
          failureClass: 'rejected',
          someRecipientsRefused: true,
        }}
      />
    ));
    expect(screen.getByText('Sent to some')).toBeVisible();
    expect(screen.queryByText('Test failed')).toBeNull();
    expect(screen.queryByText(/size limit/)).toBeNull();
    expect(screen.queryByText(/accepted the test for only some recipients/)).toBeNull();
    expect(screen.getByText('Check the refused addresses in Technical details.')).toBeVisible();
    const addresses = screen.getByText(/550 gone@example.test/);
    expect(addresses).not.toBeVisible();
    const details = addresses.closest('details')!;
    details.open = true;
    expect(addresses).toBeVisible();
  });

  it('gives one concrete check when the mail service refused the connection', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="email"
        result={{
          status: 'error',
          message: 'Cannot connect.',
          failureClass: 'connectivity',
          connectionIssue: 'refused',
        }}
      />
    ));
    expect(screen.getByText('Connection refused')).toBeVisible();
    expect(
      screen.getByText('Check that the service is running on the configured port.'),
    ).toBeVisible();
    expect(screen.queryByText(/look for the message/i)).toBeNull();
    expect(screen.queryByText('Connectivity failure')).toBeNull();
    expect(screen.getByText('Cannot connect.')).not.toBeVisible();
  });

  it('omits Not retried for retryable failure classes and omits guidance for unclassified failures', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="webhook"
        result={{
          status: 'error',
          message:
            'The server closed the connection unexpectedly: check if TLS/StartTLS settings are correct',
          failureClass: 'connectivity',
        }}
      />
    ));

    expect(screen.getByText('Connectivity failure')).toBeTruthy();
    expect(screen.queryByText('TLS failure')).toBeNull();
    expect(screen.queryByText('Not retried')).toBeNull();
    expect(screen.getByText(/Check the address and port from the Pulse server/)).toBeTruthy();

    cleanup();

    render(() => (
      <AlertDestinationTestResultBanner
        destinationType="webhook"
        result={{
          status: 'error',
          message: 'Something unusual happened',
          failureClass: null,
        }}
      />
    ));

    expect(screen.getByText('Something unusual happened')).toBeTruthy();
    expect(screen.queryByText('Delivery unconfirmed')).toBeNull();
    expect(screen.queryByText('Not retried')).toBeNull();
    expect(screen.queryByText(ALERT_DESTINATION_TEST_DETAILS_LABEL)).toBeNull();
  });
});
