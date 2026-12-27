interface UnifiedAgentLookupStatusPresentation {
  badgeClass: string;
  label: string;
}

export function getUnifiedAgentLookupStatusPresentation(
  connected: boolean,
): UnifiedAgentLookupStatusPresentation {
  if (connected) {
    return {
      badgeClass: 'bg-green-100 text-green-700 dark:bg-green-900/25 dark:text-green-300',
      label: 'Connected',
    };
  }

  return {
    badgeClass: 'bg-amber-100 text-amber-800 dark:bg-amber-900/25 dark:text-amber-200',
    label: 'Not reporting yet',
  };
}
