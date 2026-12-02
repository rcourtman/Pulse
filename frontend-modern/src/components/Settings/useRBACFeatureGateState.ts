import { Accessor, createMemo, onMount } from 'solid-js';
import {
  getRuntimeLimit,
  hasFeature,
  loadRuntimeCapabilities,
  runtimeCapabilitiesLoaded,
} from '@/stores/license';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { presentationPolicyHidesCommercialSurfaces } from '@/stores/sessionPresentationPolicy';
import { getRBACFeatureGateCopy, type RBACFeatureGateCopy } from '@/utils/rbacPresentation';

export type RBACFeatureGateKind = 'roles' | 'user-assignments';
export type RBACFeatureGateLocation = 'settings_roles_panel' | 'settings_user_assignments_panel';

interface UseRBACFeatureGateStateOptions {
  kind: RBACFeatureGateKind;
  loading: Accessor<boolean>;
  paywallLocation: RBACFeatureGateLocation;
}

export function useRBACFeatureGateState(options: UseRBACFeatureGateStateOptions) {
  const showUpgradePrompts = createMemo(() => !presentationPolicyHidesCommercialSurfaces());
  const featureGateCopy = createMemo<RBACFeatureGateCopy>(() =>
    getRBACFeatureGateCopy(options.kind, { showCommercialCopy: showUpgradePrompts() }),
  );
  const licenseReady = createMemo(() => runtimeCapabilitiesLoaded());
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
    const href = getUpgradeActionDestination('rbac').href;
    return href || undefined;
  });

  onMount(() => {
    void loadRuntimeCapabilities();
  });

  return {
    featureGateCopy,
    licenseReady,
    paywallVisible,
    rbacEnabled,
    seatLimit,
    showUpgradePrompts,
    upgradePlanHref,
  };
}
