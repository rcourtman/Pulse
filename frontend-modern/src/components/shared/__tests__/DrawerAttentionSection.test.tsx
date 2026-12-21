import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import { DrawerAttentionSection, type DrawerAttentionItem } from '../DrawerAttentionSection';

const items = (count: number): DrawerAttentionItem[] =>
  Array.from({ length: count }, (_, index) => ({
    id: `alert-${index + 1}`,
    subject: `guest-${index + 1}`,
    metric: 'Memory',
    message: `Memory ${90 + index}%, above the 85% alert level`,
    severity: 'critical',
  }));

const renderedSubjects = () =>
  within(screen.getByRole('list', { name: 'Active alerts' }))
    .getAllByRole('listitem')
    .map((row) => row.textContent?.match(/guest-\d+/)?.[0]);

describe('DrawerAttentionSection', () => {
  afterEach(cleanup);

  it('renders nothing without alerts', () => {
    render(() => <DrawerAttentionSection items={[]} />);
    expect(screen.queryByTestId('drawer-attention-section')).not.toBeInTheDocument();
  });

  it('fills its drawer and flows alerts by the width it has', () => {
    render(() => <DrawerAttentionSection items={items(3)} />);

    const section = screen.getByTestId('drawer-attention-section');
    expect(section).toHaveClass('w-full');
    expect(section.className).not.toMatch(/max-w-/);

    // A browser pass measures the columns; the classes that produce them are what jsdom can see.
    expect(screen.getByRole('list', { name: 'Active alerts' })).toHaveClass('flex', 'flex-wrap');
    for (const row of screen.getAllByRole('listitem')) {
      expect(row).toHaveClass('flex-[1_1_min(100%,20rem)]');
    }
  });

  it('keeps long lists bounded until the operator opens them', async () => {
    render(() => <DrawerAttentionSection items={items(5)} />);

    expect(screen.getByText('5 active')).toBeInTheDocument();
    expect(renderedSubjects()).toEqual(['guest-1', 'guest-2', 'guest-3']);

    const more = screen.getByRole('button', { name: 'Show 2 more alerts' });
    expect(more).toHaveAttribute('aria-expanded', 'false');
    await fireEvent.click(more);

    expect(renderedSubjects()).toEqual(['guest-1', 'guest-2', 'guest-3', 'guest-4', 'guest-5']);
    expect(screen.getByRole('button', { name: 'Show fewer alerts' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
  });

  it('says an acknowledged alert is acknowledged rather than repeating its severity', () => {
    render(() => <DrawerAttentionSection items={[{ ...items(1)[0], acknowledged: true }]} />);

    expect(screen.getByText('Acknowledged')).toBeInTheDocument();
  });

  it('renders a single alert inline without repeating the drawer subject while preserving child subjects', () => {
    const { unmount } = render(() => (
      <DrawerAttentionSection
        drawerSubject="primary-vault"
        items={[
          {
            id: 'a-1',
            subject: 'primary-vault',
            metric: 'Backup Storage Incident',
            message: 'Sync job failed',
            severity: 'warning',
          },
        ]}
      />
    ));

    expect(screen.getByText('Needs attention')).toBeInTheDocument();
    expect(screen.getByText('1 active')).toBeInTheDocument();
    expect(screen.getByText('Sync job failed')).toBeInTheDocument();
    expect(screen.queryByText('primary-vault')).not.toBeInTheDocument();
    unmount();

    render(() => (
      <DrawerAttentionSection
        drawerSubject="App Platform 01"
        items={[
          {
            id: 'a-2',
            subject: 'backend-openvpn',
            metric: 'Service Health',
            message: 'Running 1 of 3 tasks',
            severity: 'critical',
          },
        ]}
      />
    ));

    expect(screen.getByText('backend-openvpn')).toBeInTheDocument();
  });

  it('suppresses matching drawer subjects when all alerts belong to the owner and keeps them in mixed lists', () => {
    const { unmount } = render(() => (
      <DrawerAttentionSection
        drawerSubject="archive"
        items={[
          {
            id: 'a-1',
            subject: 'archive',
            metric: 'Pool State',
            message: 'Device /dev/sdc has SMART test failures.',
            severity: 'warning',
          },
          {
            id: 'a-2',
            subject: 'archive',
            metric: 'Pool State',
            message: 'Checksum errors detected.',
            severity: 'warning',
          },
        ]}
      />
    ));

    expect(screen.queryByText('archive')).not.toBeInTheDocument();
    expect(screen.getAllByText('Pool State')).toHaveLength(2);
    unmount();

    render(() => (
      <DrawerAttentionSection
        drawerSubject="pve-node-1"
        items={[
          {
            id: 'a-3',
            subject: 'pve-node-1',
            metric: 'CPU',
            message: 'Node CPU high.',
            severity: 'warning',
          },
          {
            id: 'a-4',
            subject: 'media-vm',
            metric: 'Memory',
            message: 'VM memory high.',
            severity: 'warning',
          },
        ]}
      />
    ));

    expect(screen.getByText('pve-node-1')).toBeInTheDocument();
    expect(screen.getByText('media-vm')).toBeInTheDocument();
  });
});
