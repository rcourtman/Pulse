import { DecorativePatrolIcon } from '@/components/Brand/PulsePatrolLogo';
import RadioTower from 'lucide-solid/icons/radio-tower';
import Cloud from 'lucide-solid/icons/cloud';
import Shield from 'lucide-solid/icons/shield';
import ShieldCheck from 'lucide-solid/icons/shield-check';
import Lock from 'lucide-solid/icons/lock';
import Key from 'lucide-solid/icons/key';
import Activity from 'lucide-solid/icons/activity';
import Network from 'lucide-solid/icons/network';
import Server from 'lucide-solid/icons/server';
import Users from 'lucide-solid/icons/users';
import Sliders from 'lucide-solid/icons/sliders-horizontal';
import RefreshCw from 'lucide-solid/icons/refresh-cw';
import Clock from 'lucide-solid/icons/clock';
import Sparkles from 'lucide-solid/icons/sparkles';
import Globe from 'lucide-solid/icons/globe';
import BadgeCheck from 'lucide-solid/icons/badge-check';
import Building2 from 'lucide-solid/icons/building-2';
import Share2 from 'lucide-solid/icons/share-2';
import CreditCard from 'lucide-solid/icons/credit-card';
import FileText from 'lucide-solid/icons/file-text';
import Terminal from 'lucide-solid/icons/terminal';
import { PulseLogoIcon } from '@/components/icons/PulseLogoIcon';
import { t, type I18nMessageKey, type SupportedLocale } from '@/i18n';
import { SELF_HOSTED_PRO_BILLING_PRESENTATION } from './selfHostedBillingPresentation';
import type {
  SettingsNavGroup,
  SettingsNavGroupId,
  SettingsNavItem,
  SettingsTab,
} from './settingsNavigationModel';

