import { describe, expect, it } from 'vitest';

import {
  getSelfHostedPlanEntitlementSummary,
  getSelfHostedPlanDefinitionForBillingTier,
  SELF_HOSTED_COMMERCIAL_PRESENTATION,
  SELF_HOSTED_FEATURE_ROWS,
  SELF_HOSTED_PLAN_BY_TIER,
  SELF_HOSTED_PLAN_DEFINITIONS,
} from '../selfHostedPlans';
import {
  getSelfHostedFeaturesForRole,
  SELF_HOSTED_FEATURE_CATALOG,
} from '../selfHostedFeatureCatalog.generated';

const primaryPillarClaimLabels = (tier: 'relay' | 'pro') =>
  getSelfHostedFeaturesForRole(tier, 'primary_pillar').map((entry) => entry.comparisonName);

describe('selfHostedPlans', () => {
  it('keeps core monitoring aligned as an included self-hosted baseline', () => {
    expect(SELF_HOSTED_PLAN_DEFINITIONS.map((tier) => tier.name)).toEqual([
      'Community',
      'Relay',
      'Pro',
      'Business',
      'Cloud Companion',
    ]);

    const monitoringScopeRow = SELF_HOSTED_FEATURE_ROWS.find(
      (row) => row.key === 'core_monitoring_scope',
    );
    expect(monitoringScopeRow).toEqual({
      key: 'core_monitoring_scope',
      name: 'Core Monitoring',
      community: 'Included',
      relay: 'Included',
      pro: 'Included',
    });

    expect(SELF_HOSTED_FEATURE_ROWS).toEqual(
      expect.arrayContaining([
        {
          key: 'update_alerts',
          name: 'Update Alerts',
          community: true,
          relay: true,
          pro: true,
        },
        {
          key: 'relay',
          name: 'Pulse Relay (Mobile Connection)',
          community: false,
          relay: true,
          pro: true,
        },
      ]),
    );
    expect(SELF_HOSTED_FEATURE_ROWS.find((row) => row.key === 'kubernetes_ai')).toBeUndefined();
  });

  it('keeps shared self-hosted commercial copy in the common contract', () => {
    expect(SELF_HOSTED_COMMERCIAL_PRESENTATION).toEqual({
      pageTitle: 'Pricing',
      pageDescription: 'Self-hosted plans and included capabilities.',
      currentPlanLabel: 'Current Plan',
      includedLabel: 'Included',
      freeLabel: 'Free',
      buyRelayLabel: 'Buy Relay',
      upgradeToProLabel: 'Choose Pro',
      featureComparisonHeading: 'Feature Comparison',
      footerLinks: [
        {
          preface: 'Need managed hosting?',
          label: 'Request managed hosting',
          href: 'mailto:support@pulserelay.pro?subject=Pulse%20Managed%20Hosting',
        },
        {
          preface: 'Managing clients?',
          label: 'See MSP plans',
          href: 'mailto:hello@pulserelay.pro?subject=Pulse%20MSP%20Inquiry',
        },
      ],
    });
  });

  it('keeps Community copy free-first and Pro copy focused on operational extras', () => {
    expect(SELF_HOSTED_PLAN_BY_TIER.community.subline).toBe('Core monitoring included');
    expect(SELF_HOSTED_PLAN_BY_TIER.community.billingExtrasSummary).toBe(
      'Watch-only Patrol, alerts, and SSO',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.community.entitlementSummary).toContain(
      'Community is active on this instance.',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.community.comparisonSummary).toBe(
      'Community covers self-hosted monitoring and watch-only Patrol on this instance.',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.community.entitlementHighlights).toEqual([
      'Real-time monitoring',
      '90-day metric history',
      'Watch-only Patrol',
      'Update alerts',
    ]);
    expect(SELF_HOSTED_PLAN_BY_TIER.community.includedExtras).toEqual([]);
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.billingExtrasSummary).toBe(
      'Pulse Mobile pairing and push',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.entitlementSummary).toContain(
      'Pulse Mobile pairing and push notifications until 31 March 2027.',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.comparisonSummary).toBe(
      'Retired plan: Pulse Mobile pairing and push notifications until 31 March 2027.',
    );
    // Relay never gave remote web access; no plan copy may claim it.
    for (const plan of Object.values(SELF_HOSTED_PLAN_BY_TIER)) {
      expect(
        `${plan.entitlementSummary} ${plan.comparisonSummary} ${plan.highlights.join(' ')}`,
      ).not.toMatch(/remote web access/i);
    }
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.entitlementHighlights).toEqual([
      'Pulse Relay (Mobile Connection)',
      'Pulse Mobile Pairing',
      'Push Notifications',
    ]);
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.includedExtras).toEqual([]);
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.highlights).toContain(
      'Pulse Mobile pairing until 31 March 2027',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.highlights.join('\n')).not.toMatch(
      /yourlab\.pulserelay\.pro|custom\s+(?:url|subdomain|domain)/i,
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.billingExtrasSummary).toBe(
      'Patrol modes and team controls',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.entitlementSummary).toContain(
      'Patrol modes (Ask first, Safe auto-fix, Autopilot), RBAC, audit logging, reporting, agent profiles, and Pulse Mobile pairing until 31 March 2027.',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.comparisonSummary).toBe(
      'For larger setups and small teams: Patrol investigates and fixes what it finds, with agent configuration in one place, reporting, team access with audit logging, and support.',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.comparisonSummary).not.toContain('how much control');
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.entitlementHighlights).toEqual([
      'Patrol Investigates Issues and Explains the Root Cause',
      'Patrol Applies Safe Fixes and Verifies the Result',
    ]);
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.includedExtras).toEqual([
      'Role-Based Access Control (RBAC)',
      'Audit Logging',
      'PDF/CSV Reporting',
      'Centralized Agent Profiles',
      'External Probes',
    ]);
    expect(SELF_HOSTED_PLAN_BY_TIER.community.highlights).toEqual(
      expect.arrayContaining(['Real-time monitoring', 'Watch-only Patrol']),
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.community.highlights).not.toContain(
      'Hosted Patrol quickstart with activated entitlement: 25 runs, no API key',
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.highlights.join('\n')).not.toMatch(/metric history/i);
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.highlights.join('\n')).not.toMatch(/metric history/i);
    expect(SELF_HOSTED_PLAN_BY_TIER.community.highlights).toContain('90-day metric history');
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.highlights.join('\n')).not.toMatch(
      /unlimited.*self-hosted.*monitoring/i,
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.community.highlights).not.toContain(
      'Patrol quickstart: 25 runs, no API key',
    );
  });

  it('derives paid self-hosted feature claims from the generated catalog', () => {
    expect(SELF_HOSTED_PLAN_BY_TIER.community.entitlementSummary).toBe(
      getSelfHostedPlanEntitlementSummary('community'),
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.relay.entitlementSummary).toBe(
      getSelfHostedPlanEntitlementSummary('relay'),
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.entitlementSummary).toBe(
      getSelfHostedPlanEntitlementSummary('pro'),
    );
    expect(getSelfHostedPlanEntitlementSummary('pro', 'Legacy Pulse Pro+')).toBe(
      'Legacy Pulse Pro+ is active on this instance. It includes Patrol modes (Ask first, Safe auto-fix, Autopilot), RBAC, audit logging, reporting, agent profiles, and Pulse Mobile pairing until 31 March 2027.',
    );

    expect(SELF_HOSTED_PLAN_BY_TIER.relay.entitlementHighlights).toEqual(
      primaryPillarClaimLabels('relay'),
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.entitlementHighlights).toEqual(
      primaryPillarClaimLabels('pro'),
    );
    expect(SELF_HOSTED_PLAN_BY_TIER.pro.includedExtras).toEqual(
      getSelfHostedFeaturesForRole('pro', 'included_extra').map((entry) => entry.displayName),
    );

    const displayablePaidFeatures = SELF_HOSTED_FEATURE_CATALOG.filter(
      (entry) =>
        entry.displayableInSelfHostedPlan &&
        !entry.includedIn.community &&
        (entry.includedIn.relay || entry.includedIn.pro),
    ).map((entry) => entry.key);
    expect(displayablePaidFeatures).toEqual([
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
    expect(
      SELF_HOSTED_PLAN_DEFINITIONS.map((plan) => ({
        tier: plan.tier,
        extras: plan.billingExtrasSummary,
      })),
    ).toEqual([
      { tier: 'community', extras: 'Watch-only Patrol, alerts, and SSO' },
      { tier: 'relay', extras: 'Pulse Mobile pairing and push' },
      { tier: 'pro', extras: 'Patrol modes and team controls' },
      { tier: 'business', extras: 'Unlimited seats, custom branding, and team controls' },
      { tier: 'companion', extras: 'Off-site outage watchdog and HTTPS remote access' },
    ]);
    // Metric history is free on every plan, so it is not a comparison row.
    expect(SELF_HOSTED_FEATURE_ROWS.find((row) => row.key === 'history')).toBeUndefined();

    const paidClaimText = [
      SELF_HOSTED_COMMERCIAL_PRESENTATION.pageDescription,
      SELF_HOSTED_PLAN_BY_TIER.relay.entitlementSummary,
      SELF_HOSTED_PLAN_BY_TIER.relay.comparisonSummary,
      ...SELF_HOSTED_PLAN_BY_TIER.relay.entitlementHighlights,
      ...SELF_HOSTED_PLAN_BY_TIER.relay.highlights,
      SELF_HOSTED_PLAN_BY_TIER.pro.entitlementSummary,
      SELF_HOSTED_PLAN_BY_TIER.pro.comparisonSummary,
      ...SELF_HOSTED_PLAN_BY_TIER.pro.entitlementHighlights,
      ...SELF_HOSTED_PLAN_BY_TIER.pro.includedExtras,
      ...SELF_HOSTED_PLAN_BY_TIER.pro.highlights,
    ].join('\n');

    for (const hiddenEntry of SELF_HOSTED_FEATURE_CATALOG.filter(
      (entry) => !entry.displayableInSelfHostedPlan,
    )) {
      expect(paidClaimText).not.toContain(hiddenEntry.displayName);
      expect(paidClaimText).not.toContain(hiddenEntry.comparisonName);
    }
    expect(paidClaimText).not.toMatch(
      /unlimited|monitoring capacity|guest capacity|hosted quickstart|trial/i,
    );
    expect(paidClaimText).not.toMatch(
      /yourlab\.pulserelay\.pro|custom\s+(?:url|subdomain|domain)/i,
    );
  });

  it('maps current billing tiers back to the shared self-hosted plan definitions', () => {
    expect(getSelfHostedPlanDefinitionForBillingTier('free')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.community,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('community')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.community,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('companion')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.companion,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('companion_trial')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.companion,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('relay')).toBe(SELF_HOSTED_PLAN_BY_TIER.relay);
    expect(getSelfHostedPlanDefinitionForBillingTier('pro')).toBe(SELF_HOSTED_PLAN_BY_TIER.pro);
    expect(getSelfHostedPlanDefinitionForBillingTier('pro_annual')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.pro,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('pro_plus')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.pro,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('lifetime')).toBe(
      SELF_HOSTED_PLAN_BY_TIER.pro,
    );
    expect(getSelfHostedPlanDefinitionForBillingTier('enterprise')).toBeNull();
  });
});
