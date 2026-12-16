import {
  SELF_HOSTED_FEATURE_CATALOG,
  getSelfHostedFeaturesForRole,
} from './selfHostedFeatureCatalog.generated';

type SelfHostedTierKey = 'community' | 'companion' | 'relay' | 'pro' | 'business';

export interface SelfHostedPlanDefinition {
  tier: SelfHostedTierKey;
  name: string;
  price: string;
  subline: string;
  billingExtrasSummary: string;
  entitlementSummary: string;
  entitlementHighlights: readonly string[];
  includedExtras: readonly string[];
  comparisonSummary: string;
  highlights: readonly string[];
  // Short line under the plan name on the in-app comparison card.
  comparisonTagline?: string;
  // Feature groups for the in-app comparison card; falls back to highlights.
  comparisonGroups?: readonly SelfHostedPlanComparisonGroup[];
}

interface SelfHostedPlanComparisonGroup {
  title: string;
  items: readonly string[];
}

// Order and wording follow the public Pro card served by the license server
// (pulse-pro license-server/public_pricing.go), so the app and the site make
// one pitch: what Patrol does first, then what a larger setup and a team add.
const PRO_COMPARISON_GROUPS: readonly SelfHostedPlanComparisonGroup[] = [
  {
    title: 'Patrol acts on what it finds',
    items: [
      'Investigates each finding and explains the root cause',
      'Fixes it your way: Ask first, Safe auto-fix, or Autopilot, then verifies the result',
      'Uses your own LLM key or a local model',
    ],
  },
  {
    title: 'For larger setups',
    items: [
      'One place to configure every agent',
      'Scheduled PDF and CSV reports',
      'Commercial support, typically within two business days',
    ],
  },
  {
    title: 'For your team',
    items: [
      '3 named team seats',
      'Roles and permissions (RBAC)',
      'Signed audit log, with SIEM forwarding',
    ],
  },
];

const BUSINESS_COMPARISON_GROUPS: readonly SelfHostedPlanComparisonGroup[] = [
  {
    title: 'Organization scale',
    items: [
      'Unlimited team seats',
      'Roles and permissions (RBAC)',
      'Signed audit logging and SIEM webhooks',
    ],
  },
  {
    title: 'Branding and reports',
    items: [
      'Custom application header branding (your name and logo)',
      'Branded scheduled PDF and CSV executive reports',
      'Agent profiles for multi-host configuration',
    ],
  },
  {
    title: 'Support and automation',
    items: ['Next-business-day commercial support target', 'All governed Patrol automation modes'],
  },
];

interface SelfHostedFeatureRow {
  key: string;
  name: string;
  community: boolean | string;
  relay: boolean | string;
  pro: boolean | string;
}

interface SelfHostedLinkCTA {
  preface: string;
  label: string;
  href: string;
}

interface SelfHostedCommercialPresentation {
  pageTitle: string;
  pageDescription: string;
  currentPlanLabel: string;
  includedLabel: string;
  freeLabel: string;
  buyRelayLabel: string;
  upgradeToProLabel: string;
  featureComparisonHeading: string;
  footerLinks: readonly SelfHostedLinkCTA[];
}

const catalogTierForSelfHostedTier = (tier: SelfHostedTierKey): 'community' | 'relay' | 'pro' => {
  if (tier === 'business') return 'pro';
  if (tier === 'companion') return 'community';
  return tier;
};

const getTierEntitlementHighlights = (tier: SelfHostedTierKey): readonly string[] =>
  getSelfHostedFeaturesForRole(catalogTierForSelfHostedTier(tier), 'primary_pillar').map(
    (entry) => entry.comparisonName,
  );

const getTierIncludedExtras = (tier: SelfHostedTierKey): readonly string[] =>
  getSelfHostedFeaturesForRole(catalogTierForSelfHostedTier(tier), 'included_extra').map(
    (entry) => entry.displayName,
  );