export const SETTINGS_NAV_GROUPS: SettingsNavGroup[] = [
  {
    id: 'infrastructure',
    label: 'Infrastructure',
    items: [
      {
        id: 'infrastructure-systems',
        label: 'Infrastructure',
        keywords: [
          'proxmox',
          'pve',
          'pbs',
          'pmg',
          'docker',
          'podman',
          'kubernetes',
          'k8s',
          'truenas',
          'vmware',
          'vsphere',
          'esxi',
          'linux',
          'windows',
          'unraid',
          'agent',
          'agents',
          'nodes',
          'hosts',
          'discovery',
          'servers',
          'clusters',
        ],
        icon: Server,
        iconProps: { strokeWidth: 2 },
        // Every data source on this page is RequireAdmin + settings:read, and
        // the page mounts 15s/30s pollers against two of them. Without the
        // gate a non-admin session renders an all-empty page that reprints a
        // "Non-admin user attempted to access admin endpoint" warn line
        // roughly every four seconds.
        requiredCapability: 'infrastructureRead',
      },
    ],
  },
  {
    id: 'monitoring',
    label: 'Monitoring',
    items: [
      {
        id: 'monitoring-availability',
        label: 'Availability checks',
        keywords: [
          'availability',
          'uptime',
          'ping',
          'icmp',
          'tcp',
          'udp',
          'http',
          'https',
          'ssl',
          'tls',
          'certificate',
          'probe',
          'probes',
          'endpoint',
          'endpoints',
          'healthcheck',
          'synthetic',
          'website',
          'service',
          'device',
        ],
        icon: Activity,
        iconProps: { strokeWidth: 2 },
        requiredCapability: 'availabilityRead',
      },
    ],
  },
  {
    id: 'pulse-intelligence',
    label: 'Pulse Intelligence',
    items: [
      {
        id: 'system-ai',
        label: 'Provider & Models',
        keywords: [
          'ai',
          'llm',
          'openai',
          'anthropic',
          'claude',
          'gemini',
          'ollama',
          'openrouter',
          'deepseek',
          'model',
          'models',
          'provider',
          'providers',
          'intelligence',
          'budget',
          'usage',
          'api key',
        ],
        icon: Sparkles,
        iconProps: { strokeWidth: 2 },
        requiredCapability: 'pulseIntelligenceRead',
      },
      {
        id: 'system-ai-patrol',
        label: 'Patrol',
        keywords: [
          'patrol',
          'ai',
          'alerts',
          'alerting',
          'autonomy',
          'autofix',
          'auto-fix',
          'investigate',
          'schedule',
          'model',
        ],
        icon: DecorativePatrolIcon,
        requiredCapability: 'pulseIntelligenceRead',
      },
      {
        id: 'system-ai-agents',
        label: 'External agents',
        keywords: [
          'mcp',
          'model context protocol',
          'external agent',
          'external agents',
          'claude',
          'codex',
          'opencode',
          'connector',
          'pulse-mcp',
          'ai',
          'tools',
        ],
        icon: Terminal,
        iconProps: { strokeWidth: 2 },
        requiredCapability: 'pulseIntelligenceRead',
      },
    ],
  },
  {
    id: 'organization',
    label: 'Organization',
    items: [
      {
        id: 'organization-overview',
        label: 'Overview',
        keywords: ['org', 'organization', 'tenant', 'workspace', 'team', 'metadata'],
        icon: Building2,
        iconProps: { strokeWidth: 2 },
        features: ['multi_tenant'],
        hideWhenOrganizationHidden: true,
        hideWhenUnavailable: true,
      },
      {
        id: 'organization-access',
        label: 'Access',
        keywords: ['org', 'members', 'invitations', 'invite', 'team', 'ownership', 'roles'],
        icon: Users,
        iconProps: { strokeWidth: 2 },
        features: ['multi_tenant'],
        hideWhenOrganizationHidden: true,
        hideWhenUnavailable: true,
      },
      {
        id: 'organization-sharing',
        label: 'Sharing',
        keywords: ['org', 'share', 'sharing', 'cross-org', 'resources'],
        icon: Share2,
        iconProps: { strokeWidth: 2 },
        features: ['multi_tenant'],
        hideWhenOrganizationHidden: true,
        hideWhenUnavailable: true,
      },
      {
        id: 'organization-billing',
        label: 'Billing',
        keywords: ['billing', 'plan', 'subscription', 'invoice', 'usage', 'license', 'payment'],
        icon: CreditCard,
        iconProps: { strokeWidth: 2 },
        features: ['multi_tenant'],
        hideWhenOrganizationHidden: true,
        hideWhenUnavailable: true,
        hideWhenCommercialHidden: true,
        // Reads /api/license/status, which only an instance administrator may.
        requiredCapability: 'systemSettingsRead',
      },
      {
        id: 'organization-billing-admin',
        label: 'Billing Admin',
        keywords: ['billing', 'admin', 'tenants', 'subscriptions', 'hosted'],
        icon: CreditCard,
        iconProps: { strokeWidth: 2 },
        features: ['multi_tenant'],
        hideWhenOrganizationHidden: true,
        hideWhenUnavailable: true,
        hostedOnly: true,
        hideWhenCommercialHidden: true,
        requiredCapability: 'billingAdmin',
      },
    ],
  },
  {
    id: 'system',
    label: 'System',
    items: [
      {
        id: 'system-general',
        label: 'General',
        keywords: [
          'theme',
          'dark',
          'light',
          'appearance',
          'language',
          'locale',
          'units',
          'temperature',
          'celsius',
          'fahrenheit',
          'branding',
          'telemetry',
          'layout',
          'polling',
          'interval',
          'display',
          'alerts',
        ],
        icon: Sliders,
        iconProps: { strokeWidth: 2 },
        saveBehavior: 'system',
      },
      // Network, updates, and recovery are pure instance administration - the
      // public URL and CORS boundaries, the server update channel, backup
      // polling and config export/import - and every route behind them is
      // RequireAdmin + settings:read. Hidden rather than shown with an inline
      // gate, which is the deliberate opposite of the paid-feature items in
      // this catalog: a free install can act on a paid tab by upgrading, so
      // hiding it costs discoverability, but a non-admin cannot grant
      // themselves admin, so the tab can only end in a panel they will never
      // populate. system-general above stays ungated - theme, language, and
      // unit preferences there are user-scoped.
      {
        id: 'system-network',
        label: 'Network',
        keywords: [
          'network',
          'url',
          'public url',
          'cors',
          'proxy',
          'reverse proxy',
          'iframe',
          'embed',
          'embedding',
          'webhook',
          'webhooks',
          'domain',
          'origin',
          'allowlist',
        ],
        icon: Network,
        iconProps: { strokeWidth: 2 },
        saveBehavior: 'system',
        requiredCapability: 'systemSettingsRead',
      },
      {
        id: 'system-updates',
        label: 'Updates',
        keywords: [
          'update',
          'updates',
          'upgrade',
          'version',
          'channel',
          'beta',
          'rc',
          'stable',
          'release',
          'auto-update',
        ],
        icon: RefreshCw,
        iconProps: { strokeWidth: 2 },
        saveBehavior: 'system',
        requiredCapability: 'systemSettingsRead',
      },
      {
        id: 'system-recovery',
        label: 'Recovery',
        keywords: [
          'backup',
          'backups',
          'polling interval',
          'restore',
          'export',
          'import',
          'snapshot',
          'snapshots',
          'config',
          'configuration',
          'migration',
          'disaster recovery',
        ],
        icon: Clock,
        iconProps: { strokeWidth: 2 },
        saveBehavior: 'system',
        requiredCapability: 'systemSettingsRead',
      },
      {
        id: 'system-billing',
        label: SELF_HOSTED_PRO_BILLING_PRESENTATION.navLabel,
        keywords: [
          'plan',
          'plans',
          'billing',
          'pro',
          'license',
          'licence',
          'key',
          'subscription',
          'upgrade',
          'trial',
          'pricing',
          'activate',
        ],
        icon: PulseLogoIcon,
        // Placed under System alongside Updates and Recovery so every admin
        // finds it even if they never use Pulse Intelligence. Listed for free
        // installs too; demo and white-label runtimes still hide it. The
        // license belongs to whoever runs the server, so like Updates it is
        // hidden from everyone else.
        hideWhenCommercialHidden: true,
        requiredCapability: 'systemSettingsRead',
      },
      {
        id: 'system-cloud-companion',
        label: 'Cloud Companion',
        keywords: [
          'cloud',
          'companion',
          'watchdog',
          'deadman',
          'offline',
          'outage',
          'remote',
          'tunnel',
          'browser',
          'relay',
        ],
        icon: Cloud,
        iconProps: { strokeWidth: 2 },
        featureGate: 'cloudCompanion',
        features: ['relay'],
        hideWhenDemoMode: true,
        requiredCapability: 'relayRead',
      },
    ],
  },
  {
    id: 'support',
    label: 'Support',
    items: [
      {
        id: 'support-diagnostics',
        label: 'Diagnostics & Health',
        keywords: [
          'diagnostics',
          'health',
          'troubleshoot',
          'troubleshooting',
          'debug',
          'bundle',
          'snapshot',
          'connectivity',
          'status',
          'uptime',
        ],
        icon: Activity,
        iconProps: { strokeWidth: 2 },
        hideWhenDemoMode: true,
        requiredCapability: 'diagnosticsRead',
      },
      {
        id: 'support-reporting',
        label: 'Data & Reports',
        keywords: [
          'reports',
          'reporting',
          'export',
          'csv',
          'pdf',
          'inventory',
          'metrics',
          'schedule',
          'scheduled',
          'performance',
        ],
        icon: FileText,
        iconProps: { strokeWidth: 2 },
        features: ['advanced_reporting'],
        hideWhenDemoMode: true,
        requiredCapability: 'reportingRead',
      },
      {
        id: 'support-logs',
        label: 'System Logs',
        keywords: [
          'logs',
          'log',
          'logging',
          'stream',
          'tail',
          'console',
          'journal',
          'debug',
          'support bundle',
        ],
        icon: Terminal,
        iconProps: { strokeWidth: 2 },
        hideWhenDemoMode: true,
        requiredCapability: 'systemLogsRead',
      },
    ],
  },
  {
    id: 'security',
    label: 'Security',
    items: [
      {
        id: 'security-overview',
        label: 'Security Overview',
        keywords: ['security', 'posture', 'auth', 'status', 'hardening', 'https'],
        icon: Shield,
        iconProps: { strokeWidth: 2 },
        hideWhenHosted: true,
      },
      {
        id: 'security-data-handling',
        label: 'Resource Privacy',
        keywords: ['privacy', 'redaction', 'redact', 'ai privacy', 'data handling', 'telemetry'],
        icon: FileText,
        iconProps: { strokeWidth: 2 },
        hideFromSidebar: true,
      },
      {
        id: 'api',
        label: 'API Access',
        keywords: [
          'api',
          'token',
          'tokens',
          'bearer',
          'key',
          'keys',
          'automation',
          'cli',
          'webhook',
          'integration',
          'integrations',
          'agent token',
        ],
        icon: BadgeCheck,
        requiredCapability: 'apiAccessRead',
      },
      {
        id: 'security-auth',
        label: 'Authentication',
        keywords: [
          'auth',
          'authentication',
          'login',
          'password',
          'passwords',
          'local login',
          'credentials',
          'session',
          'proxy auth',
          'mfa',
          '2fa',
        ],
        icon: Lock,
        iconProps: { strokeWidth: 2 },
        requiredCapability: 'authenticationRead',
      },
      {
        id: 'security-sso',
        label: 'Single Sign-On',
        keywords: [
          'sso',
          'oidc',
          'saml',
          'oauth',
          'oauth2',
          'openid',
          'idp',
          'identity provider',
          'login',
          'authentik',
          'authelia',
          'keycloak',
          'okta',
          'entra',
          'azure ad',
          'google',
        ],
        icon: Key,
        iconProps: { strokeWidth: 2 },
        requiredCapability: 'singleSignOnRead',
      },
      {
        id: 'security-roles',
        label: 'Roles',
        keywords: ['rbac', 'roles', 'role', 'permissions', 'access control', 'scopes'],
        icon: ShieldCheck,
        iconProps: { strokeWidth: 2 },
        features: ['rbac'],
        requiredCapability: 'roles',
      },
      {
        id: 'security-users',
        label: 'Users',
        keywords: [
          'users',
          'user',
          'rbac',
          'accounts',
          'members',
          'assignments',
          'permissions',
          'team',
        ],
        icon: Users,
        iconProps: { strokeWidth: 2 },
        features: ['rbac'],
        requiredCapability: 'users',
      },
      {
        id: 'security-audit',
        label: 'Audit Log',
        keywords: [
          'audit',
          'audit log',
          'logs',
          'compliance',
          'events',
          'signatures',
          'history',
          'login history',
        ],
        icon: Activity,
        iconProps: { strokeWidth: 2 },
        features: ['audit_logging'],
        requiredCapability: 'auditLog',
      },
      {
        id: 'security-webhooks',
        label: 'Audit Webhooks',
        keywords: ['webhook', 'webhooks', 'audit', 'siem', 'notifications', 'events', 'alerts'],
        icon: Globe,
        iconProps: { strokeWidth: 2 },
        features: ['audit_logging'],
        requiredCapability: 'auditWebhooksRead',
      },
      {
        id: 'system-relay',
        label: 'Pulse Mobile',
        keywords: [
          'mobile',
          'app',
          'phone',
          'ios',
          'android',
          'relay',
          'remote',
          'pairing',
          'push',
          'notifications',
        ],
        icon: RadioTower,
        iconProps: { strokeWidth: 2 },
        features: ['relay'],
        hideWhenUnavailable: true,
        requiredCapability: 'relayRead',
      },
    ],
  },
];

