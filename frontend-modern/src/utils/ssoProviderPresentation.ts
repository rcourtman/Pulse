import type { SSOProviderTestSource } from '@/components/Settings/ssoProvidersModel';

export type SSOProviderType = 'oidc' | 'saml';

interface SSOProviderFeatureGateCopy {
  title: string;
  subtitle: string;
  body: string;
}

export interface SSOProviderSummaryLike {
  type: SSOProviderType;
  oidcIssuerUrl?: string;
  samlIdpEntityId?: string;
  samlMetadataUrl?: string;
}

interface SSOAdminMappingLike {
  type: SSOProviderType;
  groupsClaim?: string;
  groupRoleMappings?: Record<string, string>;
}

export interface SSOAdminAccessNotice {
  message: string;
  actionLabel: string;
  field: 'groupRoleMappings' | 'groupsClaim';
}

export function getSSOProviderTypeLabel(type: SSOProviderType): string {
  return type === 'oidc' ? 'OIDC' : 'SAML';
}

export function getSSOProviderAddButtonLabel(type: SSOProviderType): string {
  return `Add ${getSSOProviderTypeLabel(type)}`;
}

export function getSSOSamlFeatureGateCopy(): SSOProviderFeatureGateCopy {
  return {
    title: 'Single Sign-On',
    subtitle: 'Single Sign-On',
    body: 'OIDC, SAML, and multi-provider SSO are included with Community and higher tiers.',
  };
}

export function getSSOProviderModalTitle(editing: boolean, type: SSOProviderType): string {
  return `${editing ? 'Edit' : 'Add'} ${getSSOProviderTypeLabel(type)} Provider`;
}

export function getSSOProviderEmptyStateDescription(): string {
  return 'Add an OIDC or SAML provider to get started.';
}

export function getSSOProviderEmptyStateTitle(): string {
  return 'No SSO providers configured';
}

export function getSSOProvidersLoadingState() {
  return {
    text: 'Loading SSO providers…',
  } as const;
}

export function getSSOProvidersLoadErrorMessage(): string {
  return 'Unable to load SSO providers.';
}

export function getSSOProviderDetailsLoadErrorMessage(): string {
  return 'Could not open settings. Try Edit again.';
}

export function getSSOProviderSaveSuccessMessage(isEdit: boolean): string {
  return isEdit ? 'SSO provider has been updated.' : 'SSO provider has been created.';
}

