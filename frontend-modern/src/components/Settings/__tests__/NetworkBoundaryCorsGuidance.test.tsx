import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NetworkBoundarySettingsSection } from '../NetworkBoundarySettingsSection';

function setup(overridden = false) {
  const setAllowedOrigins = vi.fn();
  const setHasUnsavedChanges = vi.fn();
  const Harness = () => {
    const [publicURL, setPublicURL] = createSignal('');
    const [allowEmbedding, setAllowEmbedding] = createSignal(false);
    const [allowedEmbedOrigins, setAllowedEmbedOrigins] = createSignal('');
    const [webhookAllowedPrivateCIDRs, setWebhookAllowedPrivateCIDRs] = createSignal('');
    return (
      <NetworkBoundarySettingsSection
        publicURL={publicURL}
        setPublicURL={setPublicURL}
        allowEmbedding={allowEmbedding}
        setAllowEmbedding={setAllowEmbedding}
        allowedEmbedOrigins={allowedEmbedOrigins}
        setAllowedEmbedOrigins={setAllowedEmbedOrigins}
        webhookAllowedPrivateCIDRs={webhookAllowedPrivateCIDRs}
        setWebhookAllowedPrivateCIDRs={setWebhookAllowedPrivateCIDRs}
        allowedOrigins={() => (overridden ? 'https://managed.example.com' : '')}
        envOverrides={() => ({ allowedOrigins: overridden })}
        setAllowedOrigins={setAllowedOrigins}
        setHasUnsavedChanges={setHasUnsavedChanges}
      />
    );
  };
  render(() => <Harness />);
  return {
    input: screen.getByRole('textbox', { name: 'CORS Allowed Origins' }),
    setAllowedOrigins,
    setHasUnsavedChanges,
  };
}

afterEach(cleanup);

describe('Pulse URL guidance', () => {
  it('says where alert links get their address when the URL is empty', () => {
    setup();
    fireEvent.click(screen.getByRole('button', { name: 'Help: Pulse URL' }));
    const help = screen.getByRole('dialog', { name: 'Pulse URL' });
    expect(help).toHaveTextContent('agent commands use the address you have open');
    expect(help).toHaveTextContent(
      'Alert links use one address that Pulse finds when it starts or, in Docker, when an administrator first uses Pulse.',
    );
    expect(help).not.toHaveTextContent('from each request');
  });
});

describe('CORS settings guidance', () => {
  it('associates exact-origin and credential limits with the labelled control', () => {
    const { input, setAllowedOrigins, setHasUnsavedChanges } = setup();
    expect(input).toHaveAccessibleDescription(/same-origin reverse proxy needs no CORS exception/);
    expect(input).toHaveAccessibleDescription(/scheme, host and port/);
    expect(input).toHaveAccessibleDescription(/without a path or trailing slash/);
    expect(input).toHaveAccessibleDescription(/Separate origins with commas/);
    expect(input).toHaveAccessibleDescription(/without credentialed browser access/);
    expect(input).toHaveAccessibleDescription(/credentialed browser access\. It is not/);
    expect(input).toHaveAccessibleDescription(/not a login or proxy repair/);
    expect(input).toHaveAccessibleDescription(/authentication, CSRF protection or TLS/);
    expect(input).toHaveAttribute('placeholder', 'https://app.example.com:8443');
    expect(input).toHaveValue('');
    expect(setAllowedOrigins).not.toHaveBeenCalled();
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();
  });

  it('preserves explicit user input and marks the existing form dirty', () => {
    const { input, setAllowedOrigins, setHasUnsavedChanges } = setup();
    const value = 'https://one.example.com,https://two.example.com:8443';
    fireEvent.input(input, { target: { value } });
    expect(setAllowedOrigins).toHaveBeenCalledExactlyOnceWith(value);
    expect(setHasUnsavedChanges).toHaveBeenCalledExactlyOnceWith(true);
  });

  it('preserves environment override and does not silently widen its value', () => {
    const { input, setAllowedOrigins, setHasUnsavedChanges } = setup(true);
    expect(input).toBeDisabled();
    expect(input).toHaveValue('https://managed.example.com');
    expect(input).toHaveAccessibleDescription(/not a login or proxy repair/);
    expect(
      screen.getByText('Overridden by ALLOWED_ORIGINS environment variable'),
    ).toBeInTheDocument();
    fireEvent.input(input, { target: { value: '*' } });
    expect(setAllowedOrigins).not.toHaveBeenCalled();
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();
  });

  it('offers to save webhook ranges while they are typed, before the field loses focus', () => {
    const { setHasUnsavedChanges } = setup();
    fireEvent.input(
      screen.getByRole('textbox', { name: 'Allowed Private IP Ranges for Webhooks' }),
      { target: { value: '10.0.0.0/8' } },
    );
    expect(setHasUnsavedChanges).toHaveBeenCalledExactlyOnceWith(true);
  });
});
