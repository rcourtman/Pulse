import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ThresholdsTableProxmoxVMMemorySection } from '@/components/Alerts/ThresholdsTableProxmoxVMMemorySection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

function renderSection(names: string[], initial = false, canWrite = true) {
  const [included, setIncluded] = createSignal(initial);
  const setHasUnsavedChanges = vi.fn();
  const props = {
    state: { cachedMemoryVMNames: () => names },
    tableProps: {
      disableAllGuests: () => false,
      vmMemoryAlertsIncludeCache: included,
      setVmMemoryAlertsIncludeCache: setIncluded,
      setHasUnsavedChanges,
      canWritePolicy: () => canWrite,
    },
  } as unknown as ThresholdsTableSectionProps;
  const utils = render(() => <ThresholdsTableProxmoxVMMemorySection {...props} />);
  return { ...utils, included, setHasUnsavedChanges };
}

afterEach(cleanup);

describe('ThresholdsTableProxmoxVMMemorySection', () => {
  it('shows nothing when no VM is affected and the choice is off', () => {
    const { container } = renderSection([]);
    expect(container.textContent).toBe('');
  });

  it('names the affected VMs and lets the user keep their alerts', () => {
    const { container, included, setHasUnsavedChanges } = renderSection([
      'app',
      'db',
      'mail',
      'web',
      'x',
    ]);
    expect(screen.getByText('5 VMs send no memory alerts')).toBeInTheDocument();
    expect(container.textContent).toContain('as used for app, db, mail and 2 more.');
    fireEvent.click(screen.getByRole('button', { name: '2 more' }));
    expect(container.textContent).toContain('as used for app, db, mail, web and x.');
    fireEvent.click(screen.getByRole('button', { name: "Alert on Proxmox's reading" }));
    expect(included()).toBe(true);
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    expect(screen.getByText('VM memory alerts include cached memory')).toBeInTheDocument();
  });

  it('links the guide section on high guest memory', () => {
    renderSection(['app']);
    fireEvent.click(screen.getByRole('button', { name: 'Help: VM memory alerts' }));
    expect(screen.getByRole('link', { name: 'Learn more' })).toHaveAttribute(
      'href',
      '/docs/TROUBLESHOOTING#guest-memory-is-high-but-available-memory-is-plentiful',
    );
  });

  it('stays visible while the choice is on, so it can be turned off', () => {
    renderSection([], true);
    expect(screen.getByRole('button', { name: "Alert on Proxmox's reading" })).toBeInTheDocument();
  });

  it('cannot be changed by a read-only user', () => {
    const { container, included } = renderSection(['app', 'db'], false, false);
    expect(container.textContent).toContain('as used for app and db.');
    fireEvent.click(screen.getByRole('button', { name: "Alert on Proxmox's reading" }));
    expect(included()).toBe(false);
  });
});
