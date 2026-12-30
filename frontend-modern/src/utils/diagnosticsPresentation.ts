export const DIAGNOSTICS_PANEL_COPY = {
  title: 'System Diagnostics',
  description: 'Review connection health, configuration status, and troubleshooting tools.',
  summary: 'Collect runtime information and check configured Proxmox and PBS connections.',
  runSafety: 'Do not run it during a backup, freeze/thaw or an unresponsive-host incident.',
  runSafetyHelp:
    'Diagnostics can make live API and guest-agent requests. During an incident, keep the existing evidence instead. A successful check does not prove ongoing collection has recovered.',
  exportSafety:
    'Nothing is uploaded. Keep the full file private. Review even a sanitised file before sharing.',
  exportSafetyHelp:
    'Downloads use the displayed result without running diagnostics again. Before sharing, look for credentials, secret URLs and private host or personal information.',
  runActionLabel: 'Run Diagnostics',
  runShortLabel: 'Run',
  runningActionLabel: 'Running...',
  runSuccess: 'Diagnostics completed',
  runError:
    'Diagnostics could not be loaded. Previous results have been cleared. Check your access and try again only when live checks are safe.',
  accessUnavailable: 'Diagnostics is not available to this session.',
  exportRequiresResult: 'Run diagnostics first, only when live checks are safe.',
  exportError: 'Diagnostics could not be downloaded. Nothing was uploaded. Try downloading again.',
  exportFullLabel: 'Full (private)',
  exportGithubLabel: 'GitHub (review first)',
  exportFullSuccess: 'Full diagnostics downloaded — keep this file private',
  exportGithubSuccess: 'Sanitised diagnostics downloaded — review before sharing',
  versionLabel: 'Version',
  uptimeLabel: 'Uptime',
  recommendedVersionLabel: 'Recommended version',
} as const;

export const DIAGNOSTICS_EMPTY_STATE_COPY = {
  title: 'No diagnostics data available',
  description: 'Results appear here after you run diagnostics.',
  actionLabel: 'Run Diagnostics',
} as const;

export const DIAGNOSTICS_EMPTY_PBS_MESSAGE = 'No Proxmox Backup Server instances configured.';
