import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesPolicyTable } from '../KubernetesPolicyTable';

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

describe('KubernetesPolicyTable', () => {
  // The API leaves zero counts out, so these are the shapes it really sends.
  it('says a default-deny policy blocks traffic and a tight budget allows no disruption', () => {
    render(() => (
      <KubernetesPolicyTable
        resources={[
          makeResource({
            id: 'default-deny',
            type: 'k8s-network-policy',
            kubernetes: { policyTypes: ['Ingress'] },
          }),
          makeResource({
            id: 'deny-in-dns-out',
            type: 'k8s-network-policy',
            kubernetes: { policyTypes: ['Ingress', 'Egress'], egressRuleCount: 1 },
          }),
          makeResource({
            id: 'tight-budget',
            type: 'k8s-pod-disruption-budget',
            kubernetes: {
              minAvailable: '2',
              desiredHealthy: 2,
              currentHealthy: 2,
              expectedPods: 2,
            },
          }),
          makeResource({
            id: 'roomy-budget',
            type: 'k8s-pod-disruption-budget',
            kubernetes: {
              minAvailable: '2',
              desiredHealthy: 2,
              currentHealthy: 3,
              disruptionsAllowed: 1,
              expectedPods: 3,
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No policy"
        emptyDescription="No policy"
        showToolbar={false}
      />
    ));
    expect(screen.getByText('blocks all ingress')).toBeInTheDocument();
    expect(screen.getByText('blocks all ingress, 1 egress')).toBeInTheDocument();
    expect(screen.getByText('2/2 healthy, 0 disruptions, 2 pods')).toBeInTheDocument();
    expect(screen.getByText('3/2 healthy, 1 disruption, 3 pods')).toBeInTheDocument();
  });

  it('renders Kubernetes policy resources with API-native policy fields', () => {
    render(() => (
      <KubernetesPolicyTable
        resources={[
          makeResource({
            id: 'default-deny',
            type: 'k8s-network-policy',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'NetworkPolicy',
              policyTypes: ['Ingress', 'Egress'],
              ingressRuleCount: 1,
              egressRuleCount: 2,
            },
            tags: ['tier:backend'],
          }),
          makeResource({
            id: 'checkout-budget',
            type: 'k8s-pod-disruption-budget',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'PodDisruptionBudget',
              minAvailable: '1',
              desiredHealthy: 2,
              currentHealthy: 1,
              disruptionsAllowed: 0,
              expectedPods: 3,
            },
          }),
          makeResource({
            id: 'apps-quota',
            type: 'k8s-resource-quota',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'ResourceQuota',
              hard: {
                pods: '80',
                'requests.cpu': '24',
                'requests.memory': '96Gi',
              },
              used: {
                pods: '34',
                'requests.cpu': '11',
                'requests.memory': '42Gi',
              },
            },
          }),
          makeResource({
            id: 'apps-limits',
            type: 'k8s-limit-range',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'LimitRange',
              limitTypes: ['Container', 'Pod'],
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No policy"
        emptyDescription="No policy"
        showToolbar={false}
      />
    ));

    expect(screen.getByText('Policy shape')).toBeInTheDocument();
    expect(screen.getByText('Spec / limits')).toBeInTheDocument();
    expect(screen.getByText('Observed state')).toBeInTheDocument();
    expect(screen.getByText('NetworkPolicy')).toBeInTheDocument();
    expect(screen.getByText('Ingress, Egress policy')).toBeInTheDocument();
    expect(screen.getByText('1 ingress, 2 egress')).toBeInTheDocument();
    expect(screen.getByText('PodDisruptionBudget')).toBeInTheDocument();
    expect(screen.getByText('min 1')).toBeInTheDocument();
    expect(screen.getByText('1/2 healthy, 0 disruptions, 3 pods')).toBeInTheDocument();
    expect(screen.getByText('ResourceQuota')).toBeInTheDocument();
    expect(screen.getByText('3 hard limits')).toBeInTheDocument();
    expect(screen.getByText(/pods 34\/80/)).toBeInTheDocument();
    expect(screen.getByText('LimitRange')).toBeInTheDocument();
    expect(screen.getByText('Container, Pod')).toBeInTheDocument();
  });
  it('opens a ResourceQuota as a record with every limit in full', () => {
    render(() => (
      <KubernetesPolicyTable
        resources={[
          makeResource({
            id: 'apps-quota',
            type: 'k8s-resource-quota',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              resourceKind: 'ResourceQuota',
              hard: { pods: '80', 'requests.cpu': '24', 'requests.memory': '96Gi' },
              used: { pods: '34', 'requests.cpu': '11', 'requests.memory': '42Gi' },
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No policy"
        emptyDescription="No policy"
        showToolbar={false}
      />
    ));

    const disclosure = screen.getByRole('button', { name: 'Expand details for apps-quota' });
    fireEvent.click(disclosure);
    const panel = document.querySelector<HTMLElement>('[data-testid="kubernetes-policy-detail"]')!;
    const detail = within(panel);
    expect(disclosure).toHaveAttribute('aria-controls', 'kubernetes-policy-drawer-apps-quota');
    expect(detail.getByRole('heading', { name: 'apps-quota' })).toBeInTheDocument();
    expect(detail.getByText('ResourceQuota')).toBeInTheDocument();
    expect(detail.getByText('34 of 80')).toBeInTheDocument();
    expect(detail.getByText('requests.memory')).toBeInTheDocument();
    expect(detail.getByText('42Gi of 96Gi')).toBeInTheDocument();
    expect(detail.queryByRole('tab', { name: 'Manage' })).toBeNull();

    fireEvent.click(detail.getByRole('button', { name: 'Collapse apps-quota details' }));
    expect(document.querySelector('[data-testid="kubernetes-policy-detail"]')).toBeNull();
  });

  it('distinguishes unreported quota usage and limits from an observed zero', () => {
    const [used, setUsed] = createSignal<Record<string, string>>({ configmaps: '0', secrets: '7' });
    render(() => (
      <KubernetesPolicyTable
        resources={[
          makeResource({
            id: 'partial-quota',
            type: 'k8s-resource-quota',
            kubernetes: {
              namespace: 'apps',
              hard: { configmaps: '20', pods: '80' },
              used: used(),
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No policy"
        emptyDescription="No policy"
        showToolbar={false}
      />
    ));

    const disclosure = screen.getByRole('button', { name: 'Expand details for partial-quota' });
    const row = within(disclosure.closest('tr')!);
    expect(row.getByText('2 hard limits')).toBeInTheDocument();
    expect(row.getByText(/configmaps 0\/20, pods unknown\/80/)).toBeInTheDocument();
    fireEvent.click(disclosure);
    const detail = within(screen.getByTestId('kubernetes-policy-detail'));
    expect(detail.getByText('0 of 20')).toBeInTheDocument();
    expect(detail.getByText('Usage not reported · limit 80')).toBeInTheDocument();
    expect(detail.getByText('7 used · limit not reported')).toBeInTheDocument();

    setUsed({ ...used(), pods: '0' });
    expect(row.getByText(/pods 0\/80/)).toBeInTheDocument();
    expect(detail.getByText('0 of 80')).toBeInTheDocument();
    expect(detail.queryByText('Usage not reported · limit 80')).not.toBeInTheDocument();
  });

  it('surfaces stale readings on policy rows and inside expanded policy drawers', () => {
    const staleSource = {
      kubernetes: {
        status: 'stale',
        lastSeen: '2026-11-26T10:00:00Z',
        error: 'agent disconnected',
      },
    };
    const { container } = render(() => (
      <KubernetesPolicyTable
        resources={[
          makeResource({
            id: 'fresh-netpol',
            type: 'k8s-network-policy',
            status: 'online',
            kubernetes: {
              clusterName: 'prod',
              namespace: 'apps',
              policyTypes: ['Ingress'],
              ingressRuleCount: 1,
            },
          }),
          makeResource({
            id: 'stale-quota',
            type: 'k8s-resource-quota',
            status: 'online',
            sourceStatus: staleSource,
            kubernetes: {
              clusterName: 'edge',
              namespace: 'apps',
              hard: { pods: '40' },
              used: { pods: '12' },
            },
          }),
        ]}
        emptyIcon={<span />}
        emptyTitle="No policy"
        emptyDescription="No policy"
        showToolbar={false}
      />
    ));

    const freshRow = container.querySelector('[data-kubernetes-policy-row="fresh-netpol"]');
    expect(freshRow?.querySelector('[title="Online"]')).toHaveClass('bg-emerald-500');
    expect(freshRow?.querySelector('[data-kubernetes-stale="policy"]')).toBeNull();

    const staleRow = container.querySelector('[data-kubernetes-policy-row="stale-quota"]');
    expect(staleRow?.querySelector('[title="Stale data"]')).toHaveClass('bg-amber-500');
    expect(staleRow?.querySelector('[data-kubernetes-stale="policy"]')).toHaveTextContent(
      'Stale data',
    );

    fireEvent.click(staleRow as HTMLElement);
    const panel = container.querySelector<HTMLElement>('[data-testid="kubernetes-policy-detail"]')!;
    const notice = within(panel).getByTestId('kubernetes-stale-readings-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('agent disconnected');
    expect(within(panel).getByText('12 of 40')).toBeInTheDocument();
  });
});