const SELF_HOSTED_PLAN_DEFAULT_ENTITLEMENT_LABELS: Record<SelfHostedTierKey, string> = {
  community: 'Community',
  companion: 'Cloud Companion',
  relay: 'Relay',
  pro: 'Pulse Pro',
  business: 'Pulse Business',
};

export function getSelfHostedPlanEntitlementSummary(
  tier: SelfHostedTierKey,
  planLabel = SELF_HOSTED_PLAN_DEFAULT_ENTITLEMENT_LABELS[tier],
): string {
  switch (tier) {
    case 'community':
      return `${planLabel} is active on this instance. It includes self-hosted monitoring, 90-day metric history, watch-only Patrol, update alerts, and SSO.`;
    case 'companion':
      return `${planLabel} is active on this instance. It includes off-site outage watchdog alerts and zero-config HTTPS browser remote access alongside all Community monitoring features.`;
    case 'relay':
      return `${planLabel} is active on this instance. It includes Pulse Mobile pairing and push notifications until 31 March 2027.`;
    case 'pro':
      return `${planLabel} is active on this instance. It includes Patrol modes (Ask first, Safe auto-fix, Autopilot), RBAC, audit logging, reporting, agent profiles, and Pulse Mobile pairing until 31 March 2027.`;
    case 'business':
      return `${planLabel} is active on this instance. It includes unlimited team seats, custom application and report branding, RBAC, signed audit logging, scheduled reporting, agent profiles, and governed Patrol modes.`;
  }
}

const buildSelfHostedComparisonFeatureRows = (): readonly SelfHostedFeatureRow[] =>
  SELF_HOSTED_FEATURE_CATALOG.filter((entry) => entry.showInComparisonTable).map((entry) => ({
    key: entry.key,
    name: entry.comparisonName,
    community: entry.includedIn.community,
    relay: entry.includedIn.relay,
    pro: entry.includedIn.pro,
  }));

export const SELF_HOSTED_PLAN_DEFINITIONS: readonly SelfHostedPlanDefinition[] = [
  {
    tier: 'community',
    name: 'Community',
    price: 'Free forever',
    subline: 'Core monitoring included',
    billingExtrasSummary: 'Watch-only Patrol, alerts, and SSO',
    entitlementSummary: getSelfHostedPlanEntitlementSummary('community'),
    entitlementHighlights: [
      'Real-time monitoring',
      '90-day metric history',
      'Watch-only Patrol',
      'Update alerts',
    ],
    includedExtras: [],
    comparisonSummary:
      'Community covers self-hosted monitoring and watch-only Patrol on this instance.',
    highlights: [
      'Real-time monitoring',
      '90-day metric history',
      'Watch-only Patrol',
      'Update alerts',
      'SSO (OIDC/SAML)',
      'Community support',
    ],
  },
  {
    tier: 'relay',
    name: 'Relay',
    price: '$39/year',
    subline: 'or $4.99/month',
    billingExtrasSummary: 'Pulse Mobile pairing and push',
    entitlementSummary: getSelfHostedPlanEntitlementSummary('relay'),
    entitlementHighlights: getTierEntitlementHighlights('relay'),
    includedExtras: [],
    comparisonSummary:
      'Retired plan: Pulse Mobile pairing and push notifications until 31 March 2027.',
    highlights: ['Pulse Mobile pairing until 31 March 2027', 'Push notifications'],
  },
  {
    tier: 'pro',
    name: 'Pro',
    price: '$79/year',
    subline: 'or $8.99/month',
    billingExtrasSummary: 'Patrol modes and team controls',
    entitlementSummary: getSelfHostedPlanEntitlementSummary('pro'),
    entitlementHighlights: getTierEntitlementHighlights('pro'),
    includedExtras: getTierIncludedExtras('pro'),
    // Pro is sold as the plan for larger setups and small teams. Patrol's
    // paid side leads because paying installs use it at least as much as the
    // team features (2026-12-06), which reverses the 2026-10-21 order.
    comparisonSummary:
      'For larger setups and small teams: Patrol investigates and fixes what it finds, with agent configuration in one place, reporting, team access with audit logging, and support.',
    comparisonTagline: 'For larger setups and small teams',
    comparisonGroups: PRO_COMPARISON_GROUPS,
    highlights: PRO_COMPARISON_GROUPS.flatMap((group) => group.items),
  },
  {
    tier: 'business',
    name: 'Business',
    price: '$399/year',
    subline: 'Annual billing only',
    billingExtrasSummary: 'Unlimited seats, custom branding, and team controls',
    entitlementSummary: getSelfHostedPlanEntitlementSummary('business'),
    entitlementHighlights: getTierEntitlementHighlights('business'),
    includedExtras: [...getTierIncludedExtras('business'), 'Application and report branding'],
    comparisonSummary:
      'For company teams: unlimited seats, custom header and PDF report branding, RBAC, signed audit logging, scheduled reporting, and next-business-day support.',
    comparisonTagline: 'For company teams',
    comparisonGroups: BUSINESS_COMPARISON_GROUPS,
    highlights: BUSINESS_COMPARISON_GROUPS.flatMap((group) => group.items),
  },
  {
    tier: 'companion',
    name: 'Cloud Companion',
    price: '$5/month',
    subline: 'or $49/year',
    billingExtrasSummary: 'Off-site outage watchdog and HTTPS remote access',
    entitlementSummary: getSelfHostedPlanEntitlementSummary('companion'),
    entitlementHighlights: [
      'Off-site outage watchdog alerts',
      'Zero-config HTTPS browser remote access',
    ],
    includedExtras: [],
    comparisonSummary:
      'Off-site outage alerts when your server or home internet goes dark, plus zero-config HTTPS browser access on the standard Community build.',
    comparisonTagline: 'Off-site watchdog and remote access',
    highlights: [
      'Off-site dead-man outage alerts (Discord, Slack, ntfy, webhook)',
      'Zero-config HTTPS browser remote access without port forwarding',
      'Runs on the standard Community build with no reinstall',
    ],
  },
] as const;

