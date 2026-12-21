import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import type { JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { AlertPushDestinationsSection } from './AlertPushDestinationsSection';
import {
  ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP,
  ALERT_DESTINATIONS_PUSH_READY_MESSAGE,
  ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL,
} from '@/utils/alertDestinationsPresentation';

function renderWithRouter(ui: () => JSX.Element) {
  return render(() => (
    <Router>
      <Route path="/" component={ui} />
    </Router>
  ));
}

describe('AlertPushDestinationsSection', () => {
  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
  });

  it('points licensed installs at Pulse Mobile settings', () => {
    const onMinimumSeverityChange = vi.fn();
    renderWithRouter(() => (
      <AlertPushDestinationsSection
        relayLicensed={true}
        minimumSeverity="critical"
        onMinimumSeverityChange={onMinimumSeverityChange}
      />
    ));

    expect(screen.getByText(ALERT_DESTINATIONS_PUSH_READY_MESSAGE)).toBeInTheDocument();
    const link = screen.getByRole('link', {
      name: `${ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL} →`,
    });
    expect(link).toHaveAttribute('href', '/settings/system-relay');
    expect(link).toHaveClass(
      'min-h-11',
      'sm:min-h-0',
      'text-blue-700',
      'dark:text-blue-300',
      'focus-visible:ring-2',
    );

    const severity = screen.getByRole('combobox', { name: 'Minimum alert severity' });
    expect(severity).toHaveValue('critical');
    expect(
      screen.queryByRole('option', { name: 'Warnings and critical alerts' }),
    ).not.toBeInTheDocument();
    // Relay push keeps its own all/critical policy; warning-only is not offered.
    expect(screen.queryByRole('option', { name: 'Warning alerts only' })).not.toBeInTheDocument();
    fireEvent.change(severity, { target: { value: 'all' } });
    expect(onMinimumSeverityChange).toHaveBeenCalledWith('all');
    expect(screen.getByText(ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP)).toBeInTheDocument();
  });

  it('renders nothing for installs without Pulse Mobile, since it is no longer sold', () => {
    renderWithRouter(() => <AlertPushDestinationsSection relayLicensed={false} />);

    expect(screen.queryByText(ALERT_DESTINATIONS_PUSH_READY_MESSAGE)).not.toBeInTheDocument();
    expect(screen.queryByText(/Relay/)).not.toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });

  it('hides the Pulse Mobile settings link in read-only, non-settings-read, or non-relayRead sessions', () => {
    // 1. Read-only presentation session
    syncSessionPresentationPolicy({
      requiresAuth: true,
      presentationPolicy: {
        demoMode: false,
        readOnly: true,
        hideCommercial: false,
        hideUpgrade: true,
      },
      settingsCapabilities: { relayRead: true } as never,
    });
    renderWithRouter(() => (
      <AlertPushDestinationsSection relayLicensed={true} minimumSeverity="all" canWrite={false} />
    ));
    expect(screen.getByRole('combobox', { name: 'Minimum alert severity' })).toBeDisabled();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();

    // 2. Scoped API token lacking settings:read
    cleanup();
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: { relayRead: true } as never,
    });
    renderWithRouter(() => (
      <AlertPushDestinationsSection relayLicensed={true} minimumSeverity="all" canWrite={false} />
    ));
    expect(screen.queryByRole('link')).not.toBeInTheDocument();

    // 3. Resolved session without relayRead
    cleanup();
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { relayRead: false } as never,
    });
    renderWithRouter(() => (
      <AlertPushDestinationsSection relayLicensed={true} minimumSeverity="all" canWrite={false} />
    ));
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });
});
