import { Show, type Component } from 'solid-js';

// A return message describes the attempt, not what the current session or
// sign-in options allow. Never render arbitrary query text.
export function readSSOReturnError(params: URLSearchParams): string {
  const protocol =
    params.get('saml') === 'error' ? 'saml' : params.get('oidc') === 'error' ? 'oidc' : undefined;
  if (!protocol) return '';

  const code = (params.get(`${protocol}_error`) ?? '').trim().toLowerCase();

  switch (code) {
    case 'email_restricted':
      return 'Your account email is not permitted to access Pulse.';
    case 'domain_restricted':
      return 'Your email domain is not allowed for Pulse access.';
    case 'email_unverified':
      return 'Your identity provider has not verified your email address. Verify it there, then sign in again.';
    case 'group_restricted':
      return 'Your account is not part of an authorized group to use Pulse.';
    case 'invalid_state':
      return 'The sign-in attempt expired. Please try again.';
    case 'missing_state':
      return 'The sign-in callback was missing its state parameter. Start sign-in again from Pulse.';
    case 'missing_code':
      return 'The identity provider returned without an authorization code. Please try signing in again.';
    case 'oidc_state_error':
      return 'Pulse could not start the sign-in session. Please try again.';
    case 'provider_mismatch':
      return 'The sign-in callback did not match the provider that started sign-in. Check the registered callback URL and try again.';
    case 'exchange_failed':
      return 'We could not complete the sign-in request. Please try again shortly.';
    case 'missing_id_token':
      return 'The identity provider did not return an ID token. Check that the openid scope is enabled for this provider.';
    case 'session_failed':
      return 'Login succeeded but we could not create a session. Try again.';
    case 'invalid_id_token':
      return 'ID token verification failed. The server log records the exact reason for this login attempt.';
    case 'issuer_mismatch':
      return 'The token was issued by a different issuer than the one configured. The server log shows the expected and received issuer values for this login attempt.';
    case 'audience_mismatch':
      return 'The token was issued for a different client ID than the one configured in Pulse. Check the client ID against your provider application.';
    case 'token_expired':
      return 'The identity provider returned an already-expired token. Check that the clocks on Pulse and the provider are in sync.';
    case 'invalid_signature_alg':
      return "The identity provider is issuing HS256 tokens. Configure it to sign ID tokens with RS256 (see your IdP's OIDC settings).";
    case 'nonce_mismatch':
    case 'invalid_nonce':
      return 'Security validation failed (nonce mismatch). Please try again.';
    case 'invalid_claims':
      return 'Pulse could not read the identity claims returned by the provider. Check the server log for details.';
    case 'missing_subject':
      return protocol === 'saml'
        ? 'The SAML assertion did not include a usable NameID subject. Configure your identity provider to send a stable NameID.'
        : 'The ID token did not include a usable subject (sub) claim. Check your identity provider claim configuration.';
    case 'saml_validation_failed':
      return 'SAML assertion validation failed. Please try again or contact an administrator.';
    case 'provider_not_found':
      return 'SSO provider not found or not configured.';
    case 'invalid_provider':
      return 'The single sign-on provider link is invalid. Check the configured ACS or callback URL.';
    case 'provider_not_initialized':
      return 'SSO provider is not properly configured. Contact your administrator.';
    case 'invalid_config':
      return 'Single sign-on is missing a required provider or callback URL setting. Contact your administrator.';
    case 'oidc_init_failed':
      return 'Pulse could not reach or initialize the OIDC provider. Check the issuer URL, TLS trust, and outbound network rules in the server log.';
    case 'saml_init_failed':
    case 'saml_auth_failed':
      return 'Pulse could not reach or initialize the SAML provider. Check that the provider is running, then its metadata URL, TLS trust, and outbound network rules in the server log.';
    case 'access_denied':
      return 'Sign-in was cancelled or denied by your identity provider.';
    case 'consent_required':
    case 'login_required':
    case 'interaction_required':
      return 'Your identity provider requires you to complete sign-in or grant consent. Please try again.';
    case 'invalid_scope':
      return 'The identity provider rejected one or more requested OIDC scopes. Check the configured scopes.';
    case 'invalid_client':
    case 'unauthorized_client':
      return "The identity provider rejected Pulse's client configuration. Check the saved Client ID and secret. If they are right, the identity provider's own log says why.";
    case 'temporarily_unavailable':
      return 'Your identity provider is temporarily unavailable. Please try again shortly.';
    default:
      return 'Single sign-on failed. Please try again or contact an administrator.';
  }
}

export const SSOReturnError: Component<{ message?: string; duringCheck?: boolean }> = (props) => (
  <Show when={props.message}>
    <div
      role="alert"
      class="rounded-md bg-red-50 dark:bg-red-900/25 border border-red-200 dark:border-red-800 px-3 py-2 text-sm text-red-700 dark:text-red-300"
      classList={{
        'mt-4 text-left': props.duringCheck,
      }}
    >
      <Show when={props.duringCheck}>
        <p class="mb-1 font-semibold">Last single sign-on attempt</p>
      </Show>
      {props.message}
    </div>
  </Show>
);
