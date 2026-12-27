import type { HelpContent } from './types';
import { TROUBLESHOOTING_DOC_URL } from '@/utils/docsLinks';

/**
 * Help content for update-related features
 */
export const updatesHelpContent: HelpContent[] = [
  {
    id: 'updates.proxmox.access',
    title: 'Proxmox update-check access',
    description:
      "Pulse was denied access to this node's package-update list. Inventory and metrics use separate Proxmox permission checks, so they can still work.\n\n" +
      'Proxmox VE 9.2.31 and later accept Sys.Audit on the node for the update list. Earlier versions require Sys.Modify, which also permits refreshing package indexes and is broader than read-only monitoring.\n\n' +
      'You can keep read-only access and check updates in Proxmox. To show update counts in Pulse, review the requirements for your installed Proxmox version and the effective permissions of the exact user or token this connection uses.\n\n' +
      'A denied request does not identify the exact missing privilege or confirm that no updates are available.',
    docUrl: `${TROUBLESHOOTING_DOC_URL}#proxmox-pending-update-access`,
  },
  {
    id: 'updates.pulse.channel',
    title: 'Update Channel',
    description:
      'Choose which Pulse releases to be notified about:\n\n' +
      '- Stable: Production-ready releases only\n' +
      '- Preview: Beta user-testing builds and release candidates\n\n' +
      'Beta builds are expected to change after user feedback. A release candidate is a build that may become stable without product changes. Both can contain bugs, regressions, and migration issues. Use stable for production environments.\n\n' +
      'For major version previews (e.g. v6.5.0-beta.1), we strongly recommend installing ' +
      'as a separate instance rather than upgrading your production installation.',
    examples: [
      'stable - v6.4.0, v6.4.1, etc.',
      'preview - v6.5.0-beta.1, then v6.5.0-rc.1 when it is a release candidate',
    ],
    addedInVersion: 'v4.0.0',
  },
];
