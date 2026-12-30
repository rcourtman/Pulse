import { describe, expect, it, vi } from 'vitest';
import { SESSION_STORAGE_KEYS, STORAGE_KEYS } from '@/utils/localStorage';
import { SELF_HOSTED_FEATURE_CATALOG } from '@/utils/selfHostedFeatureCatalog.generated';
import {
  getManagedHostingRequestUrl,
  rememberPlanTask,
  beginPlanCheckout,
  shouldOpenPlanKeyEntry,
  takePlanCheckoutTask,
  readPlanTask,
  getSelfHostedPurchaseStartUrl,
  getSelfHostedBillingHref,
  getSelfHostedBillingPlanDetail,
  getSelfHostedBillingPlanIntent,
  getSelfHostedBillingPurchaseArrival,
  getSelfHostedBillingUsageDetail,
  getPricingRouteDestination,
  getPublicPricingUrl,
  getUpgradeFallbackDestination,
  getInProductPricingDestination,
  isExternalPricingDestination,
  isRetiredPricingFeature,
  isSelfHostedPurchaseStartDestination,
  LEGACY_SELF_HOSTED_PRO_BILLING_ROUTE,
  resolveCanonicalSelfHostedBillingHref,
  resolveSelfHostedBillingSection,
  resolveSelfHostedPurchaseStartDestination,
  SELF_HOSTED_PRO_BILLING_COUNTING_RULES_DETAIL,
  SELF_HOSTED_PRO_BILLING_PLAN_HREF,
  SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF,
  SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
  SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE,
  SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
  SELF_HOSTED_PRO_BILLING_USAGE_HREF,
  SELF_HOSTED_PURCHASE_START_PATH,
} from '@/utils/pricingHandoff';

