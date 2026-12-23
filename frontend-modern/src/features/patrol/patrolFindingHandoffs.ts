import type { UnifiedFinding } from '@/stores/aiIntelligence';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import {
  getPatrolProInvestigationHandoff,
  getPatrolWatchOnlyInvestigationNudge,
} from './patrolControlPresentation';
import { sessionCanManagePatrolSettings } from './patrolSessionAccess';
import type { PatrolIntelligenceState } from './usePatrolIntelligenceState';

/** What the review of a finding offers next: Pro, or a mode that investigates. */
export const patrolFindingHandoffs = (state: PatrolIntelligenceState) => ({
  patrolProHandoff: (finding: UnifiedFinding) =>
    getPatrolProInvestigationHandoff({
      autoFixLocked: state.autoFixLocked(),
      commercialSurfacesHidden: presentationPolicyHidesCommercialSurfaces(),
      upgradePromptsHidden: presentationPolicyHidesCommercialSurfaces(),
      upgradeDestination: getUpgradeActionDestination('ai_autofix'),
      severity: finding.severity,
      status: finding.status,
    }),
  patrolModeNudge: (finding: UnifiedFinding) =>
    sessionCanManagePatrolSettings()
      ? getPatrolWatchOnlyInvestigationNudge({
          autoFixLocked: state.autoFixLocked(),
          autonomyLevel: state.autonomyLevel(),
          severity: finding.severity,
          status: finding.status,
        })
      : undefined,
  onPatrolModeNudgeAction: () => void state.handleAutonomyChange('approval'),
  get patrolModeNudgeBusy() {
    return state.isUpdatingAutonomy();
  },
});