const SETTINGS_NAV_GROUP_LABEL_KEYS = {
  infrastructure: 'settings.nav.group.infrastructure',
  monitoring: 'settings.nav.group.monitoring',
  'pulse-intelligence': 'settings.nav.group.pulseIntelligence',
  organization: 'settings.nav.group.organization',
  system: 'settings.nav.group.system',
  support: 'settings.nav.group.support',
  security: 'settings.nav.group.security',
} as const satisfies Record<SettingsNavGroupId, I18nMessageKey>;

const SETTINGS_NAV_ITEM_LABEL_KEYS = {
  'infrastructure-systems': 'settings.nav.item.infrastructure',
  'monitoring-availability': 'settings.nav.item.availabilityChecks',
  'system-general': 'settings.nav.item.general',
  'system-network': 'settings.nav.item.network',
  'system-updates': 'settings.nav.item.updates',
  'system-recovery': 'settings.nav.item.recovery',
  'system-ai': 'settings.nav.item.providerModels',
  'system-ai-patrol': 'settings.nav.item.patrol',
  'system-ai-agents': 'settings.nav.item.externalAgents',
  'system-relay': 'settings.nav.item.remoteAccess',
  'system-cloud-companion': 'settings.nav.item.cloudCompanion',
  'system-billing': 'settings.nav.item.plans',
  'support-diagnostics': 'settings.nav.item.diagnosticsHealth',
  'support-reporting': 'settings.nav.item.dataReports',
  'support-logs': 'settings.nav.item.systemLogs',
  'organization-overview': 'settings.nav.item.organizationOverview',
  'organization-access': 'settings.nav.item.organizationAccess',
  'organization-billing': 'settings.nav.item.billing',
  'organization-billing-admin': 'settings.nav.item.billingAdmin',
  'organization-sharing': 'settings.nav.item.sharing',
  api: 'settings.nav.item.apiAccess',
  'security-overview': 'settings.nav.item.securityOverview',
  'security-data-handling': 'settings.nav.item.resourcePrivacy',
  'security-auth': 'settings.nav.item.authentication',
  'security-sso': 'settings.nav.item.singleSignOn',
  'security-roles': 'settings.nav.item.roles',
  'security-users': 'settings.nav.item.users',
  'security-audit': 'settings.nav.item.auditLog',
  'security-webhooks': 'settings.nav.item.auditWebhooks',
} as const satisfies Record<SettingsTab, I18nMessageKey>;