describe('pricingHandoff', () => {
  it('keeps an allowlisted task in this tab and sends no task information to checkout', () => {
    const key = SESSION_STORAGE_KEYS.SELF_HOSTED_PLAN_TASK;
    try {
      rememberPlanTask('roles');
      expect(sessionStorage.getItem(key)).toBe('roles');
      expect(localStorage.getItem(key)).toBeNull();
      expect(readPlanTask()).toBe('roles');
      expect(getSelfHostedPurchaseStartUrl('self_hosted_plan')).toBe(
        '/auth/license-purchase-start?feature=self_hosted_plan',
      );
      for (const invalid of [
        'https://example.invalid',
        '//example.invalid',
        '/settings/security-roles',
        'constructor',
      ]) {
        sessionStorage.setItem(key, invalid);
        expect(readPlanTask()).toBeUndefined();
      }
    } finally {
      rememberPlanTask(null);
    }
    expect(sessionStorage.getItem(key)).toBeNull();
  });

  it('carries only a live checkout task across a detached return, once', () => {
    const key = STORAGE_KEYS.PENDING_PLAN_CHECKOUT;
    try {
      rememberPlanTask('webhooks');
      beginPlanCheckout();
      expect(Object.keys(JSON.parse(localStorage.getItem(key)!)).sort()).toEqual(['task', 'until']);
      // The detached tab has a different sessionStorage area.
      rememberPlanTask(null);
      expect(takePlanCheckoutTask(null)).toBeUndefined();
      expect(takePlanCheckoutTask('activated')).toBe('webhooks');
      expect(readPlanTask()).toBe('webhooks');
      expect(localStorage.getItem(key)).toBeNull();
      rememberPlanTask(null);
      expect(takePlanCheckoutTask('activated')).toBeUndefined();
      for (const pending of [
        { task: 'users', until: Date.now() - 1 },
        { task: 'users', until: Date.now() + 24 * 3600_000 },
        { task: 'https://example.invalid', until: Date.now() + 600_000 },
      ]) {
        localStorage.setItem(key, JSON.stringify(pending));
        expect(takePlanCheckoutTask('activated')).toBeUndefined();
        expect(localStorage.getItem(key)).toBeNull();
      }
    } finally {
      localStorage.removeItem(key);
      rememberPlanTask(null);
    }
  });

  it('still opens Plans when browser storage is unavailable', () => {
    vi.stubGlobal('sessionStorage', undefined);
    vi.stubGlobal('localStorage', undefined);
    try {
      expect(() => rememberPlanTask('audit')).not.toThrow();
      expect(() => beginPlanCheckout()).not.toThrow();
      expect(takePlanCheckoutTask('activated')).toBeUndefined();
      expect(readPlanTask()).toBeUndefined();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('leaves a pending checkout intact when an unrelated arrival is opened', () => {
    const key = STORAGE_KEYS.PENDING_PLAN_CHECKOUT;
    try {
      rememberPlanTask('roles');
      beginPlanCheckout();
      const pending = localStorage.getItem(key);
      rememberPlanTask(null);
      const result = getSelfHostedBillingPurchaseArrival('?purchase=failed%20again&extra=ignored');
      expect(result).toBeNull();
      expect(takePlanCheckoutTask(result)).toBeUndefined();
      expect(localStorage.getItem(key)).toBe(pending);
      expect(shouldOpenPlanKeyEntry(pending)).toBe(false);
    } finally {
      localStorage.removeItem(key);
      rememberPlanTask(null);
    }
  });

  it.each(['expired', 'failed'] as const)(
    'requests key entry without saving the %s result or extending checkout',
    (arrival) => {
      const key = STORAGE_KEYS.PENDING_PLAN_CHECKOUT;
      try {
        rememberPlanTask('users');
        beginPlanCheckout();
        const { until } = JSON.parse(localStorage.getItem(key)!);
        rememberPlanTask(null);
        const result = getSelfHostedBillingPurchaseArrival(
          `?purchase=%20${arrival}%20&extra=ignored`,
        );
        expect(takePlanCheckoutTask(result)).toBe('users');
        const raw = localStorage.getItem(key)!;
        expect(JSON.parse(raw)).toEqual({ task: 'users', until, showKeyEntry: true });
        expect(shouldOpenPlanKeyEntry(raw)).toBe(true);
        expect(takePlanCheckoutTask('manual')).toBe('users');
        expect(localStorage.getItem(key)).toBeNull();
      } finally {
        localStorage.removeItem(key);
        rememberPlanTask(null);
      }
    },
  );

  it('opens key entry only for an explicit instruction from the other tab', () => {
    expect(shouldOpenPlanKeyEntry(null)).toBe(false);
    expect(shouldOpenPlanKeyEntry('invalid')).toBe(false);
    expect(shouldOpenPlanKeyEntry(JSON.stringify({ showKeyEntry: 'true' }))).toBe(false);
    expect(shouldOpenPlanKeyEntry(JSON.stringify({ recovery: 'failed' }))).toBe(false);
  });

  it('does not keep a special in-product monitored-system pricing route', () => {
    expect(getUpgradeFallbackDestination('max_monitored_systems')).toBe(
      getSelfHostedPurchaseStartUrl('max_monitored_systems'),
    );
  });

  it('routes cloud pricing links to request-assisted hosting instead of an in-product trial page', () => {
    expect(getUpgradeFallbackDestination('cloud')).toBe(getManagedHostingRequestUrl());
    expect(getInProductPricingDestination('cloud')).toBeUndefined();
  });

  it('routes paid self-hosted feature upgrades to the in-product billing plan page', () => {
    expect(getUpgradeFallbackDestination('relay')).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
    expect(getUpgradeFallbackDestination('mobile_app')).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
    expect(getUpgradeFallbackDestination('push_notifications')).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_HREF,
    );
    expect(getUpgradeFallbackDestination('ai_alerts')).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
    expect(getUpgradeFallbackDestination('ai_autofix')).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF,
    );
    expect(getUpgradeFallbackDestination('rbac')).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
    expect(getUpgradeFallbackDestination('advanced_reporting')).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_HREF,
    );
    expect(getUpgradeFallbackDestination('white_label')).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
  });

  it('keeps all displayable paid self-hosted catalog features on the owned Plans surface', () => {
    const paidCatalogFeatureKeys = SELF_HOSTED_FEATURE_CATALOG.filter(
      (entry) =>
        entry.displayableInSelfHostedPlan &&
        !entry.includedIn.community &&
        (entry.includedIn.relay || entry.includedIn.pro),
    ).map((entry) => entry.key);

    expect(paidCatalogFeatureKeys).toEqual([
      'relay',
      'mobile_app',
      'push_notifications',
      'ai_alerts',
      'ai_autofix',
      'rbac',
      'audit_logging',
      'advanced_reporting',
      'agent_profiles',
      'external_probe',
    ]);
    for (const key of paidCatalogFeatureKeys) {
      expect(getUpgradeFallbackDestination(key)).toBe(
        key === 'ai_autofix'
          ? SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF
          : SELF_HOSTED_PRO_BILLING_PLAN_HREF,
      );
    }
  });

  it('keeps retired trial-expired out of upgrade fallbacks while preserving neutral legacy arrival', () => {
    expect(getPricingRouteDestination('?feature=trial_expired')).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_HREF,
    );
    expect(getInProductPricingDestination('trial_expired')).toBeUndefined();
    expect(getUpgradeFallbackDestination('trial_expired')).toBeUndefined();
    expect(isRetiredPricingFeature('trial_expired')).toBe(true);
    expect(
      isSelfHostedPurchaseStartDestination(getPricingRouteDestination('?feature=trial_expired')),
    ).toBe(false);
  });

  it('routes unknown feature upgrades to Pulse Account purchase start', () => {
    expect(getUpgradeFallbackDestination('unknown_pro_feature')).toBe(
      getSelfHostedPurchaseStartUrl('unknown_pro_feature'),
    );
  });

  it('returns the canonical public pricing URL when no feature is provided', () => {
    expect(getPublicPricingUrl()).toBe(
      'https://pulserelay.pro/pricing?utm_source=pulse&utm_medium=app&utm_campaign=upgrade',
    );
  });

  it('preserves extra query parameters when handing off the legacy pricing route', () => {
    expect(getPricingRouteDestination('?feature=ai_autofix')).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF,
    );
    expect(
      getPricingRouteDestination('?feature=unknown_pro_feature&utm_content=legacy-bookmark'),
    ).toBe(
      getSelfHostedPurchaseStartUrl(
        'unknown_pro_feature',
        new URLSearchParams('feature=unknown_pro_feature&utm_content=legacy-bookmark'),
      ),
    );
  });

  it('treats legacy monitored-system pricing links as external purchase-start compatibility', () => {
    expect(getPricingRouteDestination('?feature=max_monitored_systems')).toBe(
      getSelfHostedPurchaseStartUrl('max_monitored_systems'),
    );
  });

  it('resolves canonical billing hrefs for owned plan and usage states', () => {
    expect(
      getSelfHostedBillingHref('usage', {
        detail: SELF_HOSTED_PRO_BILLING_COUNTING_RULES_DETAIL,
      }),
    ).toBe('/settings/pulse-intelligence/billing/usage?details=counting-rules');
    expect(
      getSelfHostedBillingHref('plan', {
        intent: SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
        purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
      }),
    ).toBe(
      `${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF}&purchase=${SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED}`,
    );
    expect(
      getSelfHostedBillingHref('plan', {
        intent: SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
        detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      }),
    ).toBe(`${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_HREF}&details=recovery`);
  });

  it('canonicalizes legacy self-hosted billing aliases to route-owned states', () => {
    expect(
      resolveCanonicalSelfHostedBillingHref(
        LEGACY_SELF_HOSTED_PRO_BILLING_ROUTE,
        '',
        '#pulse-pro-usage',
      ),
    ).toBe(SELF_HOSTED_PRO_BILLING_USAGE_HREF);
    expect(
      resolveCanonicalSelfHostedBillingHref(
        LEGACY_SELF_HOSTED_PRO_BILLING_ROUTE,
        '',
        '#pulse-pro-recovery',
      ),
    ).toBe('/settings/pulse-intelligence/billing/plan?details=recovery');
    expect(resolveCanonicalSelfHostedBillingHref(LEGACY_SELF_HOSTED_PRO_BILLING_ROUTE)).toBe(
      SELF_HOSTED_PRO_BILLING_PLAN_HREF,
    );
    expect(
      resolveCanonicalSelfHostedBillingHref(
        SELF_HOSTED_PRO_BILLING_PLAN_HREF,
        '?intent=max_monitored_systems',
      ),
    ).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
    expect(
      resolveCanonicalSelfHostedBillingHref(`${LEGACY_SELF_HOSTED_PRO_BILLING_ROUTE}/history`),
    ).toBe(SELF_HOSTED_PRO_BILLING_PLAN_HREF);
  });

  it('derives billing focus and arrival intent from canonical routes', () => {
    expect(resolveSelfHostedBillingSection(SELF_HOSTED_PRO_BILLING_USAGE_HREF)).toBe('usage');
    expect(resolveSelfHostedBillingSection(SELF_HOSTED_PRO_BILLING_PLAN_HREF)).toBe('plan');
    expect(
      getSelfHostedBillingUsageDetail('?details=' + SELF_HOSTED_PRO_BILLING_COUNTING_RULES_DETAIL),
    ).toBe(SELF_HOSTED_PRO_BILLING_COUNTING_RULES_DETAIL);
    expect(
      getSelfHostedBillingPlanIntent('?intent=' + SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT),
    ).toBe(SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT);
    expect(
      resolveSelfHostedBillingSection(
        SELF_HOSTED_PRO_BILLING_PLAN_HREF,
        '?intent=max_monitored_systems',
      ),
    ).toBe('plan');
    expect(getSelfHostedBillingPlanIntent('?intent=max_monitored_systems')).toBeNull();
    expect(
      getSelfHostedBillingPlanDetail('?details=' + SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL),
    ).toBe(SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL);
    expect(
      getSelfHostedBillingPurchaseArrival(
        '?purchase=' + SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
      ),
    ).toBe(SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED);
    expect(
      getSelfHostedBillingPurchaseArrival(
        '?purchase=' + SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE,
      ),
    ).toBe(SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE);
  });

  it('opens the purchase start in a new tab that keeps its opener', () => {
    expect(resolveSelfHostedPurchaseStartDestination('relay')).toEqual({
      href: getSelfHostedPurchaseStartUrl('relay'),
      external: false,
      hardNavigation: true,
      newTab: true,
      preserveOpener: true,
    });
  });

  it('detects external pricing destinations', () => {
    expect(isExternalPricingDestination(getPublicPricingUrl('relay'))).toBe(true);
    expect(isExternalPricingDestination(getSelfHostedPurchaseStartUrl('relay'))).toBe(false);
    expect(isExternalPricingDestination(getManagedHostingRequestUrl())).toBe(true);
  });

  it('detects the internal self-hosted purchase start destination', () => {
    expect(isSelfHostedPurchaseStartDestination(getSelfHostedPurchaseStartUrl('relay'))).toBe(true);
    expect(isSelfHostedPurchaseStartDestination(SELF_HOSTED_PURCHASE_START_PATH)).toBe(true);
    expect(isSelfHostedPurchaseStartDestination(getPublicPricingUrl('relay'))).toBe(false);
  });
});
