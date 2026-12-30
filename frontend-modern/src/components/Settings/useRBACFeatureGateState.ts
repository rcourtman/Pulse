import { Accessor, createMemo, onMount } from 'solid-js';
import {
  getRuntimeLimit,
  isRuntimeCapabilityBlocked,
  hasFeature,
  loadRuntimeCapabilities,
  runtimeCapabilitiesLoaded,
} from '@/stores/license';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import {
  PRO_RUNTIME_SWITCH_ACTION_LABEL,
  PRO_RUNTIME_SWITCH_HREF,
  rememberPlanTask,
} from '@/utils/pricingHandoff';
import { resolveUpgradeDestination } from '@/utils/upgradeNavigation';
import { getRBACFeatureGateCopy, type RBACFeatureGateCopy } from '@/utils/rbacPresentation';

type RBACFeatureGateKind = 'roles' | 'user-assignments';
export type RBACFeatureGateLocation = 'settings_roles_panel' | 'settings_user_assignments_panel';

interface UseRBACFeatureGateStateOptions {
  kind: RBACFeatureGateKind;
  loading: Accessor<boolean>;
  paywallLocation: RBACFeatureGateLocation;
}

export function useRBACFeatureGateState(options: UseRBACFeatureGateStateOptions) {
  const showUpgradePrompts = createMemo(() => !presentationPolicyHidesCommercialSurfaces());
  const licenseReady = createMemo(() => runtimeCapabilitiesLoaded());
  const paidRuntimeRequired = () =>
    licenseReady() && isRuntimeCapabilityBlocked('rbac', 'paid_runtime_required');
  const featureGateCopy = createMemo<RBACFeatureGateCopy>(() =>
    getRBACFeatureGateCopy(options.kind, {
      showCommercialCopy: showUpgradePrompts(),
      paidRuntimeRequired: paidRuntimeRequired(),
    }),
  );
  const upgradeDestination = () =>
    paidRuntimeRequired()
      ? resolveUpgradeDestination(PRO_RUNTIME_SWITCH_HREF)
      : getUpgradeActionDestination('rbac');
  const upgradeLabel = () => (paidRuntimeRequired() ? PRO_RUNTIME_SWITCH_ACTION_LABEL : undefined);
  const rbacEnabled = createMemo(() => licenseReady() && hasFeature('rbac'));
  const paywallVisible = createMemo(
    () => licenseReady() && !hasFeature('rbac') && !options.loading(),
  );
  const seatLimit = createMemo(() => {
    const limit = getRuntimeLimit('max_users')?.limit;
    return typeof limit === 'number' && limit > 0 ? limit : null;
  });
  const upgradePlanHref = createMemo(() => {
    if (!showUpgradePrompts()) return undefined;
    const href = upgradeDestination().href;
    return href || undefined;
  });

  onMount(() => {
    void loadRuntimeCapabilities();
  });

  return {
    featureGateCopy,
    rememberTask: () => rememberPlanTask(options.kind === 'roles' ? 'roles' : 'users'),
    licenseReady,
    paywallVisible,
    rbacEnabled,
    seatLimit,
    showUpgradePrompts,
    upgradeDestination,
    upgradeLabel,
    upgradePlanHref,
  };
}
