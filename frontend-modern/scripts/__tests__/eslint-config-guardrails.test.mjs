// @vitest-environment node

import path from 'node:path';
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

const frontendRoot = process.cwd();
const eslint = new ESLint({
  cwd: frontendRoot,
  overrideConfigFile: path.join(frontendRoot, 'eslint.config.js'),
});

async function lintSnippet(relativePath, code) {
  const [result] = await eslint.lintText(code, {
    filePath: path.join(frontendRoot, relativePath),
  });
  return result.messages.filter((message) => message.severity === 2);
}

describe('eslint UI safety and dark-mode contrast guardrails', () => {
  it('enforces UI safety and dark-mode contrast rules across src/features and src/utils', async () => {
    const featureErrors = await lintSnippet(
      'src/features/alerts/ExampleCard.tsx',
      `
        export function getBarColor() { return 'blue'; }
        export const ExampleCard = () => (
          <div class="min-h-screen bg-slate-100">
            <span class="bg-blue-50 text-blue-700 dark:bg-blue-500 dark:text-blue-300">Enabled</span>
            <button type="button" class="px-2 hover:bg-slate-100">Cancel</button>
            <div class="dark:bg-white">Bright</div>
            <div class="bg-page text-white">Low contrast</div>
            <div class="bg-base">Dead background</div>
            <div class="hover: bg-surface">Orphan prefix</div>
          </div>
        );
      `,
    );

    const messages = featureErrors.map((entry) => entry.message);
    expect(messages).toContainEqual(expect.stringContaining('@/utils/metricThresholds'));
    expect(messages).toContainEqual(expect.stringContaining('min-h-screen'));
    expect(messages).toContainEqual(expect.stringContaining('bg-page/bg-surface/bg-surface-alt'));
    expect(messages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(messages).toContainEqual(expect.stringContaining('Light hover background'));
    expect(messages).toContainEqual(expect.stringContaining('dark:bg-white'));
    expect(messages).toContainEqual(expect.stringContaining('bg-page with text-white'));
    expect(messages).toContainEqual(expect.stringContaining('Dead CSS class "bg-base"'));
    expect(messages).toContainEqual(expect.stringContaining('Orphaned CSS prefix'));

    const utilErrors = await lintSnippet(
      'src/utils/examplePresentation.ts',
      `
        export const badge = \`bg-blue-50 dark:bg-indigo-500 dark:text-indigo-200\`;
        export const action = \`px-2 hover:bg-gray-100\`;
      `,
    );

    const utilMessages = utilErrors.map((entry) => entry.message);
    expect(utilMessages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(utilMessages).toContainEqual(expect.stringContaining('Light hover background'));
  });

  it('allows WCAG-safe tinted dark badges, paired dark hovers, translucent fills, and dynamic templates', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/AccessibleCard.tsx',
      `
        export const AccessibleCard = (props: { extra: string }) => (
          <div class="min-h-screen bg-page text-base-content">
            <span class="text-base bg-surface-alt border border-border text-muted">Semantic</span>
            <span class="bg-neutral-500 text-white">Tailwind neutral scale</span>
            <span class="bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300">Tinted</span>
            <span class="dark:bg-blue-500/20 dark:text-blue-300">Translucent</span>
            <span class="bg-blue-600 text-white dark:bg-blue-500 dark:text-white">Primary</span>
            <span class="bg-amber-200 text-amber-900 dark:bg-amber-400 dark:text-slate-950">High contrast</span>
            <button type="button" class="hover:bg-slate-100 dark:hover:bg-slate-800 focus-visible:ring-blue-500/40">Paired</button>
            <button type="button" class="hover:bg-white/10">Translucent hover</button>
            <button type="button" class={\`hover:bg-slate-100 \${props.extra}\`}>Dynamic</button>
          </div>
        );
      `,
    );

    expect(errors).toEqual([]);
  });

  it('preserves shared UI safety and contrast checks in later platform-table and Proxmox-drawer blocks', async () => {
    const tableErrors = await lintSnippet(
      'src/features/docker/ExampleTable.tsx',
      `
        import { createSignal } from 'solid-js';
        export const ExampleTable = () => {
          const [search] = createSignal('');
          return (
            <div class="dark:bg-blue-500 dark:text-blue-300 bg-base">
              <button type="button" class="hover:bg-slate-100 focus-visible:ring-primary/40">{search()}</button>
            </div>
          );
        };
      `,
    );

    const tableMessages = tableErrors.map((entry) => entry.message);
    expect(tableMessages).toContainEqual(expect.stringContaining('No bespoke search signal'));
    expect(tableMessages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(tableMessages).toContainEqual(expect.stringContaining('Light hover background'));
    expect(tableMessages).toContainEqual(expect.stringContaining('Dead CSS class "bg-base"'));
    expect(tableMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "focus-visible:ring-primary/40"'),
    );

    const drawerErrors = await lintSnippet(
      'src/features/proxmox/ProxmoxCephClusterDrawer.tsx',
      `
        export const ProxmoxCephClusterDrawer = () => (
          <div class="bg-page text-white">
            <table><tbody><tr><td class="hover:bg-slate-100 border-base-300">Cell</td></tr></tbody></table>
          </div>
        );
      `,
    );

    const drawerMessages = drawerErrors.map((entry) => entry.message);
    expect(drawerMessages).toContainEqual(expect.stringContaining('No raw <table>'));
    expect(drawerMessages).toContainEqual(expect.stringContaining('bg-page with text-white'));
    expect(drawerMessages).toContainEqual(expect.stringContaining('Light hover background'));
    expect(drawerMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
  });

  it('blocks undefined DaisyUI utility and component classes across components, pages, features, and utils', async () => {
    const componentErrors = await lintSnippet(
      'src/components/Alerts/NewSmartCard.tsx',
      `
        export const NewSmartCard = (props: { extra: string }) => (
          <section class={\`rounded-lg border border-base-300 bg-base-200/70 \${props.extra}\`}>
            <p class="text-error dark:text-warning">Broken error/warning tones</p>
            <input type="checkbox" class="toggle toggle-warning toggle-sm" />
            <input type="number" class="input input-bordered input-sm" />
            <button type="button" class="btn-primary focus-visible:ring-primary/40">Save</button>
          </section>
        );
      `,
    );

    const componentMessages = componentErrors.map((entry) => entry.message);
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "bg-base-200/70"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "text-error"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "dark:text-warning"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "toggle-warning"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "toggle-sm"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "input-bordered"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "input-sm"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "btn-primary"'),
    );
    expect(componentMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "focus-visible:ring-primary/40"'),
    );

    const utilErrors = await lintSnippet(
      'src/utils/newBadgePresentation.ts',
      `export const badgeClass = 'badge-warning text-accent hover:border-primary';`,
    );
    const utilMessages = utilErrors.map((entry) => entry.message);
    expect(utilMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "badge-warning"'),
    );
    expect(utilMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "text-accent"'),
    );
    expect(utilMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "hover:border-primary"'),
    );

    // Pre-existing dark-mode contrast files still enforce dead bg-base and DaisyUI checks.
    const contrastTrackedErrors = await lintSnippet(
      'src/components/Settings/APITokenManager.tsx',
      `export const Panel = () => <div class="bg-base border-base-300" />;`,
    );
    const contrastTrackedMessages = contrastTrackedErrors.map((entry) => entry.message);
    expect(contrastTrackedMessages).toContainEqual(
      expect.stringContaining('Dead CSS class "bg-base"'),
    );
    expect(contrastTrackedMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );

    // ReportingPanel enforces both dead bg-base and undefined DaisyUI checks (zero exemptions remain).
    const daisyTrackedErrors = await lintSnippet(
      'src/components/Settings/ReportingPanel.tsx',
      `export const Section = () => <div class="bg-base border-base-300 text-warning" />;`,
    );
    const daisyTrackedMessages = daisyTrackedErrors.map((entry) => entry.message);
    expect(daisyTrackedMessages).toContainEqual(expect.stringContaining('Dead CSS class "bg-base"'));
    expect(daisyTrackedMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
    expect(daisyTrackedMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "text-warning"'),
    );

    // Dead DaisyUI outline-* tokens are blocked alongside bg/text/border/ring utilities.
    const outlineDaisyErrors = await lintSnippet(
      'src/components/shared/ContainerUpdateBadge.tsx',
      `export const Pill = () => <span class="focus-visible:outline-primary focus-visible:outline-accent" />;`,
    );
    const outlineDaisyMessages = outlineDaisyErrors.map((entry) => entry.message);
    expect(outlineDaisyMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "focus-visible:outline-primary"'),
    );
    expect(outlineDaisyMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "focus-visible:outline-accent"'),
    );

    // All previously exempt Availability, Branding, Alerts, Docker, Kubernetes, Proxmox,
    // Settings, Standalone, and shared header files are enforced with zero exemptions remaining.
    const newlyEnforcedFiles = [
      ['src/components/Infrastructure/AvailabilityDrawerHistory.tsx', 'bg-base-200/70'],
      ['src/components/Infrastructure/AvailabilityProbeStatusCard.tsx', 'bg-base-200'],
      ['src/components/Settings/BrandingSettingsCard.tsx', 'text-error'],
      [
        'src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityPushConfigSection.tsx',
        'text-warning',
      ],
      [
        'src/components/Settings/ConnectionEditor/CredentialSlots/AvailabilityTargetSlot.tsx',
        'border-warning/40',
      ],
      ['src/components/Settings/ProLicensePlanSection.tsx', 'bg-primary'],
      ['src/components/Settings/ReportScheduleEditor.tsx', 'border-base-300'],
      ['src/components/Settings/ReportingPanel.tsx', 'bg-base-200/30'],
      ['src/components/Settings/SelfHostedCommercialRecoverySection.tsx', 'text-primary'],
      ['src/components/Settings/UpdateHistorySection.tsx', 'text-primary'],
      ['src/components/shared/TableCardHeader.tsx', 'bg-base-200'],
      ['src/features/alerts/AlertResourceIncidentsPanel.tsx', 'text-error'],
      ['src/features/alerts/AlertSnoozeAction.tsx', 'bg-base-200'],
      ['src/features/docker/DockerApplications.tsx', 'text-primary'],
      ['src/features/docker/DockerComposeDeployments.tsx', 'text-primary'],
      ['src/features/kubernetes/KubernetesConfigTable.tsx', 'text-primary'],
      ['src/features/platformPage/PlatformHostScope.tsx', 'bg-base-200'],
      ['src/features/proxmox/ProxmoxCoverageTable.tsx', 'text-warning'],
      ['src/features/standalone/AgentsMachinesTable.tsx', 'text-error'],
    ];
    for (const [filePath, badToken] of newlyEnforcedFiles) {
      const fileErrors = await lintSnippet(
        filePath,
        `export const Check = () => <div class="${badToken}" />;`,
      );
      expect(fileErrors.map((entry) => entry.message)).toContainEqual(
        expect.stringContaining(`Undefined DaisyUI class "${badToken}"`),
      );
    }

    const noDestOutlineErrors = await lintSnippet(
      'src/features/alerts/AlertNoDestinationsCard.tsx',
      `export const Card = () => <button class="outline-none" />;`,
    );
    expect(noDestOutlineErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('Tailwind v4 "outline-none"'),
    );

    // Fixed SMART defaults, timeline, and Patrol findings files are no longer exempt.
    const smartCardErrors = await lintSnippet(
      'src/components/Alerts/ThresholdsTableSMARTDefaultsCard.tsx',
      `export const Card = () => <div class="border-base-300 text-warning input-bordered" />;`,
    );
    const smartCardMessages = smartCardErrors.map((entry) => entry.message);
    expect(smartCardMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
    expect(smartCardMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "text-warning"'),
    );
    expect(smartCardMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "input-bordered"'),
    );

    const timelineErrors = await lintSnippet(
      'src/components/Alerts/IncidentTimelinePanel.tsx',
      `export const Panel = () => <div class="text-error text-primary" />;`,
    );
    expect(timelineErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "text-error"'),
    );

    const findingsErrors = await lintSnippet(
      'src/components/AI/FindingsPanel.tsx',
      `export const Panel = () => <button class="focus-visible:ring-primary/40" />;`,
    );
    expect(findingsErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "focus-visible:ring-primary/40"'),
    );

    const webhookErrors = await lintSnippet(
      'src/components/Alerts/WebhookConfigForm.tsx',
      `export const Form = () => <button class="hover:bg-slate-100" />;`,
    );
    expect(webhookErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('Light hover background'),
    );

    const badgeModelErrors = await lintSnippet(
      'src/components/shared/statusBadgeModel.ts',
      `export const bad = 'dark:bg-blue-500 dark:text-blue-200';`,
    );
    expect(badgeModelErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('opaque dark:bg-*-400/500'),
    );
  });

  it('keeps canonical utility owners exempt from helper-duplication rules while enforcing contrast rules', async () => {
    const allowedErrors = await lintSnippet(
      'src/utils/format.ts',
      `
        export function formatRelativeTime(ms: number) { return String(ms); }
        export const tone = 'bg-blue-50 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300';
      `,
    );
    expect(allowedErrors).toEqual([]);

    const contrastErrors = await lintSnippet(
      'src/utils/format.ts',
      `
        export function formatRelativeTime(ms: number) { return String(ms); }
        export const bad = 'dark:bg-blue-500 dark:text-blue-300';
      `,
    );
    expect(contrastErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('opaque dark:bg-*-400/500'),
    );
  });

  it('enforces legacy-gray and dark-mode contrast checks together on new components and pages', async () => {
    const errors = await lintSnippet(
      'src/components/Alerts/NewControl.tsx',
      `
        export const NewControl = () => (
          <div class="bg-slate-100">
            <span class="dark:bg-red-500 dark:text-red-200">Error</span>
            <button type="button" class="hover:bg-white">Close</button>
          </div>
        );
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(messages).toContainEqual(expect.stringContaining('hardcoded tailwind grays'));
    expect(messages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(messages).toContainEqual(expect.stringContaining('Light hover background'));
  });

  it('blocks dead Tailwind v3 classes and forced-colors outline-none across UI source', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/NewThresholdBanner.tsx',
      `
        export const NewThresholdBanner = (props: { extra: string }) => (
          <div class={\`ring-2 ring-blue-400 ring-opacity-50 bg-opacity-75 text-opacity-80 border-opacity-40 divide-opacity-50 placeholder-opacity-50 shadow-DEFAULT ring-DEFAULT \${props.extra}\`}>
            <button type="button" class="focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500">
              Save
            </button>
            <input class="outline-none" />
          </div>
        );
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "ring-opacity-50"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "bg-opacity-75"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "text-opacity-80"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "border-opacity-40"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "divide-opacity-50"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "placeholder-opacity-50"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "shadow-DEFAULT"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "ring-DEFAULT"'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Tailwind v4 "focus-visible:outline-none"'),
    );
    expect(messages).toContainEqual(expect.stringContaining('Tailwind v4 "outline-none"'));

    const allowedErrors = await lintSnippet(
      'src/features/alerts/AccessibleThresholdBanner.tsx',
      `
        export const AccessibleThresholdBanner = () => (
          <div class="ring-2 ring-blue-400/50 bg-blue-500/20 backdrop-opacity-50">
            <button type="button" class="focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500">
              Save
            </button>
          </div>
        );
      `,
    );
    expect(allowedErrors).toEqual([]);
  });

  it('enforces CSS safety, contrast, and Tailwind v4 rules on top-level shell, hooks, and stores', async () => {
    const shellErrors = await lintSnippet(
      'src/AppLayout.tsx',
      `
        export const Shell = () => (
          <div class="min-h-screen bg-slate-100 bg-base border-base-300 ring-opacity-50">
            <button type="button" class="hover:bg-white focus-visible:outline-none">Menu</button>
          </div>
        );
      `,
    );

    const shellMessages = shellErrors.map((entry) => entry.message);
    expect(shellMessages).toContainEqual(expect.stringContaining('min-h-screen'));
    expect(shellMessages).toContainEqual(expect.stringContaining('Light hover background'));
    expect(shellMessages).toContainEqual(expect.stringContaining('Dead CSS class "bg-base"'));
    expect(shellMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
    expect(shellMessages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "ring-opacity-50"'),
    );
    expect(shellMessages).toContainEqual(
      expect.stringContaining('Tailwind v4 "focus-visible:outline-none"'),
    );

    const hookErrors = await lintSnippet(
      'src/hooks/useExampleBadge.ts',
      `export const badBadge = 'dark:bg-blue-500 dark:text-blue-200 bg-opacity-50 outline-none';`,
    );
    const hookMessages = hookErrors.map((entry) => entry.message);
    expect(hookMessages).toContainEqual(expect.stringContaining('opaque dark:bg-*-400/500'));
    expect(hookMessages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "bg-opacity-50"'),
    );
    expect(hookMessages).toContainEqual(expect.stringContaining('Tailwind v4 "outline-none"'));

    // CollapsibleSection is no longer exempt from dead Tailwind v3 or dark-mode contrast guards.
    const collapsibleErrors = await lintSnippet(
      'src/components/Alerts/Thresholds/sections/CollapsibleSection.tsx',
      `export const Section = () => <div class="bg-base outline-none border-base-300 ring-opacity-50 hover:bg-slate-100" />;`,
    );
    const collapsibleMessages = collapsibleErrors.map((entry) => entry.message);
    expect(collapsibleMessages).toContainEqual(expect.stringContaining('Dead CSS class "bg-base"'));
    expect(collapsibleMessages).toContainEqual(
      expect.stringContaining('Undefined DaisyUI class "border-base-300"'),
    );
    expect(collapsibleMessages).toContainEqual(
      expect.stringContaining('Dead Tailwind v3 class "ring-opacity-50"'),
    );
    expect(collapsibleMessages).toContainEqual(
      expect.stringContaining('Tailwind v4 "outline-none"'),
    );
    expect(collapsibleMessages).toContainEqual(expect.stringContaining('Light hover background'));
  });

  it('blocks dynamic evaluation, script URLs, raw DOM HTML sinks, and unsafe window.open in production source', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/UnsafePanel.tsx',
      `
        export function run(el: HTMLElement, range: Range, parser: DOMParser, code: string, url: string, mime: DOMParserSupportedType) {
          eval(code);
          setTimeout('console.log(1)', 10);
          const fn = new Function('return 1');
          location.href = 'javascript:void(0)';
          el.innerHTML = '<span>raw</span>';
          el.outerHTML = '<div>x</div>';
          el.insertAdjacentHTML('beforeend', '<span>y</span>');
          range.createContextualFragment('<span>frag</span>');
          parser.parseFromString('<svg></svg>', 'image/svg+xml');
          parser.parseFromString('<p>x</p>', 'text/html');
          parser.parseFromString('<p>dyn</p>', mime);
          document.write('<p>z</p>');
          window.document.writeln('<p>w</p>');
          window.open(url);
          window.open(url, '');
          window.open(url, undefined);
          window.open(url, '_blank');
          globalThis.open(url, '_blank', 'width=800');
          return fn();
        }
      `,
    );

    const ruleIds = errors.map((entry) => entry.ruleId);
    const messages = errors.map((entry) => entry.message);
    expect(ruleIds).toContain('no-eval');
    expect(ruleIds).toContain('no-implied-eval');
    expect(ruleIds).toContain('no-new-func');
    expect(ruleIds).toContain('no-script-url');
    expect(messages).toContainEqual(expect.stringContaining('Avoid assigning to innerHTML'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid assigning to outerHTML'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid insertAdjacentHTML()'));
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid Range.createContextualFragment()'),
    );
    expect(
      messages.filter((message) => message.includes('Avoid DOMParser.parseFromString()')),
    ).toHaveLength(3);
    expect(messages).toContainEqual(expect.stringContaining('Avoid document.write()'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid document.writeln()'));
    expect(messages).toContainEqual(
      expect.stringContaining('window.open(url) defaults target to "_blank" without noopener'),
    );
    expect(
      messages.filter((message) => message.includes('window.open(..., "_blank") must pass')),
    ).toHaveLength(4);

    const safeErrors = await lintSnippet(
      'src/features/alerts/SafePanel.tsx',
      `
        export function openSafe(url: string, features: string, parser: DOMParser) {
          window.open(url, '_blank', 'noopener,noreferrer');
          window.open(url, '_blank', features);
          window.open(url, '_self');
          parser.parseFromString('<root />', 'application/xml');
          setTimeout(() => undefined, 10);
        }
      `,
    );
    expect(safeErrors).toEqual([]);

    // Audited post-DOMPurify markdown/SVG renderers retain imperative innerHTML access
    // while still enforcing outerHTML/insertAdjacentHTML/DOMParser blocks.
    const auditedInnerHtmlErrors = await lintSnippet(
      'src/features/docs/docMarkdown.ts',
      `
        export function rewrite(el: HTMLElement, html: string) {
          el.innerHTML = html;
          return el.innerHTML;
        }
      `,
    );
    expect(auditedInnerHtmlErrors).toEqual([]);

    // Explicit opt-in upgradeNavigation helper remains exempt for preserveOpener.
    const upgradeNavErrors = await lintSnippet(
      'src/utils/upgradeNavigation.ts',
      `
        export function openUpgrade(url: string) {
          window.open(url, '_blank');
        }
      `,
    );
    expect(upgradeNavErrors).toEqual([]);

    // Sanitizer unit tests may still embed javascript: literals.
    const testErrors = await lintSnippet(
      'src/features/docs/__tests__/sanitizer.test.ts',
      `export const payload = 'javascript:alert(1)';`,
    );
    expect(testErrors).toEqual([]);
  });

  it('blocks modern raw-HTML sinks, dynamic script/plugin elements, unsafe setAttribute, document.domain, wildcard postMessage, and dangerous navigation URLs', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/UnsafeBrowserApiPanel.tsx',
      `
        export function run(el: HTMLElement, target: Window, suffix: string) {
          (el as unknown as { setHTMLUnsafe(html: string): void }).setHTMLUnsafe('<img src=x>');
          (Document as unknown as { parseHTMLUnsafe(html: string): Document }).parseHTMLUnsafe('<p>raw</p>');
          document.createElement('script');
          document.createElement('iframe');
          document.createElement('object');
          document.createElement('embed');
          document.createElement('applet');
          document.createElement('base');
          el.setAttribute('srcdoc', '<p>raw</p>');
          el.setAttribute('onclick', 'alert(1)');
          el.setAttribute('href', 'vbscript:msgbox(1)');
          el.setAttribute('src', \`data:text/html,\${suffix}\`);
          el.setAttribute('href', 'data:text/plain,hello');
          document.domain = 'example.com';
          target.postMessage({ ok: true }, '*');
          target.postMessage({ ok: true }, { targetOrigin: '*' });
          window.location.href = 'data:text/html,<script>alert(1)</script>';
          window.location.assign('data:image/svg+xml,<svg/>');
          location.replace('vbscript:msgbox(1)');
          window.open('data:text/plain,hello', '_blank', 'noopener,noreferrer');
        }
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(messages).toContainEqual(expect.stringContaining('Avoid setHTMLUnsafe()'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid parseHTMLUnsafe()'));
    for (const tag of ['script', 'iframe', 'object', 'embed', 'applet', 'base']) {
      expect(messages).toContainEqual(
        expect.stringContaining(`Avoid document.createElement("${tag}")`),
      );
    }
    expect(messages).toContainEqual(expect.stringContaining('Avoid setAttribute("srcdoc"'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid setAttribute("onclick"'));
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid setAttribute("href", "vbscript:...'),
    );
    expect(messages).toContainEqual(expect.stringContaining('Avoid setAttribute("src", "data:...'));
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid setAttribute("href", "data:...'),
    );
    expect(messages).toContainEqual(expect.stringContaining('Avoid assigning to document.domain'));
    expect(
      messages.filter((message) => message.includes('Avoid postMessage(..., "*")')),
    ).toHaveLength(2);
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid navigating location.href to a data: URL'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid location.assign() with a data: URL'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid location.replace() with a vbscript: URL'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid window.open() with a data: URL'),
    );

    const safeErrors = await lintSnippet(
      'src/features/alerts/SafeBrowserApiPanel.tsx',
      `
        export function runSafe(el: HTMLElement, target: Window, destination: string) {
          const div = document.createElement('div');
          const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
          div.setAttribute('aria-label', 'Summary');
          svg.setAttributeNS('http://www.w3.org/1999/xlink', 'href', '/assets/logo.svg');
          el.setAttribute('href', 'https://pulserelay.pro/docs');
          el.setAttribute('src', '/assets/logo.svg');
          (el as HTMLAnchorElement).href = 'https://pulserelay.pro/docs';
          target.postMessage({ ok: true }, window.location.origin);
          target.postMessage({ ok: true }, { targetOrigin: window.location.origin });
          window.location.assign(destination);
          window.location.href = '/';
          window.open('https://pulserelay.pro/docs', '_blank', 'noopener,noreferrer');
          return svg;
        }
      `,
    );
    expect(safeErrors).toEqual([]);
  });

  it('blocks createElementNS, setAttributeNS, srcdoc/URL property sinks, and parent/top location schemes', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/NamespacedDomSinkPanel.tsx',
      `
        export function badNamespacedSinks(
          frame: HTMLIFrameElement,
          anchor: HTMLAnchorElement,
          form: HTMLFormElement,
          svg: SVGElement,
        ) {
          document.createElementNS('http://www.w3.org/2000/svg', 'script');
          svg.ownerDocument?.createElementNS('http://www.w3.org/1999/xhtml', 'iframe');
          svg.setAttributeNS('http://www.w3.org/1999/xlink', 'xlink:href', 'javascript:alert(1)');
          svg.setAttributeNS(null, 'onload', 'alert(1)');
          frame.setAttributeNS(null, 'srcdoc', '<p>raw</p>');
          frame.srcdoc = '<p>raw</p>';
          anchor.href = 'data:text/html,<svg/>';
          form.action = 'vbscript:msgbox(1)';
          parent.location.href = 'javascript:alert(1)';
          window.top?.location.assign('data:text/html,hi');
          top.location.replace('vbscript:msgbox(1)');
        }
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid document.createElementNS("script")'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid document.createElementNS("iframe")'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid setAttributeNS("xlink:href", "javascript:...'),
    );
    expect(messages).toContainEqual(expect.stringContaining('Avoid setAttributeNS("onload"'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid setAttributeNS("srcdoc"'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid assigning to srcdoc'));
    expect(messages).toContainEqual(expect.stringContaining('Avoid assigning a data: URL to href'));
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid assigning a vbscript: URL to action'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid navigating location.href to a javascript: URL'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid location.assign() with a data: URL'),
    );
    expect(messages).toContainEqual(
      expect.stringContaining('Avoid location.replace() with a vbscript: URL'),
    );
  });

  it('blocks window/globalThis/self.fetch, XMLHttpRequest, navigator.sendBeacon, and document.cookie outside apiClient', async () => {
    const errors = await lintSnippet(
      'src/features/alerts/DirectTransportPanel.tsx',
      `
        export function bypassTransport(frame: HTMLIFrameElement) {
          void window.fetch('/api/state');
          void globalThis.fetch('/api/state');
          void self.fetch('/api/state');
          const xhr1 = new XMLHttpRequest();
          const xhr2 = new window.XMLHttpRequest();
          navigator.sendBeacon('/api/telemetry', 'ok');
          window.navigator.sendBeacon('/api/telemetry', 'ok');
          const rawCookie = document.cookie;
          window.document.cookie = 'pulse_org_id=other; Path=/';
          const frameCookie = frame.contentDocument?.cookie;
          return [xhr1, xhr2, rawCookie, frameCookie];
        }
      `,
    );

    const messages = errors.map((entry) => entry.message);
    expect(
      messages.filter((message) => message.includes('window/globalThis/self.fetch')),
    ).toHaveLength(3);
    expect(messages.filter((message) => message.includes('Avoid XMLHttpRequest'))).toHaveLength(2);
    expect(
      messages.filter((message) => message.includes('Avoid navigator.sendBeacon()')),
    ).toHaveLength(2);
    expect(
      messages.filter((message) => message.includes('Avoid accessing document.cookie directly')),
    ).toHaveLength(3);

    // Docs.tsx stays allowed bare fetch('/docs/...') but still blocks XHR/sendBeacon/window.fetch/document.cookie.
    const docsBypassErrors = await lintSnippet(
      'src/pages/Docs.tsx',
      `
        export function badDocsTransport() {
          void window.fetch('/api/state');
          void document.cookie;
          return new XMLHttpRequest();
        }
      `,
    );
    expect(docsBypassErrors).toHaveLength(3);

    // apiClient.ts remains the sole canonical transport and cookie owner.
    const apiClientTransportErrors = await lintSnippet(
      'src/utils/apiClient.ts',
      `
        export function canonicalTransport() {
          void window.fetch('/api/health');
          void document.cookie;
          return new XMLHttpRequest();
        }
      `,
    );
    expect(apiClientTransportErrors).toEqual([]);
  });

  it('enforces apiClient fetch boundaries across all production source while allowing apiClient and static Docs fetches', async () => {
    for (const filePath of [
      'src/App.tsx',
      'src/pages/ExamplePage.tsx',
      'src/hooks/useExampleData.ts',
      'src/stores/exampleStore.ts',
      'src/utils/exampleHelper.ts',
      'src/contexts/exampleContext.ts',
      'src/routing/exampleRoute.ts',
      'src/api/exampleModule.ts',
    ]) {
      const errors = await lintSnippet(
        filePath,
        `export async function load() { return fetch('/api/state'); }`,
      );
      expect(errors.map((entry) => entry.message)).toContainEqual(
        expect.stringContaining('Use apiFetch or apiFetchJSON from @/utils/apiClient'),
      );
    }

    const docsErrors = await lintSnippet(
      'src/pages/Docs.tsx',
      `export async function loadDoc() { return fetch('/docs/README.md'); }`,
    );
    expect(docsErrors).toEqual([]);

    const apiClientErrors = await lintSnippet(
      'src/utils/apiClient.ts',
      `export async function probe() { return fetch('/api/health'); }`,
    );
    expect(apiClientErrors).toEqual([]);
  });

  it('enforces governed responseUtils JSON parsing and collection guards across API modules with tracked ratchets', async () => {
    const resourceErrors = await lintSnippet(
      'src/api/resources.ts',
      `
        export async function load(response: Response, text: string, items?: string[]) {
          if (response.status === 404) return items ?? [];
          const a = await response.json();
          const b = JSON.parse(text);
          return { a, b };
        }
      `,
    );
    const resourceMessages = resourceErrors.map((entry) => entry.message);
    expect(resourceMessages).toContainEqual(expect.stringContaining('isAPIResponseStatus'));
    expect(resourceMessages).toContainEqual(
      expect.stringContaining('Parse through parseRequiredAPIResponse'),
    );
    expect(resourceMessages).toContainEqual(
      expect.stringContaining('Parse through the shared responseUtils parsers'),
    );
    expect(resourceMessages).toContainEqual(expect.stringContaining('Do not fall back to []'));

    // New API modules also enforce status, parsing, and collection rules by default.
    const newApiErrors = await lintSnippet(
      'src/api/newEndpoint.ts',
      `
        export function normalize(items?: string[]) {
          return Array.isArray(items) ? items : [];
        }
      `,
    );
    expect(newApiErrors.map((entry) => entry.message)).toContainEqual(
      expect.stringContaining('Do not normalize with Array.isArray(x) ? x : []'),
    );

    // Pre-existing collection-ratchet files still enforce status and parsing rules.
    const truenasErrors = await lintSnippet(
      'src/api/truenas.ts',
      `
        export async function load(response: Response, items?: string[]) {
          if (response.status === 404) return items ?? [];
          return response.json();
        }
      `,
    );
    const truenasMessages = truenasErrors.map((entry) => entry.message);
    expect(truenasMessages).toContainEqual(expect.stringContaining('isAPIResponseStatus'));
    expect(truenasMessages).toContainEqual(
      expect.stringContaining('Parse through parseRequiredAPIResponse'),
    );
    expect(truenasMessages).not.toContainEqual(expect.stringContaining('Do not fall back to []'));

    // Pre-existing onboarding.ts remains exempt from raw parsing and collection fallback while keeping status checks.
    const onboardingErrors = await lintSnippet(
      'src/api/onboarding.ts',
      `
        export async function load(response: Response, items?: string[]) {
          if (response.status === 404) return items ?? [];
          return response.json();
        }
      `,
    );
    const onboardingMessages = onboardingErrors.map((entry) => entry.message);
    expect(onboardingMessages).toContainEqual(expect.stringContaining('isAPIResponseStatus'));
    expect(onboardingMessages).not.toContainEqual(
      expect.stringContaining('Parse through parseRequiredAPIResponse'),
    );
    expect(onboardingMessages).not.toContainEqual(
      expect.stringContaining('Do not fall back to []'),
    );
  });
});
