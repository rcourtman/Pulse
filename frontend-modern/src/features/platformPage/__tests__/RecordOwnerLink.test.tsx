import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, describe, expect, it } from 'vitest';

import { RecordOwnerLink, buildRecordOwnerPath } from '../RecordOwnerLink';

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', '/');
});

describe('buildRecordOwnerPath', () => {
  it('links where the owning page opens or filters to the resource', () => {
    expect(buildRecordOwnerPath({ id: 'pve:pve-a:100', name: 'web', type: 'vm' })).toBe(
      '/proxmox/overview?resource=pve%3Apve-a%3A100',
    );
    expect(buildRecordOwnerPath({ id: 'storage-1', name: 'local-zfs', type: 'storage' })).toBe(
      '/proxmox/storage?resource=storage-1',
    );
    expect(buildRecordOwnerPath({ id: 'vm-9', name: 'api', type: 'vmware-vm' })).toBe(
      '/vmware/overview?resource=vm-9',
    );
    expect(buildRecordOwnerPath({ id: 'pod-1', name: 'payments', type: 'pod' })).toBe(
      '/kubernetes/workloads?q=payments',
    );
    expect(buildRecordOwnerPath({ id: 'ctr-1', name: 'redis', type: 'app-container' })).toBe(
      '/docker/overview?q=redis',
    );
    expect(buildRecordOwnerPath({ id: 'manager-1', name: 'manager-1', type: 'docker-host' })).toBe(
      '/docker/overview?host=manager-1',
    );
    expect(buildRecordOwnerPath({ id: 'k8s:prod', name: 'prod', type: 'k8s-cluster' })).toBe(
      '/kubernetes/overview?cluster=k8s%3Aprod',
    );
    expect(buildRecordOwnerPath({ id: 'ds-1', name: 'tank/apps', type: 'truenas-dataset' })).toBe(
      '/truenas/storage?q=tank%2Fapps',
    );
  });

  it('omits the link where the owning page can only show a whole tab', () => {
    expect(
      buildRecordOwnerPath({ id: 'nas-1', name: 'truenas-main', type: 'truenas-system' }),
    ).toBe(null);
    expect(buildRecordOwnerPath({ id: 'host-1', name: 'esxi-01', type: 'vmware-host' })).toBe(null);
    expect(buildRecordOwnerPath({ id: 'img-1', name: 'nginx', type: 'docker-image' })).toBe(null);
    expect(buildRecordOwnerPath({ id: 'pbs-1', name: 'pbs', type: 'pbs' })).toBe(null);
    expect(buildRecordOwnerPath({ id: '', name: 'web', type: 'vm' })).toBe(null);
    expect(buildRecordOwnerPath(null)).toBe(null);
  });
});

describe('RecordOwnerLink', () => {
  it('navigates in the app to the owning resource', async () => {
    render(() => (
      <Router>
        <Route
          path="/*"
          component={() => (
            <RecordOwnerLink subject={{ id: 'pod-1', name: 'payments', type: 'pod' }} />
          )}
        />
      </Router>
    ));

    const link = screen.getByRole('link', { name: 'Open payments' });
    expect(link).toHaveAttribute('data-record-owner-link');
    expect(link).toHaveAttribute('title', 'Open payments');
    // Phones show "Open" alone; the heading beside it already names the object.
    expect(screen.getByText('payments', { exact: false, selector: 'span.hidden' })).toHaveClass(
      'sm:inline',
    );
    await fireEvent.click(link);
    await waitFor(() => expect(window.location.pathname).toBe('/kubernetes/workloads'));
    expect(window.location.search).toBe('?q=payments');
  });

  it('renders nothing when the owner cannot be focused', () => {
    render(() => (
      <Router>
        <Route
          path="/*"
          component={() => (
            <RecordOwnerLink subject={{ id: 'host-1', name: 'esxi-01', type: 'vmware-host' }} />
          )}
        />
      </Router>
    ));

    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });
});
