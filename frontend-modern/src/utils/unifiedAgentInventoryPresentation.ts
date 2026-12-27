// The one install-time choice that gives an agent command access. Copy that
// sends users to it (the installer, locked Docker update pills) must name it
// exactly, so it lives here rather than in each surface.
export function getUnifiedAgentCommandAccessOptionLabel(): string {
  return 'Allow Pulse to run commands on this host';
}

export function getUnifiedAgentClipboardCopySuccessMessage(): string {
  return 'Copied to clipboard';
}

export function getUnifiedAgentClipboardCopyErrorMessage(): string {
  return 'Failed to copy';
}
