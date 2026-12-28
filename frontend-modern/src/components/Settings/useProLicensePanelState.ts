import { createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import { useLocation, useNavigate } from '@solidjs/router';
import { loadCommercialPosture } from '@/stores/licenseCommercial';
import { loadRuntimeCapabilities } from '@/stores/license';
import { STORAGE_KEYS } from '@/utils/localStorage';
import { updateStore } from '@/stores/updates';
import {
  licenseEntitlements,
  licenseEntitlementsLoadError,
  loadLicenseEntitlements,
} from '@/stores/licenseEntitlements';
import {
  fetchAgentOperationsLoopStatus,
  type AgentOperationsLoopStatus,
} from '@/api/agentCapabilities';
import { LicenseAPI } from '@/api/license';
import { UpdatesAPI, type ProRuntimeSwitch, type UpdateStatus } from '@/api/updates';
import {
  formatLicensePlanVersion,
  getSelfHostedActivationSuccessPresentation,
  getCommercialMigrationNotice,
  getGrandfatheredPriceContinuityNotice,
  getSelfHostedPlanStatusPresentation,
  getSelfHostedPlanComparisonPresentation,
  getSelfHostedCurrentPlanPresentation,
  getLicenseFeatureLabel,
  getPurchaseActivationNotice,
  getSelfHostedCurrentPlanStatusPresentation,
  getLicenseSubscriptionStatusPresentation,
  getLicenseTierLabel,
  hasPulseProRuntimeMismatch,
  requiresPulseProRuntime,
  isDisplayableLicenseFeature,
} from '@/utils/licensePresentation';
import {
  getSelfHostedBillingHref,
  getSelfHostedBillingPlanDetail,
  getSelfHostedBillingPlanIntent,
  getSelfHostedBillingPurchaseArrival,
  beginPlanCheckout,
  shouldOpenPlanKeyEntry,
  isPlanRecovery,
  takePlanCheckoutTask,
  rememberPlanTask,
  resolveSelfHostedBillingSection,
  resolveSelfHostedPurchaseStartDestination,
  SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
  SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
  SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_CANCELLED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_EXPIRED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE,
  SELF_HOSTED_PRO_BILLING_PLAN_DETAILS_QUERY_PARAM,
  SELF_HOSTED_PRO_BILLING_PLAN_HREF,
  SELF_HOSTED_PRO_BILLING_PLAN_INTENT_QUERY_PARAM,
  SELF_HOSTED_PRO_BILLING_PLAN_ROUTE,
  SELF_HOSTED_PRO_BILLING_PURCHASE_QUERY_PARAM,
  type SelfHostedBillingPlanIntent,
  type SelfHostedBillingPurchaseArrival,
  type SelfHostedBillingSection,
} from '@/utils/pricingHandoff';
import {
  buildSelfHostedCommercialPlanModel,
  LIFETIME_DAYS_REMAINING_LABEL,
} from '@/utils/commercialBillingModel';
import { getSelfHostedPlanDefinitionForBillingTier } from '@/utils/selfHostedPlans';
import { resolveUpgradeDestination, type UpgradeDestination } from '@/utils/upgradeNavigation';
import { getPlanTask, SELF_HOSTED_PRO_BILLING_PRESENTATION } from './selfHostedBillingPresentation';

const formatDate = (value?: string | null) => {
  if (!value) return 'Not available';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString();
};

const formatUnixDate = (value?: number) => {
  if (typeof value !== 'number') return 'Not available';
  const date = new Date(value * 1000);
  if (Number.isNaN(date.getTime())) return 'Not available';
  return date.toLocaleDateString();
};

export function useProLicensePanelState() {
  const location = useLocation();
  const navigate = useNavigate();
  const purchaseResult = getSelfHostedBillingPurchaseArrival(location.search);
  const taskName = takePlanCheckoutTask(purchaseResult);
  const [task, setTask] = createSignal(taskName && getPlanTask(taskName));
  const [licenseKey, setLicenseKey] = createSignal('');
  const [loading, setLoading] = createSignal(false);
  const [panelDataSettled, setPanelDataSettled] = createSignal(
    Boolean(licenseEntitlements() || licenseEntitlementsLoadError()),
  );
  const [activating, setActivating] = createSignal(false);
  const [clearing, setClearing] = createSignal(false);
  const [recoveryFeedback, setRecoveryFeedback] = createSignal<{
    type: 'success' | 'error';
    message: string;
  } | null>(null);
  const [purchaseActivationResult, setPurchaseActivationResult] = createSignal('');
  const [purchaseActivationIntent, setPurchaseActivationIntent] =
    createSignal<SelfHostedBillingPlanIntent | null>(null);
  const [activationSuccessSource, setActivationSuccessSource] = createSignal<
    'manual' | 'purchase' | null
  >(null);
  const [agentOperationsStatus, setAgentOperationsStatus] =
    createSignal<AgentOperationsLoopStatus | null>(null);
  const [proRuntimeSwitch, setProRuntimeSwitch] = createSignal<ProRuntimeSwitch | null>(null);
  const [proRuntimeSwitchLoading, setProRuntimeSwitchLoading] = createSignal(false);
  const [proRuntimeSwitchLoadError, setProRuntimeSwitchLoadError] = createSignal<string | null>(
    null,
  );
  const [switchingProRuntime, setSwitchingProRuntime] = createSignal(false);
  const [proRuntimeSwitchStatus, setProRuntimeSwitchStatus] = createSignal<UpdateStatus | null>(
    null,
  );
  const [proRuntimeSwitchError, setProRuntimeSwitchError] = createSignal<string | null>(null);
  let proRuntimeStatusPollTimer: number | null = null;

  const stopProRuntimeStatusPolling = () => {
    if (proRuntimeStatusPollTimer !== null) {
      window.clearInterval(proRuntimeStatusPollTimer);
      proRuntimeStatusPollTimer = null;
    }
  };
  onCleanup(stopProRuntimeStatusPolling);

  const entitlements = createMemo(() => licenseEntitlements());
  const subscriptionState = createMemo(() => entitlements()?.subscription_state);
  const canOfferPurchase = () =>
    Boolean(entitlements()) &&
    !licenseEntitlementsLoadError() &&
    !requiresPulseProRuntime(entitlements());
  const trialExpiryUnix = createMemo(() => entitlements()?.trial_expires_at);
  const trialDaysRemaining = createMemo(() => entitlements()?.trial_days_remaining);
  const selfHostedPlanDefinition = createMemo(() =>
    getSelfHostedPlanDefinitionForBillingTier(entitlements()?.tier),
  );

  const loadPatrolOperatorStatus = async () => {
    try {
      setAgentOperationsStatus(await fetchAgentOperationsLoopStatus());
    } catch {
      setAgentOperationsStatus(null);
    }
  };

  const shouldLoadPatrolOperatorStatus = () => {
    const tier = selfHostedPlanDefinition()?.tier;
    return tier === 'pro' || tier === 'business';
  };

  const loadPatrolOperatorStatusIfNeeded = async () => {
    if (!shouldLoadPatrolOperatorStatus()) {
      setAgentOperationsStatus(null);
      return;
    }
    await loadPatrolOperatorStatus();
  };

  const loadProRuntimeSwitch = async () => {
    if (!hasPulseProRuntimeMismatch(entitlements())) {
      setProRuntimeSwitch(null);
      setProRuntimeSwitchLoadError(null);
      return;
    }
    setProRuntimeSwitchLoading(true);
    setProRuntimeSwitchLoadError(null);
    try {
      const result = await UpdatesAPI.checkProRuntimeSwitch();
      setProRuntimeSwitch(result);
    } catch (error) {
      setProRuntimeSwitch(null);
      setProRuntimeSwitchLoadError(
        error instanceof Error ? error.message : 'Could not check Pulse Pro runtime availability',
      );
    } finally {
      setProRuntimeSwitchLoading(false);
    }
  };

  const loadPanelData = async () => {
    setLoading(true);
    try {
      await loadLicenseEntitlements(true);
    } finally {
      setLoading(false);
      setPanelDataSettled(true);
    }
    await loadProRuntimeSwitch();
  };

  const refreshPlanAccess = async () => {
    await Promise.all([
      loadPanelData(),
      loadCommercialPosture(true),
      loadRuntimeCapabilities(true),
    ]);
    await loadPatrolOperatorStatusIfNeeded();
  };

  const presentPurchaseArrival = (result: SelfHostedBillingPurchaseArrival) => {
    setPurchaseActivationResult(result);
    setPurchaseActivationIntent(getSelfHostedBillingPlanIntent(location.search));
    const params = new URLSearchParams(location.search);
    params.delete(SELF_HOSTED_PRO_BILLING_PURCHASE_QUERY_PARAM);
    if (result === SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED) {
      setActivationSuccessSource('purchase');
      params.delete(SELF_HOSTED_PRO_BILLING_PLAN_INTENT_QUERY_PARAM);
    } else if (isPlanRecovery(result)) {
      params.set(
        SELF_HOSTED_PRO_BILLING_PLAN_DETAILS_QUERY_PARAM,
        SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      );
    }
    const nextSearch = params.toString();
    const nextPath = `${SELF_HOSTED_PRO_BILLING_PLAN_ROUTE}${nextSearch ? `?${nextSearch}` : ''}${location.hash ?? ''}`;
    navigate(nextPath, { replace: true, scroll: false });
  };

  // A checkout that has lost its opener can still notify the original Plans
  // view by consuming the pending task. Re-read the server before changing
  // any access. Returning to the tab also works with browser storage disabled.
  let refreshOnReturn = false;
  const onCheckoutStart = () => {
    refreshOnReturn = true;
    beginPlanCheckout();
  };
  const refreshAfterCheckout = async (event: Event) => {
    if (event instanceof StorageEvent) {
      // A buyer may have checked this tab or reloaded it before paying.
      // Completion in the other tab must still refresh this view.
      if (event.key !== STORAGE_KEYS.PENDING_PLAN_CHECKOUT) return;
      if (event.newValue !== null) {
        if (!shouldOpenPlanKeyEntry(event.newValue) || requiresPulseProRuntime(entitlements())) {
          return;
        }
        presentPurchaseArrival(SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED);
      }
    } else if (!refreshOnReturn || document.visibilityState !== 'visible') return;
    refreshOnReturn = false;
    await refreshPlanAccess();
    // Another tab might have entered an existing key. A refresh proves
    // the current license and build, not that a new purchase completed.
    if (requiresPulseProRuntime(entitlements())) setPurchaseActivationResult('');
  };
  onMount(() => {
    document.addEventListener('visibilitychange', refreshAfterCheckout);
    window.addEventListener('storage', refreshAfterCheckout);
    onCleanup(() => {
      document.removeEventListener('visibilitychange', refreshAfterCheckout);
      window.removeEventListener('storage', refreshAfterCheckout);
    });
    if (purchaseResult) presentPurchaseArrival(purchaseResult);
    void loadPanelData().then(() => {
      void loadPatrolOperatorStatusIfNeeded();
    });
  });

  const requestedSection = createMemo<SelfHostedBillingSection>(() =>
    resolveSelfHostedBillingSection(location.pathname, location.search, location.hash),
  );

  const activeSection = createMemo<SelfHostedBillingSection>(() => {
    return requestedSection() === 'usage' ? 'plan' : requestedSection();
  });

  createEffect(() => {
    if (!panelDataSettled()) {
      return;
    }
    if (requestedSection() !== 'usage') {
      return;
    }
    navigate(SELF_HOSTED_PRO_BILLING_PLAN_ROUTE, { replace: true, scroll: false });
  });

  const setActiveSection = (section: string) => {
    if (section !== 'plan') {
      return;
    }
    navigate(SELF_HOSTED_PRO_BILLING_PLAN_ROUTE, { replace: false, scroll: false });
  };
  const showRecoveryByDefault = createMemo(
    () =>
      activeSection() === 'plan' &&
      getSelfHostedBillingPlanDetail(location.search) === SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
  );
  const showPlanSelectionPrompt = createMemo(
    () =>
      activeSection() === 'plan' &&
      canOfferPurchase() &&
      !showRecoveryByDefault() &&
      purchaseActivationResult().trim().length === 0 &&
      getSelfHostedBillingPlanIntent(location.search) ===
        SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
  );
  const planSelectionPrompt = createMemo(() => {
    if (!showPlanSelectionPrompt()) {
      return null;
    }
    return {
      tone: 'border-sky-200 dark:border-sky-900/25 bg-sky-50 dark:bg-sky-950/25 text-sky-900 dark:text-sky-100',
      title: SELF_HOSTED_PRO_BILLING_PRESENTATION.planSelectionPromptTitle,
      body: SELF_HOSTED_PRO_BILLING_PRESENTATION.planSelectionPromptBody,
      actionLabel: SELF_HOSTED_PRO_BILLING_PRESENTATION.planSelectionPromptActionLabel,
      actionDestination: resolveSelfHostedPurchaseStartDestination(
        SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
      ),
    };
  });

  const statusPresentation = createMemo(() =>
    getLicenseSubscriptionStatusPresentation(subscriptionState()),
  );

  const hasLicenseDetails = createMemo(() => {
    const current = entitlements();
    if (!current) return false;
    return Boolean(
      current.licensed_email ||
      current.expires_at ||
      current.trial_expires_at ||
      current.tier !== 'free',
    );
  });

  const formattedTier = createMemo(() => {
    const current = entitlements();
    if (!current) return 'Unknown';
    return getLicenseTierLabel(current.tier);
  });
  const formattedPlanTerms = createMemo(() =>
    formatLicensePlanVersion(entitlements()?.plan_version),
  );

  const formattedFeatures = createMemo(() => {
    const current = entitlements();
    if (!current?.capabilities?.length) return [];
    return current.capabilities
      .filter((feature) => isDisplayableLicenseFeature(feature))
      .map((feature) => getLicenseFeatureLabel(feature));
  });

  const displayedExpiry = createMemo(() => {
    const current = entitlements();
    if (current?.is_lifetime) return 'Never (Lifetime)';
    if (typeof current?.expires_at === 'string' && current.expires_at.length > 0) {
      return formatDate(current.expires_at);
    }
    if (subscriptionState() === 'trial') return formatUnixDate(trialExpiryUnix());
    return 'Not available';
  });

  const displayedDaysRemaining = createMemo(() => {
    const current = entitlements();
    if (current?.is_lifetime) return LIFETIME_DAYS_REMAINING_LABEL;
    if (subscriptionState() === 'trial' && typeof trialDaysRemaining() === 'number') {
      return trialDaysRemaining();
    }
    if (typeof current?.expires_at === 'string' && typeof current.days_remaining === 'number') {
      return current.days_remaining;
    }
    return 'Unknown';
  });

  const looksLikeLegacyLicenseKey = createMemo(() => {
    const trimmed = licenseKey().trim();
    if (!trimmed || trimmed.startsWith('ppk_live_')) {
      return false;
    }
    const segments = trimmed.split('.');
    return segments.length === 3 && segments.every((segment) => segment.length > 0);
  });

  const currentRetailPlanDefinition = createMemo(() => selfHostedPlanDefinition());

  const purchaseActivationNotice = createMemo(() => {
    if (!canOfferPurchase() || purchaseActivationResult().trim().toLowerCase() === 'activated') {
      return null;
    }
    return getPurchaseActivationNotice(purchaseActivationResult());
  });
  const patrolOperatorStatus = createMemo(() => {
    const status = agentOperationsStatus();
    if (!status) {
      return null;
    }
    return {
      nextAction: status.nextAction,
      progressLabel: status.progressLabel,
      patrolControlOperationsLoopStarterCount: status.patrolControlOperationsLoopStarterCount,
      patrolControlCompletedOperationsLoopCount: status.patrolControlCompletedOperationsLoopCount,
      patrolControlResolvedOperationsLoopCount: status.patrolControlResolvedOperationsLoopCount,
      patrolControlValueState: status.patrolControlValueState,
      patrolAutonomyOperationsLoopStarterCount: status.patrolAutonomyOperationsLoopStarterCount,
      patrolAutonomyCompletedOperationsLoopCount: status.patrolAutonomyCompletedOperationsLoopCount,
      patrolAutonomyResolvedOperationsLoopCount: status.patrolAutonomyResolvedOperationsLoopCount,
      patrolAutonomyValueState: status.patrolAutonomyValueState,
      proActivationOperationsLoopStarterCount: status.proActivationOperationsLoopStarterCount,
      proActivationCompletedOperationsLoopCount: status.proActivationCompletedOperationsLoopCount,
      proActivationResolvedOperationsLoopCount: status.proActivationResolvedOperationsLoopCount,
      proActivationValueProofState: status.proActivationValueProofState,
      externalAgentReady: status.externalAgentReady,
    };
  });
  const activationSuccessSummary = createMemo(() =>
    getSelfHostedActivationSuccessPresentation({
      entitlements: entitlements(),
      displayableCapabilities: formattedFeatures(),
      patrolOperatorStatus: patrolOperatorStatus(),
      source: activationSuccessSource(),
      task: task(),
    }),
  );
  const purchaseActivationAction = createMemo<{
    label: string;
    destination: UpgradeDestination;
  } | null>(() => {
    if (!canOfferPurchase()) return null;
    const purchase = purchaseActivationResult().trim().toLowerCase();
    const intent = purchaseActivationIntent();
    switch (purchase) {
      case SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED:
        if (intent === SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT) {
          return {
            label: SELF_HOSTED_PRO_BILLING_PRESENTATION.purchaseActivatedPlanActionLabel,
            destination: resolveUpgradeDestination(SELF_HOSTED_PRO_BILLING_PLAN_HREF),
          };
        }
        return null;
      case SELF_HOSTED_PRO_BILLING_PURCHASE_CANCELLED:
        return {
          label: SELF_HOSTED_PRO_BILLING_PRESENTATION.purchaseCancelledActionLabel,
          destination: resolveSelfHostedPurchaseStartDestination(intent),
        };
      // Losing the return state does not tell us whether payment went through.
      case SELF_HOSTED_PRO_BILLING_PURCHASE_EXPIRED:
      case SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED:
        return {
          label: SELF_HOSTED_PRO_BILLING_PRESENTATION.purchaseRecoveryActionLabel,
          destination: resolveUpgradeDestination(
            getSelfHostedBillingHref('plan', {
              intent,
              detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
            }),
          ),
        };
      case SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE:
        return {
          label: SELF_HOSTED_PRO_BILLING_PRESENTATION.purchaseUnavailableActionLabel,
          destination: resolveSelfHostedPurchaseStartDestination(intent),
        };
      default:
        return null;
    }
  });

  const commercialMigrationNotice = createMemo(() =>
    getCommercialMigrationNotice(entitlements()?.commercial_migration),
  );

  const grandfatheredPriceNotice = createMemo(() =>
    getGrandfatheredPriceContinuityNotice(
      entitlements()?.plan_version,
      entitlements()?.subscription_state,
    ),
  );

  const commercialPlanModel = createMemo(() =>
    buildSelfHostedCommercialPlanModel({
      licensedEmail: entitlements()?.licensed_email,
      statusLabel: statusPresentation().label,
      tierLabel: formattedTier(),
      planTerms: formattedPlanTerms() || undefined,
      expires: displayedExpiry(),
      daysRemaining: displayedDaysRemaining() ?? 'Unknown',
      retailPlanDefinition: currentRetailPlanDefinition(),
    }),
  );
  const currentPlanSummary = createMemo(() => {
    const status = getSelfHostedCurrentPlanStatusPresentation(entitlements());
    const summary = getSelfHostedCurrentPlanPresentation({
      entitlements: entitlements(),
      displayableCapabilities: formattedFeatures(),
      patrolOperatorStatus: patrolOperatorStatus(),
    });
    return {
      ...summary,
      badgeClass: status.badgeClass,
      statusLabel: status.label,
    };
  });
  const planStatus = createMemo(() => getSelfHostedPlanStatusPresentation(entitlements()));
  // A free install sees what Pro adds and how to buy it whenever it opens the
  // plan page, not only when an upgrade prompt sent it here. Paid tiers get no
  // comparison cards, and nothing renders until the plan state has loaded.
  const planComparisonSummary = createMemo(() => {
    if (
      activeSection() !== 'plan' ||
      showRecoveryByDefault() ||
      purchaseActivationResult().trim().length > 0 ||
      !canOfferPurchase()
    ) {
      return { cards: [], action: null };
    }
    const version = updateStore.versionInfo();
    const comparison = getSelfHostedPlanComparisonPresentation({
      entitlements: entitlements(),
      docker:
        version?.deploymentType === 'docker' || (!version?.deploymentType && version?.isDocker),
    });
    const showActions =
      comparison.cards.length > 0 && purchaseActivationResult().trim().length === 0;
    return {
      ...comparison,
      action: showActions
        ? {
            label: SELF_HOSTED_PRO_BILLING_PRESENTATION.planComparisonActionLabel,
            destination: resolveSelfHostedPurchaseStartDestination(
              SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
            ),
          }
        : null,
    };
  });

  const handleActivate = async () => {
    if (activating() || clearing()) return;
    const trimmedKey = licenseKey().trim();
    if (!trimmedKey) {
      setRecoveryFeedback({ type: 'error', message: 'A license key is required' });
      return;
    }
    // Recovery feedback belongs to the current deliberate attempt, beside its
    // controls. Earlier failures must not outlive a successful retry in a toast
    // stack, or cover those controls on a phone.
    setRecoveryFeedback(null);
    setActivationSuccessSource(null);
    setActivating(true);
    try {
      const result = await LicenseAPI.activateLicense(trimmedKey);
      if (!result.success) {
        setRecoveryFeedback({
          type: 'error',
          message: result.message || 'Failed to activate license',
        });
        return;
      }
      setRecoveryFeedback({ type: 'success', message: result.message || 'License activated' });
      setPurchaseActivationResult('');
      refreshOnReturn = false;
      const confirmedTask = takePlanCheckoutTask('manual');
      if (confirmedTask) setTask(getPlanTask(confirmedTask));
      setActivationSuccessSource('manual');
      setLicenseKey('');
      await refreshPlanAccess();
    } catch (error) {
      setRecoveryFeedback({
        type: 'error',
        message: error instanceof Error ? error.message : 'Failed to activate license',
      });
    } finally {
      setActivating(false);
    }
  };

  const handleClear = async () => {
    if (activating() || clearing()) return;
    if (!confirm('Clear the current Pro license?')) {
      return;
    }
    setRecoveryFeedback(null);
    setClearing(true);
    try {
      const result = await LicenseAPI.clearLicense();
      takePlanCheckoutTask('manual');
      rememberPlanTask(null);
      setTask(undefined);
      setRecoveryFeedback({ type: 'success', message: result.message || 'License cleared' });
      setActivationSuccessSource(null);
      stopProRuntimeStatusPolling();
      setSwitchingProRuntime(false);
      setProRuntimeSwitchStatus(null);
      setProRuntimeSwitchError(null);
      setProRuntimeSwitch(null);
      setProRuntimeSwitchLoadError(null);
      await refreshPlanAccess();
    } catch (error) {
      setRecoveryFeedback({
        type: 'error',
        message: error instanceof Error ? error.message : 'Failed to clear license',
      });
    } finally {
      setClearing(false);
    }
  };

  const handleSwitchToProRuntime = async () => {
    const currentSwitch = proRuntimeSwitch();
    if (switchingProRuntime() || !currentSwitch?.available || !currentSwitch.installInPlace) {
      return;
    }
    stopProRuntimeStatusPolling();
    setSwitchingProRuntime(true);
    setProRuntimeSwitchError(null);
    setProRuntimeSwitchStatus({
      status: 'starting',
      progress: 5,
      message: 'Starting switch to Pulse Pro...',
      updatedAt: new Date().toISOString(),
    });

    try {
      await UpdatesAPI.applyProRuntimeSwitch();
    } catch (error) {
      setSwitchingProRuntime(false);
      setProRuntimeSwitchStatus(null);
      setProRuntimeSwitchError(
        error instanceof Error ? error.message : 'Could not start the switch to Pulse Pro',
      );
      return;
    }

    let polls = 0;
    let sawRestartPhase = false;
    let sawDisconnect = false;
    const maxPolls = 80;

    const pollOnce = async () => {
      polls += 1;
      if (polls > maxPolls) {
        stopProRuntimeStatusPolling();
        setSwitchingProRuntime(false);
        setProRuntimeSwitchError(
          'Pulse is still restarting or did not report completion in time. Refresh this page to check the active runtime.',
        );
        return;
      }

      if (sawRestartPhase) {
        try {
          await UpdatesAPI.getVersion();
          if (sawDisconnect || polls >= 4) {
            stopProRuntimeStatusPolling();
            await refreshPlanAccess();
            setSwitchingProRuntime(false);
            return;
          }
        } catch {
          sawDisconnect = true;
          setProRuntimeSwitchStatus({
            status: 'restarting',
            progress: 95,
            message: 'Pulse is restarting into Pulse Pro. Waiting for it to come back online...',
            updatedAt: new Date().toISOString(),
          });
          return;
        }
      }

      try {
        const status = await UpdatesAPI.getUpdateStatus();
        setProRuntimeSwitchStatus(status);
        const normalized = status.status.trim().toLowerCase();
        if (normalized === 'error') {
          stopProRuntimeStatusPolling();
          setSwitchingProRuntime(false);
          setProRuntimeSwitchError(
            status.error || status.message || 'Switching to Pulse Pro failed',
          );
          return;
        }
        if (normalized === 'restarting' || normalized === 'completed') {
          sawRestartPhase = true;
        }
      } catch {
        sawRestartPhase = true;
        sawDisconnect = true;
        setProRuntimeSwitchStatus({
          status: 'restarting',
          progress: 95,
          message: 'Pulse is restarting into Pulse Pro. Waiting for it to come back online...',
          updatedAt: new Date().toISOString(),
        });
      }
    };

    void pollOnce();
    proRuntimeStatusPollTimer = window.setInterval(() => {
      void pollOnce();
    }, 1500);
  };

  return {
    activeSection,
    activating,
    clearing,
    activationSuccessSummary,
    onCheckoutStart,
    planStatus,
    commercialMigrationNotice,
    commercialPlanModel,
    currentPlanSummary,
    planComparisonSummary,
    entitlements,
    formattedFeatures,
    grandfatheredPriceNotice,
    handleActivate,
    handleClear,
    handleSwitchToProRuntime,
    hasLicenseDetails,
    licenseKey,
    loadPanelData: refreshPlanAccess,
    loadProRuntimeSwitch,
    loading,
    looksLikeLegacyLicenseKey,
    planSelectionPrompt,
    proRuntimeSwitch,
    proRuntimeSwitchError,
    proRuntimeSwitchLoadError,
    proRuntimeSwitchLoading,
    proRuntimeSwitchStatus,
    purchaseActivationNotice,
    purchaseActivationAction,
    recoveryFeedback,
    setActiveSection,
    setLicenseKey,
    showRecoveryByDefault,
    // Keep the payment warning in view on arrival. Opening the recovery
    // link directly, including after a reload, focuses the key field.
    get focusRecoveryOnOpen() {
      return !isPlanRecovery(purchaseActivationResult());
    },
    statusPresentation,
    switchingProRuntime,
  };
}
