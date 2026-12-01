import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { ResourceDetailDrawer } from '../ResourceDetailDrawer';

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({ state: { pmg: [] }, activeAlerts: {}, connected: () => true }),
  useDarkMode: () => () => false,
}));
vi.mock('@/api/resources', () => ({
  ResourceAPI: {
    getFacetBundle: vi.fn(async () => ({ capabilities: [], relationships: [], recentChanges: [] })),
  },
}));
vi.mock('@/api/ai', () => ({ AIAPI: { getResourceIntelligence: vi.fn(async () => null) } }));
vi.mock('@/api/actionAudit', () => ({
  ActionAuditAPI: {
    listActionAudits: vi.fn(async () => ({ audits: [], count: 0, available: false })),
  },
}));
vi.mock('@/api/resourceOperatorState', () => ({
  getResourceOperatorState: vi.fn(async () => null),
}));

afterEach(cleanup);

describe('service health in the resource drawer', () => {
  it.each(['pbs', 'pmg'] as const)(
    'does not show %s connection health as Healthy when it is unhealthy',
    (service) => {
      const resource: Resource = {
        id: `${service}-fixture`,
        type: service,
        name: `${service}-fixture`,
        displayName: `${service.toUpperCase()} Fixture`,
        platformId: `${service}-fixture`,
        platformType: `proxmox-${service}`,
        sourceType: 'api',
        status: 'online',
        lastSeen: Date.now(),
        platformData: {
          sources: [service],
          [service]: { hostname: `${service}.example.test`, connectionHealth: 'unhealthy' },
        },
      };
      render(() => <ResourceDetailDrawer resource={resource} presentation="table-row" />);
      const details = screen.getByTestId('resource-technical-details') as HTMLDetailsElement;
      details.open = true;
      fireEvent(details, new Event('toggle'));
      fireEvent.click(screen.getByRole('button', { name: 'Show service' }));
      const section = within(screen.getByTestId('resource-service-details-section'));
      expect(section.getByText('Unhealthy', { exact: true })).toHaveClass('text-red-700');
      expect(section.queryByText('Healthy', { exact: true })).not.toBeInTheDocument();
      expect(section.queryByText('Offline', { exact: true })).not.toBeInTheDocument();
      expect(section.getByText(`${service}.example.test`)).toBeInTheDocument();
    },
  );
});
