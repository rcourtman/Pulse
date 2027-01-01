import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { createGuideFixture } from './guideFixture';

const frontendRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');
const repoRoot = path.resolve(frontendRoot, '..');
const readDoc = (name: string) => readFileSync(path.join(repoRoot, 'docs', `${name}.md`), 'utf8');
const guide = readDoc('KUBERNETES');
type Rule = { apiGroups: string[]; resources: string[]; verbs: string[] };
type Role = { rules: Rule[] };

const SERVICE_ACCOUNT = `apiVersion: v1
kind: ServiceAccount
metadata:
  name: pulse-agent
  namespace: pulse
`;
const ROLE_BINDING = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: pulse-agent-read
subjects:
  - kind: ServiceAccount
    name: pulse-agent
    namespace: pulse
roleRef:
  kind: ClusterRole
  name: pulse-agent-read
  apiGroup: rbac.authorization.k8s.io`;
const ROLE_HEADER = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: pulse-agent-read
rules:
`;
const ROLE_RULE = / {2}- apiGroups: (\[.*\])\n {4}resources: (\[.*\])\n {4}verbs: (\[.*\])\n/y;

// The recipe's lists are JSON, so read the copied role without a YAML library.
// Any line outside this exact layout throws instead of being skipped.
function readRole(document: string): Role {
  if (!document.startsWith(ROLE_HEADER)) throw new Error('Unexpected ClusterRole header');
  const body = document.slice(ROLE_HEADER.length).replace(/^ *#.*\n/gm, '');
  const rules: Rule[] = [];
  let offset = 0;
  while (offset < body.length) {
    ROLE_RULE.lastIndex = offset;
    const match = ROLE_RULE.exec(body);
    if (!match) throw new Error(`Unreadable ClusterRole rule: ${body.slice(offset)}`);
    const [apiGroups, resources, verbs] = match.slice(1).map((list) => JSON.parse(list));
    rules.push({ apiGroups, resources, verbs });
    offset = ROLE_RULE.lastIndex;
  }
  return { rules };
}

function isMetricsRule(rule: Rule) {
  // Kubernetes API groups are complete array values, not URL substrings.
  return rule.apiGroups.some((group) => group === 'metrics.k8s.io');
}

function canReadMetrics(role: Role, resource: string) {
  return role.rules.some(
    (rule) =>
      isMetricsRule(rule) && rule.resources.includes(resource) && rule.verbs.includes('list'),
  );
}

const articleFor = createGuideFixture(readDoc);

describe('Kubernetes credential setup and diagnosis', () => {
  it.each([
    { apiGroups: ['metrics.k8s.io'] },
    { apiGroups: ['apps', 'metrics.k8s.io'] },
    { apiGroups: ['metrics.k8s.io', 'apps'] },
  ])('matches a complete metrics API group in $apiGroups', ({ apiGroups }) => {
    const rule = { apiGroups, resources: ['nodes', 'pods'], verbs: ['get', 'list'] };
    const role = { kind: 'ClusterRole', rules: [rule] };
    expect(isMetricsRule(rule)).toBe(true);
    for (const resource of ['nodes', 'pods']) {
      expect(canReadMetrics(role, resource), resource).toBe(true);
    }
  });

  it.each([
    { apiGroups: [] },
    { apiGroups: ['apps'] },
    { apiGroups: ['metrics.k8s.io.example'] },
    { apiGroups: ['other.metrics.k8s.io'] },
    { apiGroups: ['https://metrics.k8s.io'] },
    { apiGroups: ['metrics.k8s.io/v1beta1'] },
    { apiGroups: ['Metrics.k8s.io'] },
    { apiGroups: ['apps', 'metrics.k8s.io '] },
  ])('rejects non-matching metrics API groups in $apiGroups', ({ apiGroups }) => {
    const rule = { apiGroups, resources: ['nodes', 'pods'], verbs: ['get', 'list'] };
    const role = { kind: 'ClusterRole', rules: [rule] };
    expect(isMetricsRule(rule)).toBe(false);
    for (const resource of ['nodes', 'pods']) {
      expect(canReadMetrics(role, resource), resource).toBe(false);
    }
  });

  it('keeps both copied credential recipes intact and distinct from deployment', () => {
    const article = articleFor('KUBERNETES');
    const recipes = [...article.querySelectorAll('pre code')].map((code) => code.textContent!);
    const preparation = recipes.find((text) => text.includes('vi "$token_file"'))!;
    const provisioning = recipes.find((text) => text.includes('--from-file=PULSE_TOKEN='))!;
    for (const recipe of [preparation, provisioning]) {
      expect(recipe).toContain('[ -L "$token_file" ]');
      expect(recipe).toContain('umask 077');
      expect(recipe).toContain('chmod 600 "$token_file"');
    }
    expect(preparation).toContain('set -eu');
    expect(provisioning).toContain('set -euo pipefail');
    expect(provisioning).toContain('[ ! -s "$token_file" ]');
    const text = article.textContent!.replace(/\s+/g, ' ');
    expect(text).toContain('Stop if preparation or the editor fails');
    expect(text).toContain('Existing token contents are preserved');
    expect(text).toContain('provisioning operation that can change cluster state');
    expect(text).toContain('not a diagnostic for a missing reading');
  });

  it('shows four failure paths without promoting pods or tokens for diagnosis', () => {
    const article = articleFor('KUBERNETES');
    const heading = article.querySelector('[id="4-troubleshooting"]')!;
    expect(heading).not.toBeNull();
    // The production renderer wraps tables in a horizontal scroll container.
    let container = heading.nextElementSibling;
    let table: Element | null = null;
    while (container && !table) {
      table = container.matches('table') ? container : container.querySelector('table');
      container = container.nextElementSibling;
    }
    expect(table).not.toBeNull();
    const rows = [...table!.querySelectorAll('tbody tr')];
    expect(rows).toHaveLength(4);
    expect(rows.map((row) => row.firstElementChild!.textContent)).toEqual([
      'Pulse rejects reporting with HTTP 401/403',
      'Kubernetes API reports Forbidden',
      'Inventory appears but CPU/memory usage is absent',
      'Connection refused or TLS validation fails',
    ]);
    const text = table!.textContent!.replace(/\s+/g, ' ');
    expect(text).toContain('does not grant Kubernetes API permissions');
    expect(text).toContain('Do not add cluster-admin');
    expect(text).toContain('missing usage is not zero');
    expect(text).toContain('retain certificate verification');
    expect(article.textContent).not.toContain('Ensure securityContext.privileged: true');
  });

  // Each complete destination guide gets the existing per-case timeout.
  // Keep both links and their real heading assertions, not excerpts or mocks.
  it.each([
    ['UNIFIED_AGENT', 'agent-lookup-returns-http-401-or-403'],
    ['TROUBLESHOOTING', 'collect-diagnostics-safely'],
  ])('routes authentication and private evidence to %s#%s', (name, anchor) => {
    const article = articleFor('KUBERNETES');
    expect(article.querySelector(`a[href="/docs/${name}#${anchor}"]`)).not.toBeNull();
    expect(articleFor(name).querySelector(`#${anchor}`)).not.toBeNull();
  });

  it('keeps the credential and diagnostic evidence boundary beside the setup guidance', () => {
    expect(articleFor('KUBERNETES').textContent!.replace(/\s+/g, ' ')).toContain(
      'Keep tokens, Secret YAML, kubeconfigs, Helm values, pod environments and full logs private',
    );
  });

  it('copies the metrics read role and binds it to the actual agent service account', () => {
    const article = articleFor('KUBERNETES');
    const block = [...article.querySelectorAll('pre code')].find((code) =>
      code.textContent?.includes('kind: ClusterRole\n'),
    )!.textContent!;
    const documents = block.split(/^---\n/m);
    expect(documents).toHaveLength(3);
    expect(documents[0]).toBe(SERVICE_ACCOUNT);
    expect(documents[2].trimEnd()).toBe(ROLE_BINDING);
    const role = readRole(documents[1]);
    for (const resource of ['nodes', 'pods']) {
      expect(canReadMetrics(role, resource), resource).toBe(true);
    }
    expect(role.rules.find(isMetricsRule)).toEqual({
      apiGroups: ['metrics.k8s.io'],
      resources: ['nodes', 'pods'],
      verbs: ['get', 'list'],
    });
    for (const rule of role.rules) {
      expect(rule.verbs.every((verb) => ['get', 'list', 'watch'].includes(verb))).toBe(true);
      expect(
        rule.resources.some((resource) =>
          ['*', 'secrets', 'nodes/proxy', 'pods/exec'].includes(resource),
        ),
      ).toBe(false);
      expect(rule.apiGroups).not.toContain('*');
    }
    // Missing metrics group, wrong resource, and get-only all deny the actual
    // list requests; these controls would catch the predecessor's recipe.
    for (const changed of [
      block.replace('["metrics.k8s.io"]', '["other.example"]'),
      block.replace(
        'apiGroups: ["metrics.k8s.io"]\n    resources: ["nodes", "pods"]',
        'apiGroups: ["metrics.k8s.io"]\n    resources: ["nodes"]',
      ),
      block.replace('verbs: ["get", "list"]', 'verbs: ["get"]'),
    ]) {
      expect(changed).not.toBe(block);
      const changedRole = readRole(changed.split(/^---\n/m)[1]);
      expect(['nodes', 'pods'].every((resource) => canReadMetrics(changedRole, resource))).toBe(
        false,
      );
    }
  });

  it('keeps API usage, optional host identity and incomplete collection distinct', () => {
    const article = articleFor('KUBERNETES');
    const text = article.textContent!.replace(/\s+/g, ' ');
    for (const boundary of [
      'It does not require host mounts or privileged mode',
      'not a complete role for every Kubernetes tab',
      'These permissions do not install a metrics provider',
      'missing usage is not measured zero',
      'grants no Secret reads, nodes/proxy, writes or workload execution',
      'network and ephemeral-storage usage',
      'Its shared PULSE_AGENT_ID is not an identity for every host',
      'distinct, stable identity for each node',
      'preserve the current IDs, credentials and state',
      'Read-only host mounts do not remove the security exposure of a privileged pod',
    ])
      expect(text, boundary).toContain(boundary);
    const recipes = [...article.querySelectorAll('pre code')].map((code) => code.textContent!);
    expect(
      recipes.some((recipe) => recipe.includes('privileged: true') || recipe.includes('hostPath:')),
    ).toBe(false);
    for (const anchor of ['rbac', 'add-host-metrics-optional', '4-troubleshooting']) {
      expect(article.querySelector(`a[href="#${anchor}"]`)).not.toBeNull();
      expect(article.querySelector(`[id="${anchor}"]`)).not.toBeNull();
    }
    for (const anchor of ['configuration', 'duplicate-agents']) {
      expect(article.querySelector(`a[href="/docs/UNIFIED_AGENT#${anchor}"]`)).not.toBeNull();
      expect(articleFor('UNIFIED_AGENT').querySelector(`[id="${anchor}"]`)).not.toBeNull();
    }
  });

  it('ships the exact canonical guide with the scoped role and existing private-file recipes', () => {
    expect(readFileSync(path.join(frontendRoot, 'public/docs/KUBERNETES.md'), 'utf8')).toBe(guide);
  });
});
