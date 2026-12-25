import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';

import {
  ALERT_DESTINATION_TEST_DETAILS_LABEL,
  ALERT_DESTINATION_TEST_FAILED_LABEL,
  ALERT_DESTINATION_TEST_PASSED_LABEL,
  ALERT_DESTINATION_TEST_PAUSED_LABEL,
  ALERT_DESTINATION_TEST_STALE_NOTE,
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
        result={result}
        guidance={getAlertEmailTestGuidance(result)}
      />
    ));
    expect(screen.getByRole('alert')).toHaveTextContent('set Security to TLS/SSL');
    expect(screen.getByRole('alert')).not.toHaveTextContent('Webhooks');
    expect(
      getAlertEmailTestGuidance({ ...result, detail: 'STARTTLS failed: x509: unknown authority' }),
    ).toBeUndefined();
  });

  it('renders a dismissible passing status banner', () => {
    const onDismiss = vi.fn();
    render(() => (
      <AlertDestinationTestResultBanner
        result={{
          status: 'success',
          message: 'Test email sent. Check your inbox.',
        }}
        destinationLabel="Email"
        onDismiss={onDismiss}
      />
    ));

    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-test-status')).toBe('success');
    expect(screen.getByText(ALERT_DESTINATION_TEST_PASSED_LABEL)).toBeTruthy();
    expect(screen.getByText('Test email sent. Check your inbox.')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss test result for Email' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('renders a warning status banner when a test succeeds while delivery is paused', () => {
    render(() => (
      <AlertDestinationTestResultBanner
        result={{
          status: 'paused',
          message: 'Test sent, but notification delivery is paused.',
        }}
        destinationLabel="Apprise"
      />
    ));

    const banner = screen.getByRole('status');
    expect(banner.getAttribute('data-test-status')).toBe('paused');
    expect(screen.getByText(ALERT_DESTINATION_TEST_PAUSED_LABEL)).toBeTruthy();
    expect(screen.getByText('Test sent, but notification delivery is paused.')).toBeTruthy();
  });

  it('renders classified failure guidance, Not retried badge, stale edit note, and technical details', () => {
    render(() => (
      <AlertDestinationTestResultBanner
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
    expect(screen.getByText('Not retried')).toBeTruthy();
    expect(screen.getByText(/Check destination credentials, tokens/)).toBeTruthy();
    expect(screen.getByText(ALERT_DESTINATION_TEST_STALE_NOTE)).toBeTruthy();
    expect(screen.getByText(ALERT_DESTINATION_TEST_DETAILS_LABEL)).toBeTruthy();
    expect(screen.getByText('535 5.7.8 Error: authentication failed')).toBeTruthy();
  });

  it('omits Not retried for retryable failure classes and omits guidance for unclassified failures', () => {
    render(() => (
      <AlertDestinationTestResultBanner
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
    expect(screen.getByText(/Test reachability from the Pulse server or container/)).toBeTruthy();

    cleanup();

    render(() => (
      <AlertDestinationTestResultBanner
        result={{
          status: 'error',
          message: 'Something unusual happened',
          failureClass: null,
        }}
      />
    ));

    expect(screen.getByText('Something unusual happened')).toBeTruthy();
    expect(screen.queryByText('Unclassified failure')).toBeNull();
    expect(screen.queryByText('Not retried')).toBeNull();
    expect(screen.queryByText(ALERT_DESTINATION_TEST_DETAILS_LABEL)).toBeNull();
  });
});