export const SELF_HOSTED_PLAN_BY_TIER: Record<SelfHostedTierKey, SelfHostedPlanDefinition> = {
  community: SELF_HOSTED_PLAN_DEFINITIONS[0],
  relay: SELF_HOSTED_PLAN_DEFINITIONS[1],
  pro: SELF_HOSTED_PLAN_DEFINITIONS[2],
  business: SELF_HOSTED_PLAN_DEFINITIONS[3],
  companion: SELF_HOSTED_PLAN_DEFINITIONS[4],
};

export function getSelfHostedPlanDefinitionForBillingTier(
  tier?: string | null,
): SelfHostedPlanDefinition | null {
  switch ((tier || '').trim().toLowerCase()) {
    case 'community':
    case 'free':
      return SELF_HOSTED_PLAN_BY_TIER.community;
    case 'companion':
    case 'companion_trial':
    case 'companion_monthly':
    case 'companion_annual':
      return SELF_HOSTED_PLAN_BY_TIER.companion;
    case 'relay':
      return SELF_HOSTED_PLAN_BY_TIER.relay;
    case 'pro':
    case 'pro_annual':
    case 'pro_plus':
    case 'lifetime':
      return SELF_HOSTED_PLAN_BY_TIER.pro;
    case 'business':
    case 'business_annual':
      return SELF_HOSTED_PLAN_BY_TIER.business;
    default:
      return null;
  }
}

export const SELF_HOSTED_COMMERCIAL_PRESENTATION: SelfHostedCommercialPresentation = {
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
} as const;

export const SELF_HOSTED_FEATURE_ROWS: readonly SelfHostedFeatureRow[] = [
  {
    key: 'monitoring',
    name: 'Real-time Monitoring',
    community: true,
    relay: true,
    pro: true,
  },
  {
    key: 'core_monitoring_scope',
    name: 'Core Monitoring',
    community: 'Included',
    relay: 'Included',
    pro: 'Included',
  },
  ...buildSelfHostedComparisonFeatureRows(),
] as const;
