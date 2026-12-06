import type { LicenseRuntimeCapabilityBlock, LicenseRuntimeIdentity } from '@/api/license';
import type { UpgradeDestination } from '@/utils/upgradeNavigation';
import { resolveUpgradeDestination } from '@/utils/upgradeNavigation';
import { PRO_RUNTIME_SWITCH_ACTION_LABEL, PRO_RUNTIME_SWITCH_HREF } from '@/utils/pricingHandoff';

export const PATROL_AUTONOMY_FEATURE_KEY = 'ai_autofix';
export const PATROL_ALERT_ANALYSIS_FEATURE_KEY = 'ai_alerts';
export const PATROL_AUTONOMY_RUNTIME_REQUIRED_REASON = 'paid_runtime_required';

export type PatrolFeatureAvailabilityKind = 'available' | 'plan_locked' | 'runtime_locked';

// Presentation policy shared by every plan-gated Patrol capability. Each
// capability supplies only its lock state and its own copy; the precedence
// (hidden commercial surfaces, then runtime lock, then plan lock) and the
// action labels stay canonical here. Hidden commercial surfaces win over the
// runtime lock so demo and white-label sessions never see Pro wording.
interface PatrolFeatureAvailabilityPolicy {
  upgradePromptsHidden?: boolean;
  commercialSurfacesHidden?: boolean;
  runtimeCapabilityBlock?: LicenseRuntimeCapabilityBlock;
  runtime?: LicenseRuntimeIdentity;
  planUpgradeDestination: UpgradeDestination;
}

export interface PatrolAutonomyAvailabilityInput extends PatrolFeatureAvailabilityPolicy {
  autoFixLocked: boolean;
}

export interface PatrolAlertAnalysisAvailabilityInput extends PatrolFeatureAvailabilityPolicy {
  alertAnalysisLocked: boolean;
}

export interface PatrolFeatureAvailabilityPresentation {
  kind: PatrolFeatureAvailabilityKind;
  locked: boolean;
  title: string;
  body: string;
  actionLabel?: string;
  destination?: UpgradeDestination;
}

interface PatrolFeatureAvailabilityCopy {
  available: { title: string; body: string };
  planLocked: { title: string; body: string };
  // Plan-locked copy for sessions that hide commercial surfaces. Defaults to
  // planLocked, so it is only needed when that copy mentions plans.
  planLockedCommercialHidden?: { title: string; body: string };
  // Completes "Switch it to Pulse Pro to use ...".
  runtimeFeatureLabel: string;
}

const PATROL_AUTONOMY_COPY: PatrolFeatureAvailabilityCopy = {
  available: {
    title: 'Patrol mode available',
    body: 'Choose the mode for this install.',
  },
  planLocked: {
    title: 'Watch only',
    body: 'This install watches infrastructure and shows issues.',
  },
  runtimeFeatureLabel: 'Patrol modes',
};

const PATROL_ALERT_ANALYSIS_COPY: PatrolFeatureAvailabilityCopy = {
  available: {
    title: 'Container update risk available',
    body: 'Assess risk when container-update alerts fire.',
  },
  planLocked: {
    title: 'Higher license plan required',
    body: "This install's plan does not include container update risk.",
  },
  planLockedCommercialHidden: {
    title: 'Not available',
    body: 'This install does not include container update risk.',
  },
  runtimeFeatureLabel: 'container update risk',
};

// Reads as the object of "is running ...": "the Pulse Community runtime".
function getRuntimeLabel(runtime: LicenseRuntimeIdentity | undefined): string {
  const label = runtime?.label?.trim();
  return label ? `the ${label}` : 'this runtime';
}

function getPatrolFeatureAvailabilityPresentation(
  locked: boolean,
  input: PatrolFeatureAvailabilityPolicy,
  copy: PatrolFeatureAvailabilityCopy,
): PatrolFeatureAvailabilityPresentation {
  if (!locked) {
    return {
      kind: 'available',
      locked: false,
      ...copy.available,
    };
  }

  if (input.commercialSurfacesHidden) {
    return {
      kind: 'plan_locked',
      locked: true,
      ...(copy.planLockedCommercialHidden ?? copy.planLocked),
    };
  }

  if (input.runtimeCapabilityBlock?.reason === PATROL_AUTONOMY_RUNTIME_REQUIRED_REASON) {
    return {
      kind: 'runtime_locked',
      locked: true,
      title: 'Pulse Pro runtime required',
      body: `Your license is active, but this install is running ${getRuntimeLabel(input.runtime)}. Switch it to Pulse Pro to use ${copy.runtimeFeatureLabel}.`,
      // The runtime block only exists for a capability the license already
      // grants, so the next step is changing runtime, not buying a plan.
      ...(input.upgradePromptsHidden
        ? {}
        : {
            actionLabel: PRO_RUNTIME_SWITCH_ACTION_LABEL,
            destination: resolveUpgradeDestination(PRO_RUNTIME_SWITCH_HREF),
          }),
    };
  }

  return {
    kind: 'plan_locked',
    locked: true,
    ...copy.planLocked,
    ...(input.upgradePromptsHidden
      ? {}
      : {
          actionLabel: 'Plans & Billing',
          destination: input.planUpgradeDestination,
        }),
  };
}

export function getPatrolAutonomyAvailabilityPresentation(
  input: PatrolAutonomyAvailabilityInput,
): PatrolFeatureAvailabilityPresentation {
  return getPatrolFeatureAvailabilityPresentation(input.autoFixLocked, input, PATROL_AUTONOMY_COPY);
}

export function getPatrolAlertAnalysisAvailabilityPresentation(
  input: PatrolAlertAnalysisAvailabilityInput,
): PatrolFeatureAvailabilityPresentation {
  return getPatrolFeatureAvailabilityPresentation(
    input.alertAnalysisLocked,
    input,
    PATROL_ALERT_ANALYSIS_COPY,
  );
}