export function getSSOProviderSaveErrorMessage(error?: unknown): string {
  const message = (
    error instanceof Error ? error.message : typeof error === 'string' ? error : ''
  ).trim();
  // Only short human guidance belongs in the editor, never markup, malformed
  // envelopes, object coercions or an unbounded upstream response.
  if (
    !message ||
    message.length > 500 ||
    /^[{["]/.test(message) ||
    /[<>\u0000-\u001F\u007F]/.test(message) // eslint-disable-line no-control-regex -- intentional sanitization
  ) {
    return 'Unable to save the SSO provider. Check the connection and try saving again.';
  }
  return `Unable to save the SSO provider: ${message}`;
}

export function getSSOProviderDeleteSuccessMessage(): string {
  return 'SSO provider has been removed.';
}

export function getSSOProviderDeleteErrorMessage(): string {
  return 'Unable to remove the SSO provider.';
}

export function getSSOProviderToggleSuccessMessage(enabled: boolean): string {
  return enabled ? 'SSO provider has been enabled.' : 'SSO provider has been disabled.';
}

export function getSSOProviderToggleErrorMessage(): string {
  return 'Unable to update the SSO provider.';
}

export function getSSOCopySuccessMessage(label: string): string {
  return `${label} has been copied to the clipboard.`;
}

export function getSSOCopyErrorMessage(label: string): string {
  return `Unable to copy ${label.toLowerCase()}. Select and copy the URL manually.`;
}

export function getSSOConnectionTestSuccessMessage(): string {
  return 'Connection test completed successfully.';
}

export function getSSOConnectionTestFailureMessage(message: string): string {
  return `Connection test failed: ${message}`;
}

export function getSSOConnectionTestErrorMessage(): string {
  return 'Unable to run the connection test.';
}

export function getSSOConnectionTestLimitedMessage(): string {
  return 'Too many connection tests or sign-in attempts. Wait a minute, then test again.';
}

function discoveryStatusAdvice(status: number): string {
  if (status === 401 || status === 403) {
    return 'The OIDC discovery document must be readable without signing in. Check the access rules of the provider and any proxy in front of it.';
  }
  if (status >= 500) {
    return 'The provider, or a proxy in front of it, has a fault. Check that it is running, then test again.';
  }
  return 'No OIDC discovery document at this Issuer URL. Check its path, and any proxy in front of it.';
}

export function getSSODraftTestFinding(source: SSOProviderTestSource, body: unknown) {
  // Classify only structured findings for the source that was checked.
  // Provider text, URLs, XML and error details do not belong in this result.
  if (
    body === null ||
    typeof body !== 'object' ||
    !('success' in body) ||
    body.success !== false ||
    !('error' in body)
  ) {
    return null;
  }
  const finding = (failureLabel: string, message: string) => ({
    failureLabel,
    message: `${message} Nothing saved. Sign-in not tested.`,
  });
  const code = body.error;
  switch (source) {
    case 'oidc-issuer':
      if (typeof code === 'string' && /^HTTP \d{3}$/.test(code)) {
        return finding(`Answered ${code}`, discoveryStatusAdvice(Number(code.slice(5))));
      }
      switch (code) {
        case 'issuer_mismatch':
          return finding('Issuer mismatch', 'Check the exact Issuer URL in your IdP settings.');
        case 'invalid_url':
          return finding('Invalid Issuer URL', 'Enter a full HTTP or HTTPS Issuer URL.');
        case 'fetch_failed':
          return finding(
            'Provider not reached',
            'Check the address, port and TLS certificate from the Pulse server. Loopback and link-local addresses are blocked unless PULSE_SSO_TRUSTED_ORIGINS lists them.',
          );
        case 'read_failed':
        case 'parse_failed':
        case 'missing_discovery_issuer':
          return finding(
            'Not an OIDC provider',
            'This address answered, but not with a usable OIDC discovery document. Check the Issuer URL.',
          );
        default:
          return null;
      }
    case 'saml-metadata-url':
      switch (code) {
        case 'invalid_url':
          return finding('Invalid metadata URL', 'Enter a full HTTP or HTTPS IdP Metadata URL.');
        case 'fetch_failed':
          return finding(
            'Metadata not read',
            'Check that Pulse can read SAML XML from the IdP Metadata URL.',
          );
        case 'metadata_incomplete':
          return finding(
            'Metadata incomplete',
            'Use IdP metadata with an entity ID and SSO URL, not SP metadata.',
          );
        default:
          return null;
      }
    case 'saml-metadata-xml':
      switch (code) {
        case 'parse_failed':
          return finding(
            'Invalid metadata XML',
            'Saved metadata XML is unreadable. Test an IdP Metadata URL instead.',
          );
        case 'metadata_incomplete':
          return finding(
            'Metadata incomplete',
            'Saved XML needs an IdP identity and SSO URL. Test an IdP Metadata URL instead.',
          );
        default:
          return null;
      }
    case 'saml-manual-url':
      return code === 'invalid_url'
        ? finding('Invalid SSO URL', 'Enter a full HTTP or HTTPS IdP SSO URL.')
        : null;
  }
}

export function getSSOMetadataUrlRequiredMessage(): string {
  return 'Enter an IdP metadata URL.';
}

export function getSSOMetadataFetchErrorMessage(error?: unknown): string {
  // Preview callbacks, proxies and network errors can contain private provider
  // data. Use recognised categories only, never their message or raw response.
  const failure =
    error && typeof error === 'object' ? (error as { code?: unknown; status?: unknown }) : {};
  if (failure.status === 403) {
    return 'Metadata preview was refused. Check your administrator session and permissions, then try again. Your draft has not been saved.';
  }
  if (failure.status === 429 || failure.code === 'rate_limited') {
    return 'Too many metadata previews. Wait a moment and try again. Your draft has not been saved.';
  }
  switch (failure.code) {
    case 'validation_error':
      return 'Unable to preview SAML metadata. Check the metadata URL and try again. Your draft has not been saved.';
    case 'fetch_error':
      return 'Unable to fetch SAML metadata. Check the URL, provider availability and TLS trust on the Pulse server, then try again. Your draft has not been saved.';
    case 'parse_error':
      return 'Unable to parse SAML metadata. Check that the URL returns a SAML metadata document. Your draft has not been saved.';
    default:
      return 'Unable to preview SAML metadata. Check the connection and metadata URL, then try again. Your draft has not been saved.';
  }
}

export function getSSOProviderSummary(provider: SSOProviderSummaryLike): string {
  if (provider.type === 'oidc') {
    return provider.oidcIssuerUrl || '';
  }

  return provider.samlIdpEntityId || provider.samlMetadataUrl || '';
}

// Sign-in alone never grants administrator access. Report only what the saved
// settings prove: a custom or hand-assigned role can still grant that access.
export function getSSOAdminAccessNotice(
  provider: SSOAdminMappingLike,
): SSOAdminAccessNotice | null {
  // OIDC reads no groups at all without a claim name. SAML can take its
  // attribute from settings the provider list does not carry.
  const readsNoGroups = provider.type === 'oidc' && !provider.groupsClaim?.trim();
  const mapsAdmin = Object.entries(provider.groupRoleMappings ?? {}).some(
    ([group, role]) => group.trim() !== '' && role === 'admin',
  );
  if (!mapsAdmin) {
    return {
      message: `No group is mapped to the admin role. People who sign in here do not become administrators unless another role gives them that access. In Group Role Mappings, add a group you trust, for example pulse-admins=admin.${
        readsNoGroups ? ' Fill in Groups Claim too, or Pulse cannot see anyone’s groups.' : ''
      }`,
      actionLabel: 'Map an administrator group',
      field: 'groupRoleMappings',
    };
  }
  if (readsNoGroups) {
    return {
      message:
        'A group is mapped to the admin role, but Groups Claim is blank, so Pulse cannot see anyone’s groups. Enter the claim your identity provider sends groups in, often groups.',
      actionLabel: 'Set Groups Claim',
      field: 'groupsClaim',
    };
  }
  return null;
}

export function getSSOProviderCardClass(enabled: boolean): string {
  return enabled
    ? 'p-4 rounded-md border bg-surface border-border'
    : 'p-4 rounded-md border bg-surface-alt border-border';
}

export function getSSOProviderTypeBadgeClass(): string {
  return 'px-1.5 py-0.5 text-xs font-medium rounded-sm bg-surface-hover';
}

export function getSSOTestResultPresentation(success: boolean) {
  if (success) {
    return {
      panelClass:
        'p-4 rounded-md border bg-green-50 dark:bg-green-900/25 border-green-200 dark:border-green-800',
      iconClass: 'w-5 h-5 text-emerald-700 dark:text-emerald-300 shrink-0 mt-0.5',
      titleClass: 'text-sm font-medium text-green-800 dark:text-green-200',
      errorClass: 'text-xs text-red-700 dark:text-red-300 mt-1',
    };
  }

  return {
    panelClass:
      'p-4 rounded-md border bg-red-50 dark:bg-red-900/25 border-red-200 dark:border-red-800',
    iconClass: 'w-5 h-5 text-rose-700 dark:text-rose-300 shrink-0 mt-0.5',
    titleClass: 'text-sm font-medium text-red-800 dark:text-red-200',
    errorClass: 'text-xs text-red-700 dark:text-red-300 mt-1',
  };
}

// A missing registration URL is not a diagnosis: the server may lack a public
// base or reject the provider's saved endpoint settings. Do not invent a URL
// or promise that changing PublicURL alone will repair it.
export function getSSOEndpointUnavailableHint(endpointLabel: string): string {
  return `No ${endpointLabel} available. Check Settings > System public URL and saved provider settings.`;
}

export function getSSOCertificatePresentation(isExpired: boolean) {
  return {
    containerClass: isExpired
      ? 'text-xs px-2 py-1 rounded-sm bg-red-100 dark:bg-red-900/25 text-red-700 dark:text-red-300'
      : 'text-xs px-2 py-1 rounded-sm bg-surface-hover text-base-content',
    expiredLabelClass: 'ml-1 text-red-700 dark:text-red-300 font-medium',
    expiredLabel: '(Expired!)',
  };
}
