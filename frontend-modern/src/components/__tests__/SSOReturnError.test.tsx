import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';
import { readSSOReturnError, SSOReturnError } from '@/components/SSOReturnError';

describe('SSOReturnError', () => {
  afterEach(() => {
    cleanup();
  });

  it('returns the verified-email message for OIDC email_unverified', () => {
    const message = readSSOReturnError(
      new URLSearchParams('oidc=error&oidc_error=email_unverified'),
    );
    expect(message).toBe(
      'Your identity provider has not verified your email address. Verify it there, then sign in again.',
    );

    render(() => <SSOReturnError message={message} />);
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(
      'Your identity provider has not verified your email address. Verify it there, then sign in again.',
    );
    expect(alert).toHaveClass('text-red-700', 'dark:text-red-300');
    expect(alert).not.toHaveClass('text-red-600');
  });

  it('returns an empty string when no SSO error is present', () => {
    expect(readSSOReturnError(new URLSearchParams(''))).toBe('');
    expect(readSSOReturnError(new URLSearchParams('oidc=success'))).toBe('');

    render(() => <SSOReturnError message="" />);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('maps backend OIDC initialization, nonce, callback, and claim errors to actionable messages', () => {
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=nonce_mismatch'))).toBe(
      'Security validation failed (nonce mismatch). Please try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=invalid_nonce'))).toBe(
      'Security validation failed (nonce mismatch). Please try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=oidc_init_failed'))).toBe(
      'Pulse could not reach or initialize the OIDC provider. Check the issuer URL, TLS trust, and outbound network rules in the server log.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=invalid_config'))).toBe(
      'Single sign-on is missing a required provider or callback URL setting. Contact your administrator.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=oidc_state_error'))).toBe(
      'Pulse could not start the sign-in session. Please try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=missing_state'))).toBe(
      'The sign-in callback was missing its state parameter. Start sign-in again from Pulse.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=missing_code'))).toBe(
      'The identity provider returned without an authorization code. Please try signing in again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=provider_mismatch'))).toBe(
      'The sign-in callback did not match the provider that started sign-in. Check the registered callback URL and try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=missing_id_token'))).toBe(
      'The identity provider did not return an ID token. Check that the openid scope is enabled for this provider.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=invalid_claims'))).toBe(
      'Pulse could not read the identity claims returned by the provider. Check the server log for details.',
    );
  });

  it('distinguishes OIDC and SAML missing_subject guidance and handles SAML invalid_provider', () => {
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=missing_subject'))).toBe(
      'The ID token did not include a usable subject (sub) claim. Check your identity provider claim configuration.',
    );
    expect(readSSOReturnError(new URLSearchParams('saml=error&saml_error=missing_subject'))).toBe(
      'The SAML assertion did not include a usable NameID subject. Configure your identity provider to send a stable NameID.',
    );
    expect(readSSOReturnError(new URLSearchParams('saml=error&saml_error=invalid_provider'))).toBe(
      'The single sign-on provider link is invalid. Check the configured ACS or callback URL.',
    );
  });

  it('maps standard OAuth2/OIDC provider return codes case-insensitively without echoing query text', () => {
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=Access_Denied'))).toBe(
      'Sign-in was cancelled or denied by your identity provider.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=consent_required'))).toBe(
      'Your identity provider requires you to complete sign-in or grant consent. Please try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=login_required'))).toBe(
      'Your identity provider requires you to complete sign-in or grant consent. Please try again.',
    );
    expect(
      readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=interaction_required')),
    ).toBe(
      'Your identity provider requires you to complete sign-in or grant consent. Please try again.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=invalid_scope'))).toBe(
      'The identity provider rejected one or more requested OIDC scopes. Check the configured scopes.',
    );
    expect(readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=invalid_client'))).toBe(
      "The identity provider rejected Pulse's client configuration. Check the saved Client ID and secret. If they are right, the identity provider's own log says why.",
    );
    expect(
      readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=unauthorized_client')),
    ).toBe(
      "The identity provider rejected Pulse's client configuration. Check the saved Client ID and secret. If they are right, the identity provider's own log says why.",
    );
    expect(
      readSSOReturnError(new URLSearchParams('oidc=error&oidc_error=temporarily_unavailable')),
    ).toBe('Your identity provider is temporarily unavailable. Please try again shortly.');
  });

  it('falls back to the generic message for unknown error codes and never reflects raw input', () => {
    const rawPayload = 'unlisted_code_<script>alert(1)</script>';
    const message = readSSOReturnError(
      new URLSearchParams(`oidc=error&oidc_error=${encodeURIComponent(rawPayload)}`),
    );
    expect(message).toBe('Single sign-on failed. Please try again or contact an administrator.');
    expect(message).not.toContain('unlisted_code');
    expect(message).not.toContain('script');
  });
});
