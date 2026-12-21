import { cleanup, render, screen } from '@solidjs/testing-library';
import type { Component } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import AvailabilityPage from '../Availability';
import { Docker } from '../Docker';
import { Kubernetes } from '../Kubernetes';
import { Proxmox } from '../Proxmox';
import { Standalone } from '../Standalone';
import { TrueNAS } from '../TrueNAS';
import { Vmware } from '../Vmware';

vi.mock('@solidjs/router', () => ({
  Navigate: () => null,
  useLocation: () => ({ pathname: '/docker/overview' }),
}));

vi.mock('@/features/proxmox/ProxmoxPageSurface', () => ({
  ProxmoxPageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/docker/DockerPageSurface', () => ({
  DockerPageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/kubernetes/KubernetesPageSurface', () => ({
  KubernetesPageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/truenas/TrueNASPageSurface', () => ({
  TrueNASPageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/vmware/VmwarePageSurface', () => ({
  VmwarePageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/standalone/StandalonePageSurface', () => ({
  StandalonePageSurface: () => <div data-testid="platform-surface" />,
}));
vi.mock('@/features/availability/AvailabilityPageSurface', () => ({
  AvailabilityPageSurface: () => <div data-testid="platform-surface" />,
}));

afterEach(cleanup);

// Platform pages have no visible header; the hidden h1 is what a screen
// reader's heading navigation lands on, named after the platform's nav tab.
const PLATFORM_PAGES: Array<[string, Component]> = [
  ['Proxmox', Proxmox],
  ['Docker', Docker],
  ['Kubernetes', Kubernetes],
  ['TrueNAS', TrueNAS],
  ['vSphere', Vmware],
  ['Machines', Standalone],
  ['Availability', AvailabilityPage],
];

describe('platform page headings', () => {
  for (const [title, Page] of PLATFORM_PAGES) {
    it(`gives the ${title} page one visually hidden page-level heading`, () => {
      render(() => <Page />);

      const headings = screen.getAllByRole('heading', { level: 1 });
      expect(headings).toHaveLength(1);
      expect(headings[0]).toHaveTextContent(title);
      expect(headings[0]).toHaveClass('sr-only');
      expect(screen.getByTestId('platform-surface')).toBeInTheDocument();
    });
  }
});