function localizeSettingsNavItem(item: SettingsNavItem, locale?: SupportedLocale): SettingsNavItem {
  const localized = {
    ...item,
    label: t(SETTINGS_NAV_ITEM_LABEL_KEYS[item.id], {}, locale),
  };
  if (item.id === 'system-general') {
    localized.keywords = [
      ...(item.keywords ?? []),
      t('settings.general.theme.title', {}, locale),
      t('settings.general.theme.option.light', {}, locale),
      t('settings.general.theme.option.dark', {}, locale),
      t('settings.general.temperature.title', {}, locale),
      t('settings.general.monitoringCadence.custom.title', {}, locale),
    ];
  }
  return localized;
}

export function getSettingsNavGroups(locale?: SupportedLocale): SettingsNavGroup[] {
  return SETTINGS_NAV_GROUPS.map((group) => ({
    ...group,
    label: t(SETTINGS_NAV_GROUP_LABEL_KEYS[group.id], {}, locale),
    items: group.items.map((item) => localizeSettingsNavItem(item, locale)),
  }));
}

const settingsNavItemsByTab = new Map<SettingsTab, SettingsNavItem>(
  SETTINGS_NAV_GROUPS.flatMap((group) => group.items.map((item) => [item.id, item] as const)),
);

export function getSettingsNavItem(
  tab: SettingsTab,
  locale?: SupportedLocale,
): SettingsNavItem | undefined {
  const item = settingsNavItemsByTab.get(tab);
  return item ? localizeSettingsNavItem(item, locale) : undefined;
}
