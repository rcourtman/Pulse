import { docRouteForPath } from '@/features/docs/docRoutes';

export const SHIPPED_DOCS_ROOT = '/docs';

/**
 * URL for a shipped document. This resolves to the in-app viewer route, which
 * renders the markdown. The raw source stays served at `/docs/<name>.md` for
 * anyone who wants the file itself.
 */
export function getShippedDocUrl(filename: string): string {
  return docRouteForPath(filename);
}

export const TROUBLESHOOTING_DOC_URL = getShippedDocUrl('TROUBLESHOOTING.md');
export const PRIVACY_DOC_URL = getShippedDocUrl('PRIVACY.md');
export const CONFIGURATION_DOC_URL = getShippedDocUrl('CONFIGURATION.md');
export const PROXY_AUTH_DOC_URL = getShippedDocUrl('PROXY_AUTH.md');
export const SECURITY_DOC_URL = getShippedDocUrl('SECURITY.md');
export const TERMS_DOC_URL = getShippedDocUrl('TERMS.md');
export const API_TOKEN_SCOPES_DOC_URL = `${CONFIGURATION_DOC_URL}#token-scopes`;
export const AGENT_SUBSTRATE_DOC_URL = getShippedDocUrl('AGENT_SUBSTRATE.md');
export const MAP_DOC_URL = getShippedDocUrl('MAP.md');
export const SIGN_IN_HELP_DOC_URL = `${TROUBLESHOOTING_DOC_URL}#signing-in-and-first-setup`;
export const CERTIFICATE_HELP_DOC_URL = `${TROUBLESHOOTING_DOC_URL}#proxmox-or-pbs-certificate-validation-failed`;
export const GUEST_MEMORY_HELP_DOC_URL = `${TROUBLESHOOTING_DOC_URL}#guest-memory-is-high-but-available-memory-is-plentiful`;
export const BACKUP_SAFETY_DOC_URL = `${getShippedDocUrl('VM_DISK_MONITORING.md')}#backup-safety`;
export const CONFIGURATION_TRANSFER_DOC_URL = `${getShippedDocUrl('MIGRATION.md')}#configuration-transfer`;
export const HTTPS_SETUP_DOC_URL = `${CONFIGURATION_DOC_URL}#-https--tls`;
export const HTTPS_BEHIND_PROXY_DOC_URL = `${getShippedDocUrl('REVERSE_PROXY.md')}#https-http-only-in-security-posture`;

// Help for the in-app update extraction stall seen on memory-constrained LXCs
// and small hosts (#5422). The update confirmation and progress windows both
// link it.
export const LOW_MEMORY_UPDATE_DOC_URL = `${getShippedDocUrl('AUTO_UPDATE.md')}#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host`;

// Help for a container update refused because the host's command connection
// is down while commands are enabled (#1891). The locked Update pill links it.
export const DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL = `${getShippedDocUrl('DOCKER.md')}#command-agent-is-not-connected`;
