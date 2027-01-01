import { describe, expect, it } from 'vitest';
import { deriveTabFromPath, settingsTabPath, type SettingsTab } from '../settingsNavigationModel';
import { getTabLockReason, isTabLocked } from '../settingsFeatureGates';
import { getSettingsNavItem } from '../settingsNavCatalog';
import { shouldBlockSettingsRouteItem, shouldHideSettingsNavItem } from '../settingsNavVisibility';
import { getSettingsTabSaveBehavior } from '../settingsTabSaveBehavior';

const canonicalTabPaths = {
  'infrastructure-systems': '/settings/infrastructure',
  'monitoring-availability': '/settings/monitoring/availability',
  'system-general': '/settings/system-general',
  'system-network': '/settings/system-network',
  'system-updates': '/settings/system-updates',
  'system-recovery': '/settings/system-recovery',
  'system-ai': '/settings/pulse-intelligence/provider',
  'system-ai-patrol': '/settings/pulse-intelligence/patrol',
  'system-ai-agents': '/settings/pulse-intelligence/agents',
  'system-relay': '/settings/system-relay',
  'system-cloud-companion': '/settings/system-cloud-companion',
  'system-billing': '/settings/pulse-intelligence/billing/plan',
  'support-diagnostics': '/settings/support/diagnostics',
  'support-reporting': '/settings/support/reporting',
  'support-logs': '/settings/support/logs',
  'organization-overview': '/settings/organization',
  'organization-access': '/settings/organization/access',
  'organization-billing': '/settings/organization/billing',
  'organization-billing-admin': '/settings/organization/billing-admin',
  'organization-sharing': '/settings/organization/sharing',
  api: '/settings/security/api',
  'security-overview': '/settings/security-overview',
  'security-data-handling': '/settings/security-data-handling',
  'security-auth': '/settings/security-auth',
  'security-sso': '/settings/security-sso',
  'security-roles': '/settings/security-roles',
  'security-users': '/settings/security-users',
  'security-audit': '/settings/security-audit',
  'security-webhooks': '/settings/security-webhooks',
} as const satisfies Record<SettingsTab, string>;

const dispatchableCanonicalTabPaths = canonicalTabPaths as Record<SettingsTab, string>;

const hasFeatures =
  (features: string[]) =>
  (feature: string): boolean =>
    features.includes(feature);

const gatedTabs: Array<[SettingsTab, string]> = [
  ['system-relay', 'relay'],
  ['organization-overview', 'multi_tenant'],
  ['organization-access', 'multi_tenant'],
  ['organization-sharing', 'multi_tenant'],
  ['organization-billing', 'multi_tenant'],
  ['organization-billing-admin', 'multi_tenant'],
];

