interface AgentProfilesFeatureGateCopy {
  title: string;
  subtitle: string;
  body: string;
}

export function getAgentProfilesFeatureGateCopy(
  paidRuntimeRequired = false,
): AgentProfilesFeatureGateCopy {
  if (paidRuntimeRequired) {
    return {
      title: 'Pulse Pro runtime required',
      subtitle: 'Your license includes agent profiles.',
      body: 'Switch this install to Pulse Pro to create and assign profiles to your agents.',
    };
  }
  return {
    title: 'Agent Profiles',
    subtitle: 'Centralized agent configuration',
    body: 'Create reusable configuration profiles for your agents. Manage Docker monitoring, logging, and reporting intervals from a central location.',
  };
}

export function getAgentProfilesEmptyState(): string {
  return 'No profiles yet. Create one to get started.';
}

export function getAgentProfileAssignmentsEmptyState(): string {
  return 'No agents connected. Install an agent to assign profiles.';
}
