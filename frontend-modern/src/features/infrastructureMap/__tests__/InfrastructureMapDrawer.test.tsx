import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { InfrastructureMapDrawer } from '../InfrastructureMapDrawer';
import type { ServiceDiagram } from '../infrastructureMapServices';

const emptyDiagram = (): ServiceDiagram => ({
  gateways: [],
  hostFrames: [],
  groups: [],
  links: [],
  serviceCount: 0,
  networks: [],
  exposed: [],
  estateTrafficBytes: 0,
  hasLinkSpeeds: false,
});

describe('InfrastructureMapDrawer', () => {
  afterEach(cleanup);

  it('distinguishes genuinely empty network views from search misses in the all-networks drawer', () => {
    const onClose = vi.fn();
    render(() => (
      <InfrastructureMapDrawer
        target={{ kind: 'all-networks' }}
        diagram={emptyDiagram()}
        activeNetworkId={null}
        hrefForResourceId={() => null}
        onSelectTarget={() => {}}
        onFilterByNetwork={() => {}}
        onClose={onClose}
      />
    ));

    expect(screen.getByText('No networks reported in this view.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear search' })).not.toBeInTheDocument();

    const search = screen.getByTestId('infrastructure-map-drawer-search') as HTMLInputElement;
    fireEvent.input(search, { target: { value: 'vlan-99' } });
    expect(screen.getByText('No networks match your search.')).toBeInTheDocument();
    const clearButton = screen.getByRole('button', { name: 'Clear search' });
    fireEvent.click(clearButton);
    expect(search.value).toBe('');
    expect(screen.getByText('No networks reported in this view.')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });
});
