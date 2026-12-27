export interface VMwareConnectionFailurePresentation {
  code?: string;
  category?: string;
  guidance?: string;
  message: string;
  title: string;
  tone: 'danger' | 'warning';
}

interface VMwareConnectionFailurePresentationInput {
  code?: string | null | undefined;
  category?: string | null | undefined;
  message?: string | null | undefined;
  fallback: string;
  defaultGuidance?: string;
  defaultTitle?: string;
  defaultTone?: 'danger' | 'warning';
}

const normalizeOptionalText = (value: string | null | undefined): string | undefined => {
  const trimmed = value?.trim();
  return trimmed ? trimmed : undefined;
};

export const buildVMwareConnectionFailurePresentation = (
  input: VMwareConnectionFailurePresentationInput,
): VMwareConnectionFailurePresentation => {
  const code = normalizeOptionalText(input.code);
  const category = normalizeOptionalText(input.category);
  const message = normalizeOptionalText(input.message) ?? input.fallback;

  if (
    code === 'destination_not_allowed' ||
    code === 'vmware_invalid_config' ||
    category === 'invalid_config'
  ) {
    return {
      code,
      category,
      guidance: 'Review the endpoint with your Pulse instance administrator before retrying.',
      message,
      title: 'Check the vCenter destination',
      tone: 'warning',
    };
  }

  switch (category) {
    case 'unsupported_version':
      return {
        code,
        category,
        guidance:
          'Pulse supports vCenter 8.0U1 and newer. Upgrade vCenter, then retry this connection test.',
        message,
        title: 'Unsupported vCenter version',
        tone: 'warning',
      };
    case 'tls':
      return {
        code,
        category,
        guidance:
          'Install a trusted certificate for vCenter, or enable Skip TLS verification only for controlled lab environments.',
        message,
        title: 'TLS validation failed',
        tone: 'warning',
      };
    case 'auth':
      return {
        code,
        category,
        guidance: 'Verify the username, password, and account scope in vCenter before retrying.',
        message,
        title: 'Authentication failed',
        tone: 'danger',
      };
    case 'permission':
      return {
        code,
        category,
        guidance:
          'Give this account read access to the vCenter inventory and health data, then retry.',
        message,
        title: 'Permissions are insufficient',
        tone: 'warning',
      };
    case 'network':
      return {
        code,
        category,
        guidance:
          'Check that the Pulse server can resolve this host name and reach the port you entered, and that no firewall blocks it.',
        message,
        title: 'Pulse could not reach vCenter',
        tone: 'danger',
      };
    default:
      break;
  }

  return {
    code,
    category,
    guidance:
      input.defaultGuidance ??
      'Review the vCenter endpoint and credentials, then retry the connection test.',
    message,
    title: input.defaultTitle ?? 'VMware connection test failed',
    tone: input.defaultTone ?? 'danger',
  };
};
