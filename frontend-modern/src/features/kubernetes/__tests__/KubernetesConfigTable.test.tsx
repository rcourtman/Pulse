import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesConfigTable } from '../KubernetesConfigTable';

const makeResource = ({
  id,
  type,
  ...overrides
}: Partial<Resource> & Pick<Resource, 'id' | 'type'>): Resource => ({
  id,
  name: id,
  displayName: id,
  platformId: 'cluster-1',
  platformType: 'kubernetes',
  sourceType: 'agent',
  sources: ['kubernetes'],
  status: 'online',
  type,
  lastSeen: 1_700_000_000_000,
  ...overrides,
});

afterEach(() => {
  cleanup();
});

describe('KubernetesConfigTable', () => {
  it('renders API-native config fields without exposing metadata-only payload keys', () => {
    render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'payments',
            type: 'k8s-namespace',
            kubernetes: {
              clusterId: 'cluster-1',
              resourceKind: 'Namespace',
              phase: 'Terminating',
            },
            tags: ['team:payments'],
          }),
          makeResource({
            id: 'api-config',
            type: 'k8s-configmap',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              resourceKind: 'ConfigMap',
              dataKeys: ['app.yaml'],
              binaryDataKeys: ['logo.png'],
              immutable: true,
              metadataOnly: true,
            },
          }),
          makeResource({
            id: 'api-secret',
            type: 'k8s-secret',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              resourceKind: 'Secret',
              secretType: 'Opaque',
              dataKeys: ['db-password'],
              immutable: true,
              metadataOnly: true,
            },
          }),
          makeResource({
            id: 'checkout',
            type: 'k8s-serviceaccount',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              resourceKind: 'ServiceAccount',
              automountServiceAccountToken: false,
              secretCount: 2,
              imagePullSecrets: ['registry-pull'],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No config"
        emptyDescription="No config"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Lifecycle / trust')).toBeInTheDocument();
    expect(screen.getByText('Data shape')).toBeInTheDocument();
    expect(screen.getByText('Token refs')).toBeInTheDocument();
    expect(screen.getByText('Terminating')).toBeInTheDocument();
    expect(screen.getByText('Metadata-only · Immutable')).toBeInTheDocument();
    expect(screen.getByText('Metadata-only · Opaque · Immutable')).toBeInTheDocument();
    expect(screen.getAllByText('Payload omitted')).toHaveLength(2);
    expect(screen.getByText('No auto token')).toBeInTheDocument();
    expect(screen.getByText('2 secrets · pull: registry-pull')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('app.yaml');
    expect(document.body.textContent).not.toContain('logo.png');
    expect(document.body.textContent).not.toContain('db-password');
    expect(document.body.textContent).not.toContain('Mutable');
  });

  it('renders RBAC Role / ClusterRole / RoleBinding / ClusterRoleBinding inventory', () => {
    render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'role-checkout',
            type: 'k8s-role',
            name: 'checkout-api-runtime',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              resourceKind: 'Role',
              ruleCount: 4,
            },
          }),
          makeResource({
            id: 'clusterrole-mon',
            type: 'k8s-cluster-role',
            name: 'pulse-demo-monitoring',
            kubernetes: {
              clusterId: 'cluster-1',
              resourceKind: 'ClusterRole',
              ruleCount: 12,
              aggregationLabels: { 'rbac.authorization.k8s.io/aggregate-to-admin': 'true' },
            },
          }),
          makeResource({
            id: 'rb-checkout',
            type: 'k8s-role-binding',
            name: 'checkout-api-runtime',
            kubernetes: {
              clusterId: 'cluster-1',
              namespace: 'apps',
              resourceKind: 'RoleBinding',
              roleKind: 'Role',
              roleName: 'checkout-api-runtime',
              subjectCount: 2,
              subjectKinds: ['Group', 'ServiceAccount'],
            },
          }),
          makeResource({
            id: 'crb-mon',
            type: 'k8s-cluster-role-binding',
            name: 'pulse-demo-monitoring',
            kubernetes: {
              clusterId: 'cluster-1',
              resourceKind: 'ClusterRoleBinding',
              roleKind: 'ClusterRole',
              roleName: 'pulse-demo-monitoring',
              subjectCount: 3,
              subjectKinds: ['Group', 'ServiceAccount', 'User'],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No RBAC"
        emptyDescription="No RBAC"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Role')).toBeInTheDocument();
    expect(screen.getByText('ClusterRole')).toBeInTheDocument();
    expect(screen.getByText('RoleBinding')).toBeInTheDocument();
    expect(screen.getByText('ClusterRoleBinding')).toBeInTheDocument();
    expect(screen.getByText('4 rules')).toBeInTheDocument();
    expect(screen.getByText('12 rules · Aggregated')).toBeInTheDocument();
    expect(screen.getByText('Role/checkout-api-runtime')).toBeInTheDocument();
    expect(screen.getByText('ClusterRole/pulse-demo-monitoring')).toBeInTheDocument();
    expect(screen.getByText('2 subjects · Group, ServiceAccount')).toBeInTheDocument();
    expect(screen.getByText('3 subjects · Group, ServiceAccount +1')).toBeInTheDocument();
  });
  it('opens a Secret as a record that never names its keys', () => {
    render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'api-secret',
            type: 'k8s-secret',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'Secret',
              secretType: 'Opaque',
              dataKeys: ['db-password'],
              immutable: true,
            },
            tags: ['team:payments'],
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No config"
        emptyDescription="No config"
        showToolbar={false}
      />
    ));

    const disclosure = screen.getByRole('button', { name: 'Expand details for api-secret' });
    fireEvent.click(disclosure);
    const panel = document.querySelector<HTMLElement>('[data-testid="kubernetes-config-detail"]')!;
    const detail = within(panel);
    expect(disclosure).toHaveAttribute('aria-controls', 'kubernetes-config-drawer-api-secret');
    expect(detail.getByRole('heading', { name: 'api-secret' })).toBeInTheDocument();
    expect(detail.getByText('Opaque')).toBeInTheDocument();
    expect(detail.getByText('1 data key')).toBeInTheDocument();
    expect(detail.getByText('prod')).toBeInTheDocument();
    expect(detail.getByText('team:payments')).toBeInTheDocument();
    expect(panel.textContent).not.toContain('db-password');
    // A record, not a monitored object: no Manage tab.
    expect(detail.queryByRole('tab', { name: 'Manage' })).toBeNull();
  });

  it('opens an RBAC binding as a record of the role and subjects it binds', () => {
    render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'rb-checkout',
            type: 'k8s-role-binding',
            name: 'checkout-api-runtime',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'RoleBinding',
              roleKind: 'Role',
              roleName: 'checkout-api-runtime',
              subjectCount: 2,
              subjectKinds: ['Group', 'ServiceAccount'],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No RBAC"
        emptyDescription="No RBAC"
        showToolbar={false}
      />
    ));

    fireEvent.click(document.querySelector('[data-kubernetes-config-row="rb-checkout"]')!);
    const detail = within(
      document.querySelector<HTMLElement>('[data-testid="kubernetes-config-detail"]')!,
    );
    expect(detail.getByText('RoleBinding')).toBeInTheDocument();
    expect(detail.getByText('2 subjects')).toBeInTheDocument();
    expect(detail.getByText('Group, ServiceAccount')).toBeInTheDocument();
  });
  it('collapses ConfigMaps, Secrets, accounts and roles behind an expandable summary strip', () => {
    const routine = Array.from({ length: 6 }, (_, idx) =>
      makeResource({
        id: `cm-${idx}`,
        name: `routine-config-${idx}`,
        type: idx % 2 === 0 ? 'k8s-configmap' : 'k8s-secret',
        status: 'online',
        kubernetes: {
          clusterId: 'cluster-1',
          namespace: 'apps',
          resourceKind: idx % 2 === 0 ? 'ConfigMap' : 'Secret',
          metadataOnly: true,
        },
      }),
    );
    const clusterRole = makeResource({
      id: 'role-view',
      name: 'view',
      type: 'k8s-cluster-role',
      status: 'online',
      kubernetes: { clusterId: 'cluster-1', resourceKind: 'ClusterRole', ruleCount: 12 },
    });
    const ns = makeResource({
      id: 'ns-prod',
      name: 'prod',
      type: 'k8s-namespace',
      status: 'online',
      kubernetes: { clusterId: 'cluster-1', resourceKind: 'Namespace', phase: 'Active' },
    });

    render(() => (
      <KubernetesConfigTable
        resources={[ns, ...routine, clusterRole]}
        emptyIcon={<span />}
        emptyTitle="No config"
        emptyDescription="No config"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('ns-prod')).toBeInTheDocument();
    expect(screen.queryByText('cm-0')).toBeNull();
    expect(screen.queryByText('role-view')).toBeNull();
    expect(
      screen.getByText('Hiding 3 ConfigMaps, 3 Secrets, 1 account, role or binding.'),
    ).toBeInTheDocument();
    const showAllBtn = screen.getByRole('button', { name: 'Show all 7' });
    expect(showAllBtn).toBeInTheDocument();
    expect(showAllBtn).toHaveClass(
      'text-blue-700',
      'dark:text-blue-300',
      'focus-visible:outline-blue-500',
      'min-h-11',
    );
    expect(showAllBtn).not.toHaveClass('text-primary');

    fireEvent.click(showAllBtn);
    expect(screen.getByText('cm-0')).toBeInTheDocument();
    expect(screen.getByText('role-view')).toBeInTheDocument();
    const hideBtn = screen.getByRole('button', { name: 'Hide them' });
    expect(hideBtn).toBeInTheDocument();
    expect(hideBtn).toHaveClass('text-blue-700', 'dark:text-blue-300', 'min-h-11');
  });

  it('recovers from zero-match standalone search and category filters and allocates full phone column widths', () => {
    const { container } = render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'ns-apps',
            name: 'apps',
            type: 'k8s-namespace',
            kubernetes: { clusterId: 'cluster-1', resourceKind: 'Namespace', phase: 'Active' },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No config"
        emptyDescription="No config"
        showToolbar={true}
      />
    ));

    const headers = Array.from(container.querySelectorAll('thead th'));
    expect(headers.find((th) => th.textContent?.includes('Kind'))).toHaveClass(
      'platform-table-mobile-w-25',
    );
    expect(headers.find((th) => th.textContent?.includes('Data'))).toHaveClass(
      'platform-table-mobile-w-20',
    );

    fireEvent.click(screen.getByRole('button', { name: /Access/ }));
    expect(screen.getByText('No config resources match current filters')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(container.querySelector('[data-kubernetes-config-row="ns-apps"]')).toBeInTheDocument();
  });

  it('surfaces stale readings on config rows and inside expanded record drawers', () => {
    const staleSource = {
      kubernetes: {
        status: 'stale',
        lastSeen: '2026-11-26T10:00:00Z',
        error: 'kube-apiserver unreachable',
      },
    };
    const { container } = render(() => (
      <KubernetesConfigTable
        resources={[
          makeResource({
            id: 'fresh-sa',
            type: 'k8s-serviceaccount',
            status: 'online',
            kubernetes: { clusterName: 'prod', namespace: 'apps', resourceKind: 'ServiceAccount' },
          }),
          makeResource({
            id: 'stale-secret',
            type: 'k8s-secret',
            status: 'online',
            sourceStatus: staleSource,
            kubernetes: {
              clusterName: 'edge',
              namespace: 'apps',
              resourceKind: 'Secret',
              secretType: 'Opaque',
              dataKeys: ['token'],
              metadataOnly: true,
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No config"
        emptyDescription="No config"
        showToolbar={false}
      />
    ));

    const freshRow = container.querySelector('[data-kubernetes-config-row="fresh-sa"]');
    expect(freshRow?.querySelector('[title="Online"]')).toHaveClass('bg-emerald-500');
    expect(freshRow?.querySelector('[data-kubernetes-stale="config"]')).toBeNull();

    const staleRow = container.querySelector('[data-kubernetes-config-row="stale-secret"]');
    expect(staleRow?.querySelector('[title="Stale data"]')).toHaveClass('bg-amber-500');
    expect(staleRow?.querySelector('[data-kubernetes-stale="config"]')).toHaveTextContent(
      'Stale data',
    );

    fireEvent.click(staleRow as HTMLElement);
    const panel = container.querySelector<HTMLElement>('[data-testid="kubernetes-config-detail"]')!;
    const notice = within(panel).getByTestId('kubernetes-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('kube-apiserver unreachable');
    expect(panel.textContent).not.toContain('token');
  });
});