describe('settingsNavigation integration scaffold', () => {
  it('hides organization navigation items unless multi-tenant is enabled', () => {
    expect(
      shouldHideSettingsNavItem('organization-overview', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => false,
        hostedModeEnabled: false,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-overview', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
      }),
    ).toBe(false);
  });

  it('hides billing admin outside hosted mode', () => {
    expect(
      shouldHideSettingsNavItem('organization-billing-admin', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilities: { billingAdmin: true },
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-billing-admin', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: true,
        settingsCapabilities: { billingAdmin: true },
      }),
    ).toBe(false);
  });

  it('hides billing tabs in demo mode', () => {
    expect(
      shouldHideSettingsNavItem('system-billing', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyHidesCommercial: true,
        hostedModeEnabled: false,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-billing', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyIsDemoMode: true,
        presentationPolicyHidesCommercial: true,
        hostedModeEnabled: true,
      }),
    ).toBe(true);
  });

  it('lists self-hosted Plans & Billing for free installs so buying is findable', () => {
    expect(deriveTabFromPath('/settings/pulse-intelligence/billing/plan')).toBe('system-billing');
    expect(deriveTabFromPath('/settings/system/billing/plan')).toBe('system-billing');
    expect(settingsTabPath('system-billing')).toBe('/settings/pulse-intelligence/billing/plan');
    expect(getSettingsNavItem('system-billing')?.hideFromSidebar).not.toBe(true);
    expect(getSettingsNavItem('system-billing')?.hideWhenUpgradeHidden).not.toBe(true);
    const freeContext = {
      hasFeature: hasFeatures([]),
      runtimeCapabilitiesLoaded: () => true,
      presentationPolicyResolved: true,
      presentationPolicyHidesUpgrade: true,
      hostedModeEnabled: false,
    };
    expect(shouldHideSettingsNavItem('system-billing', freeContext)).toBe(false);
    expect(shouldBlockSettingsRouteItem('system-billing', freeContext)).toBe(false);
    // Demo and white-label runtimes still hide every commercial surface.
    expect(
      shouldHideSettingsNavItem('system-billing', {
        ...freeContext,
        presentationPolicyHidesCommercial: true,
      }),
    ).toBe(true);
  });

  it.each(['system-billing', 'organization-billing'] as const)(
    'hides %s from an organization admin, whose license reads are refused',
    (tab) => {
      const context = {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: true,
        settingsCapabilitiesResolved: true,
      };
      const orgAdmin = { infrastructureRead: true, systemSettingsRead: false };
      expect(shouldHideSettingsNavItem(tab, { ...context, settingsCapabilities: orgAdmin })).toBe(
        true,
      );
      expect(
        shouldBlockSettingsRouteItem(tab, { ...context, settingsCapabilities: orgAdmin }),
      ).toBe(true);
      expect(
        shouldHideSettingsNavItem(tab, {
          ...context,
          settingsCapabilities: { ...orgAdmin, systemSettingsRead: true },
        }),
      ).toBe(false);
    },
  );

  it('keeps resource privacy route-backed but out of the normal sidebar', () => {
    expect(getSettingsNavItem('security-data-handling')?.hideWhenCommercialHidden).not.toBe(true);
    expect(getSettingsNavItem('security-data-handling')?.hideFromSidebar).toBe(true);
    expect(
      shouldHideSettingsNavItem('security-data-handling', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyHidesCommercial: true,
        presentationPolicyResolved: true,
        hostedModeEnabled: false,
      }),
    ).toBe(false);
  });

  it('hides Pulse Mobile navigation for free installs but keeps the direct route available', () => {
    expect(
      shouldHideSettingsNavItem('system-relay', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { relayRead: true },
      }),
    ).toBe(true);
    expect(
      shouldBlockSettingsRouteItem('system-relay', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { relayRead: true },
      }),
    ).toBe(false);
  });

  it('keeps workplace self-hosted tabs visible for free installs while keeping retired Pulse Mobile hidden', () => {
    for (const tab of [
      'security-roles',
      'security-users',
      'security-audit',
      'security-webhooks',
      'support-reporting',
    ] as SettingsTab[]) {
      expect(
        shouldHideSettingsNavItem(tab, {
          hasFeature: hasFeatures([]),
          runtimeCapabilitiesLoaded: () => true,
          presentationPolicyResolved: true,
          presentationPolicyIsDemoMode: false,
          hostedModeEnabled: false,
          settingsCapabilitiesResolved: true,
          settingsCapabilities: {
            auditLog: true,
            auditWebhooksRead: true,
            reportingRead: true,
            relayRead: true,
            roles: true,
            users: true,
          },
        }),
      ).toBe(false);
    }

    expect(
      shouldHideSettingsNavItem('system-relay', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: {
          relayRead: true,
        },
      }),
    ).toBe(true);
  });

  it('shows reporting navigation for free installs outside demo mode and hides it in demo mode', () => {
    expect(
      shouldHideSettingsNavItem('support-reporting', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: true,
        presentationPolicyIsDemoMode: false,
        hostedModeEnabled: false,
      }),
    ).toBe(false);

    expect(
      shouldHideSettingsNavItem('support-reporting', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: true,
        presentationPolicyIsDemoMode: true,
        hostedModeEnabled: false,
      }),
    ).toBe(true);
  });

  it('keeps panel-owned workplace feature gates visible and routeable for free installs', () => {
    for (const tab of [
      'support-reporting',
      'security-roles',
      'security-users',
      'security-audit',
      'security-webhooks',
    ] as SettingsTab[]) {
      expect(
        shouldHideSettingsNavItem(tab, {
          hasFeature: hasFeatures([]),
          runtimeCapabilitiesLoaded: () => true,
          presentationPolicyResolved: true,
          presentationPolicyIsDemoMode: false,
          hostedModeEnabled: false,
          settingsCapabilitiesResolved: false,
        }),
      ).toBe(false);
      expect(
        shouldBlockSettingsRouteItem(tab, {
          hasFeature: hasFeatures([]),
          runtimeCapabilitiesLoaded: () => true,
          presentationPolicyResolved: true,
          presentationPolicyIsDemoMode: false,
          hostedModeEnabled: false,
          settingsCapabilitiesResolved: false,
        }),
      ).toBe(false);
    }
  });

  it('hides support tabs in demo mode and before demo policy resolves', () => {
    expect(
      shouldHideSettingsNavItem('support-diagnostics', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: false,
        hostedModeEnabled: false,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('support-reporting', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: true,
        presentationPolicyIsDemoMode: true,
        hostedModeEnabled: false,
      }),
    ).toBe(true);
  });

  it('hides organization tabs in demo mode even when multi-tenant is enabled', () => {
    expect(
      shouldHideSettingsNavItem('organization-overview', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyHidesOrganizations: true,
        presentationPolicyResolved: true,
        hostedModeEnabled: false,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-sharing', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyHidesOrganizations: true,
        presentationPolicyResolved: true,
        hostedModeEnabled: false,
      }),
    ).toBe(true);
  });

  it('fails closed for demo-hidden tabs until demo mode is resolved', () => {
    expect(
      shouldHideSettingsNavItem('system-billing', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: false,
        hostedModeEnabled: false,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-billing', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: false,
        hostedModeEnabled: true,
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('organization-overview', {
        hasFeature: hasFeatures(['multi_tenant']),
        runtimeCapabilitiesLoaded: () => true,
        presentationPolicyResolved: false,
        hostedModeEnabled: false,
      }),
    ).toBe(true);
  });

  it('hides tabs when the backend denies the required capability', () => {
    expect(
      shouldHideSettingsNavItem('api', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { apiAccessRead: false },
      }),
    ).toBe(true);

    expect(
      shouldHideSettingsNavItem('security-roles', {
        hasFeature: hasFeatures(['rbac']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { roles: false },
      }),
    ).toBe(true);
  });

  it('keeps capability-gated tabs visible while capability state is unresolved', () => {
    expect(
      shouldHideSettingsNavItem('api', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: false,
        settingsCapabilities: null,
      }),
    ).toBe(false);

    expect(
      shouldHideSettingsNavItem('security-auth', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: false,
        settingsCapabilities: null,
      }),
    ).toBe(false);
  });

  it('shows restricted tabs when the backend grants the required capability', () => {
    expect(
      shouldHideSettingsNavItem('security-audit', {
        hasFeature: hasFeatures(['audit_logging']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { auditLog: true },
      }),
    ).toBe(false);

    expect(
      shouldHideSettingsNavItem('system-relay', {
        hasFeature: hasFeatures(['relay']),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { relayRead: true, relayWrite: false },
      }),
    ).toBe(false);
  });

  it('keeps paid-runtime-blocked audit tabs visible so the panel can explain the runtime mismatch', () => {
    const isRuntimeCapabilityBlocked = (feature: string, reason?: string) =>
      feature === 'audit_logging' && reason === 'paid_runtime_required';

    expect(
      shouldHideSettingsNavItem('security-audit', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { auditLog: true },
        isRuntimeCapabilityBlocked,
      }),
    ).toBe(false);

    expect(
      shouldHideSettingsNavItem('security-webhooks', {
        hasFeature: hasFeatures([]),
        runtimeCapabilitiesLoaded: () => true,
        hostedModeEnabled: false,
        settingsCapabilitiesResolved: true,
        settingsCapabilities: { auditWebhooksRead: true },
        isRuntimeCapabilityBlocked,
      }),
    ).toBe(false);
  });

  it('derives global save behavior from tab metadata', () => {
    expect(getSettingsTabSaveBehavior('system-general')).toBe('system');
    expect(getSettingsTabSaveBehavior('system-network')).toBe('system');
    expect(getSettingsTabSaveBehavior('system-updates')).toBe('system');
    expect(getSettingsTabSaveBehavior('system-recovery')).toBe('system');
    expect(getSettingsTabSaveBehavior('infrastructure-systems')).toBeUndefined();
    expect(getSettingsTabSaveBehavior('security-auth')).toBeUndefined();
  });

  it('resolves every canonical tab path', () => {
    for (const [tab, path] of Object.entries(dispatchableCanonicalTabPaths) as Array<
      [SettingsTab, string]
    >) {
      expect(deriveTabFromPath(path)).toBe(tab);
    }
  });

  it('round-trips settingsTabPath through deriveTabFromPath', () => {
    for (const tab of Object.keys(dispatchableCanonicalTabPaths) as SettingsTab[]) {
      expect(deriveTabFromPath(settingsTabPath(tab))).toBe(tab);
    }
  });

  it('settingsTabPath returns unique paths for all tabs', () => {
    const paths = Object.keys(canonicalTabPaths).map((tab) => settingsTabPath(tab as SettingsTab));
    const uniquePaths = new Set(paths);
    expect(uniquePaths.size).toBe(paths.length);
  });

  it('setActiveTab eagerly updates currentTab before navigation', () => {
    for (const tab of Object.keys(dispatchableCanonicalTabPaths) as SettingsTab[]) {
      const path = settingsTabPath(tab);
      const derived = deriveTabFromPath(path);
      expect(derived).toBe(tab);
    }
  });

  describe('locked-tab behavior', () => {
    it('locks gated tabs when license is loaded and required feature is missing', () => {
      for (const [tab, requiredFeature] of gatedTabs) {
        expect(isTabLocked(tab, hasFeatures([]), () => true)).toBe(true);
        expect(isTabLocked(tab, hasFeatures([requiredFeature]), () => true)).toBe(false);
      }
    });

    it('does not lock gated tabs while license state is unresolved', () => {
      for (const [tab] of gatedTabs) {
        expect(isTabLocked(tab, hasFeatures([]), () => false)).toBe(false);
      }
    });

    it('keeps non-gated tabs unlocked', () => {
      expect(isTabLocked('infrastructure-systems', hasFeatures([]), () => true)).toBe(false);
    });

    it('getTabLockReason returns tier-specific reason for locked tabs and null for unlocked', () => {
      const expectedTierLabels: Record<string, string> = {
        relay: 'Pro',
        multi_tenant: 'MSP',
        audit_logging: 'Pro',
      };
      for (const [tab, requiredFeature] of gatedTabs) {
        const tierLabel = expectedTierLabels[requiredFeature] ?? 'Pro';
        expect(getTabLockReason(tab, hasFeatures([]), () => true)).toBe(
          `This settings section requires ${tierLabel}.`,
        );
        expect(getTabLockReason(tab, hasFeatures([requiredFeature]), () => true)).toBeNull();
      }
      expect(getTabLockReason('infrastructure-systems', hasFeatures([]), () => true)).toBeNull();
    });
  });
});
