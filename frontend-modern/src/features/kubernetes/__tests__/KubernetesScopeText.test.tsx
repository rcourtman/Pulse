import { cleanup, render } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import type { Resource } from '@/types/resource';
import { KubernetesScopeText } from '../KubernetesScopeText';

const podIn = (clusterName: string, namespace?: string): Resource => ({
  id: 'pod',
  name: 'checkout',
  displayName: 'checkout',
  platformId: clusterName,
  platformType: 'kubernetes',
  sourceType: 'agent',
  sources: ['kubernetes'],
  status: 'online',
  type: 'pod',
  lastSeen: 1_700_000_000_000,
  kubernetes: { clusterId: clusterName, clusterName, namespace },
});

const renderScope = (resource: Resource, singleCluster = false) => {
  const { container } = render(() => (
    <KubernetesScopeText resource={resource} singleCluster={singleCluster} />
  ));
  return container.querySelector<HTMLElement>('[data-kubernetes-scope]')!;
};

afterEach(cleanup);

describe('KubernetesScopeText', () => {
  it('shortens a long cluster name before the namespace, but never to nothing', () => {
    const scope = renderScope(podIn('Production EU', 'services'));
    expect(scope).toHaveTextContent('Production EU/services');
    expect(scope).toHaveAttribute('title', 'Production EU/services');
    const [cluster, namespace] = [...scope.children];
    expect(cluster).toHaveTextContent('Production EU');
    expect(cluster).toHaveClass('truncate', 'shrink-[1000]', 'min-w-[5ch]');
    expect(namespace).toHaveTextContent('/services');
    expect(namespace).toHaveClass('truncate');
    expect(namespace).not.toHaveClass('shrink-[1000]');
  });

  it('leaves a short cluster name whole, with no gap before the namespace', () => {
    const [cluster] = [...renderScope(podIn('lab', 'services')).children];
    expect(cluster).toHaveClass('shrink-0');
    expect(cluster).not.toHaveClass('min-w-[5ch]');
  });

  it('shows the cluster alone for a record without a namespace', () => {
    const scope = renderScope(podIn('Production EU'));
    expect(scope.children).toHaveLength(1);
    expect(scope).toHaveTextContent('Production EU');
  });

  it('shows only the namespace when one cluster is in view, and says the full scope', () => {
    const scope = renderScope(podIn('Production EU', 'services'), true);
    expect(scope.querySelector('[aria-hidden="true"]')).toHaveTextContent('services');
    expect(scope.querySelector('.sr-only')).toHaveTextContent('Production EU/services');
  });
});
