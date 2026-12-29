import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

beforeAll(async () => {
  const { LazyWhatsNewContent } = await import('../WhatsNewCard');
  await LazyWhatsNewContent.preload();
}, 30_000);
import { STORAGE_KEYS } from '@/utils/localStorage';

const versionInfoMock = vi.hoisted(() => vi.fn());
const getReleaseNotesMock = vi.hoisted(() => vi.fn());

vi.mock('@/stores/updates', () => ({
  updateStore: {
    versionInfo: () => versionInfoMock(),
  },
}));

vi.mock('@/api/updates', () => ({
  UpdatesAPI: {
    getReleaseNotes: () => getReleaseNotesMock(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: { debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn() },
}));

describe('WhatsNewCard', () => {
  beforeEach(() => {
    versionInfoMock.mockReset();
    getReleaseNotesMock.mockReset();
    localStorage.clear();
    sessionStorage.clear();
  });

  afterEach(cleanup);

  async function renderCard(props: { onNavigate?: (route: string) => void } = {}) {
    const { WhatsNewCard } = await import('../WhatsNewCard');
    render(() => <WhatsNewCard {...props} />);
  }

  it('records the first published version silently as the baseline', async () => {
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });

    await renderCard();

    expect(screen.queryByTestId('whats-new-modal')).not.toBeInTheDocument();
    expect(getReleaseNotesMock).not.toHaveBeenCalled();
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.1.0-rc.1');
  });

  it('never shows a telemetry payload notice to an existing installation', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.1.0-rc.1');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });

    await renderCard();

    expect(screen.queryByTestId('telemetry-payload-update-notice')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Disable telemetry' })).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('announces the running release without opening a blocking dialog', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: 'v6.1.0-rc.1',
      releaseNotes: [
        '## Highlights',
        '- General agent improvements',
        '',
        '## Added',
        '- Actions now has a dedicated inbox for approvals.',
        '',
        '## Fixed',
        '- Acknowledged alerts now stay dismissed after refresh.',
        '',
        '## Release Qualification',
        '- Internal work',
      ].join('\n'),
      releaseDate: '2026-07-13T12:00:00Z',
      isPrerelease: true,
    });

    await renderCard();

    await waitFor(() => {
      expect(screen.getByTestId('whats-new-notice')).toBeInTheDocument();
    });
    const notice = screen.getByTestId('whats-new-notice');
    expect(notice).toHaveClass('lg:bottom-4');
    expect(notice).not.toHaveClass('md:bottom-4');
    expect(notice).toHaveClass('[body:has([data-fixed-bottom-actions])_&]:hidden');
    expect(notice.firstElementChild).toHaveClass('bg-surface');
    expect(notice.firstElementChild).not.toHaveClass('dark:bg-emerald-900/20');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Pulse updated to v6.1.0-rc.1')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: "See what's new in Pulse 6.1.0-rc.1" }),
    ).toBeInTheDocument();
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.1.0-rc.1');

    fireEvent.click(screen.getByRole('button', { name: "See what's new in Pulse 6.1.0-rc.1" }));

    expect(screen.queryByTestId('whats-new-notice')).not.toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: "What's new in Pulse v6.1.0-rc.1" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(`Released ${new Date('2026-07-13T12:00:00Z').toLocaleDateString()}`),
    ).toBeInTheDocument();
    expect(screen.getByText('Added')).toBeInTheDocument();
    expect(
      screen.getByText('Actions now has a dedicated inbox for approvals.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Fixed')).toBeInTheDocument();
    expect(
      screen.getByText('Acknowledged alerts now stay dismissed after refresh.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Acknowledged alerts now stay dismissed after refresh.')).toBeVisible();
    // Highlights lead the dialog so users immediately see the headline summary.
    expect(screen.getByRole('region', { name: 'Highlights' })).toBeVisible();
    expect(screen.getByText('General agent improvements')).toBeVisible();
    expect(screen.queryByText('Internal work')).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Full release notes →' })).toHaveAttribute(
      'href',
      'https://github.com/rcourtman/Pulse/releases/tag/v6.1.0-rc.1',
    );
  });

  it('dismisses the compact notice without reopening it on reload', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.1.0-rc.1',
      releaseNotes: '## Added\n- Actions now has a dedicated inbox for approvals.',
      releaseDate: '2026-07-13T12:00:00Z',
      isPrerelease: true,
    });

    await renderCard();
    await waitFor(() => expect(screen.getByTestId('whats-new-notice')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss update notice' }));

    await waitFor(() => {
      expect(screen.queryByTestId('whats-new-notice')).not.toBeInTheDocument();
    });
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.1.0-rc.1');

    cleanup();
    await renderCard();

    expect(screen.queryByTestId('whats-new-notice')).not.toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('waits for the next session when another notice holds this one', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    sessionStorage.setItem('pulse-low-priority-notice-owner', 'github-star');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.1.0-rc.1',
      releaseNotes: '## Improved\n- Faster resource updates.',
      releaseDate: '2026-07-13T12:00:00Z',
      isPrerelease: true,
    });

    await renderCard();

    expect(getReleaseNotesMock).not.toHaveBeenCalled();
    expect(screen.queryByTestId('whats-new-notice')).not.toBeInTheDocument();
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.0.5');

    cleanup();
    sessionStorage.clear();
    await renderCard();

    expect(await screen.findByTestId('whats-new-notice')).toBeInTheDocument();
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.1.0-rc.1');
  });

  it('keeps manual notes without advertising or recording unreachable links', async () => {
    const version = '6.12.0-beta.3';
    versionInfoMock.mockReturnValue({
      version,
      isDevelopment: false,
      isSourceBuild: false,
      featurePreview: true,
    });
    getReleaseNotesMock.mockResolvedValue({
      version,
      releaseNotes: [
        '## Highlights',
        '- Longer history on every plan.',
        '## See the difference',
        '### New watch list',
        '',
        '_Patrol_ · `/patrol?tab=watch`',
        '',
        'Read the latest watch.',
        '',
        `![Watch](https://github.com/rcourtman/Pulse/releases/download/v${version}/release-note-watch-now.png)`,
        '',
        '### Alert thresholds editor',
        '',
        '_Alerts_ · `/alerts/thresholds`',
        '',
        'Tune thresholds per guest.',
        '',
        `![Thresholds](https://github.com/rcourtman/Pulse/releases/download/v${version}/release-note-thresholds-now.png)`,
        '',
        '### Alert history timeline',
        '',
        '_Alerts_ · `/alerts/history`',
        '',
        'Inspect past alerts.',
        '',
        `![History](https://github.com/rcourtman/Pulse/releases/download/v${version}/release-note-history-now.png)`,
      ].join('\n'),
    });
    const onNavigate = vi.fn();
    const { WhatsNewCard, openWhatsNewDialog } = await import('../WhatsNewCard');
    render(() => <WhatsNewCard hasSettingsAccess={false} onNavigate={onNavigate} />);
    openWhatsNewDialog();
    expect(await screen.findByRole('heading', { name: 'New watch list' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Open Patrol' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Open Summary' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Open Software updates' })).toBeVisible();
    expect(localStorage.getItem('pulse-announced-summary')).toBe(version);
    expect(localStorage.getItem('pulse-announced-softwareUpdates')).toBe(version);
    expect(localStorage.getItem('pulse-announced-patrolWithoutAI')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Alert thresholds editor/ }));
    expect(screen.queryByRole('button', { name: 'Open Alerts' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Alert history timeline/ }));
    const openAlerts = screen.getByRole('button', { name: 'Open Alerts' });
    expect(openAlerts).toBeVisible();
    fireEvent.click(openAlerts);
    expect(onNavigate).toHaveBeenCalledWith('/alerts/history');
  });

  it('names the new pages in the notice and opens them from the dialog', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.11.0');
    localStorage.setItem('pulse-introduced-summary', 'true');
    versionInfoMock.mockReturnValue({
      version: '6.12.0-beta.3',
      isDevelopment: false,
      isSourceBuild: false,
      featurePreview: true,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.12.0-beta.3',
      releaseNotes: '## Improved\n- Faster resource updates.',
      releaseDate: '2026-12-27T12:00:00Z',
      isPrerelease: true,
    });
    const onNavigate = vi.fn();

    await renderCard({ onNavigate });

    // Summary already introduced itself in this browser.
    expect(await screen.findByTestId('whats-new-notice')).toHaveTextContent(
      'New: Software updates and Patrol.',
    );
    fireEvent.click(screen.getByRole('button', { name: "See what's new in Pulse 6.12.0-beta.3" }));
    expect(screen.getByRole('button', { name: 'Open Summary' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Open Software updates' }));
    expect(onNavigate).toHaveBeenCalledWith('/software-updates');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('falls back to the Highlights list for a release without change groups', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.1.0-rc.1',
      releaseNotes: '## Highlights\n- General improvements',
      releaseDate: '2026-07-13T12:00:00Z',
      isPrerelease: true,
    });

    await renderCard();

    await waitFor(() => {
      expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.1.0-rc.1');
    });
    expect(screen.queryByTestId('whats-new-modal')).not.toBeInTheDocument();
    fireEvent.click(
      await screen.findByRole('button', { name: "See what's new in Pulse 6.1.0-rc.1" }),
    );
    expect(screen.getByText('General improvements')).toBeVisible();
  });

  it('orders breaking changes, new pages, highlights, screenshots, compact known issues, changes and upgrade notes inline', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.5.0');
    versionInfoMock.mockReturnValue({
      version: '6.6.0',
      isDevelopment: false,
      isSourceBuild: false,
    });
    const assetBase = 'https://github.com/rcourtman/Pulse/releases/download/v6.6.0/';
    getReleaseNotesMock.mockResolvedValue({
      version: '6.6.0',
      releaseNotes: [
        '## Highlights',
        '- Find backup failures faster.',
        '## Proxmox, PBS and backups',
        '- Open Backups to inspect recent failures.',
        '## Known issues',
        '- Older agents need an update.',
        '## Breaking changes',
        '- Migrate the old configuration before enabling collection.',
        '## Before you upgrade',
        '- Verify the published checksums.',
        '## See the difference',
        '### Backup coverage at a glance',
        'Compare backup coverage across nodes.',
        '| Before | Now |',
        '| --- | --- |',
        `| ![Before](${assetBase}release-note-backups-before.png) | ![Now](${assetBase}release-note-backups-now.png) |`,
        '## Install',
        'Internal installation instructions.',
      ].join('\n'),
    });
    await renderCard();
    fireEvent.click(await screen.findByRole('button', { name: "See what's new in Pulse 6.6.0" }));
    expect(screen.getByText('Older agents need an update.')).toBeVisible();
    expect(
      screen.getByText('Migrate the old configuration before enabling collection.'),
    ).toBeVisible();
    const breaking = screen.getByRole('region', { name: 'Breaking changes' });
    const highlights = screen.getByRole('region', { name: 'Highlights' });
    const comparison = screen.getByRole('region', { name: 'Backup coverage at a glance' });
    const knownIssues = screen.getByRole('region', { name: 'Known issues' });
    const changes = screen.getByRole('region', { name: 'Changes' });
    const upgradeNotes = screen.getByRole('region', { name: 'Upgrade notes' });
    const newPages = screen.getByRole('region', { name: 'New pages' });
    expect(breaking.nextElementSibling).toBe(newPages);
    expect(newPages.nextElementSibling).toBe(highlights);
    expect(highlights.nextElementSibling).toBe(comparison);
    expect(comparison.nextElementSibling).toBe(knownIssues);
    expect(knownIssues.nextElementSibling).toBe(changes);
    expect(changes.nextElementSibling).toBe(upgradeNotes);
    expect(screen.getByText('Find backup failures faster.')).toBeVisible();
    expect(screen.getByText('Open Backups to inspect recent failures.')).toBeVisible();
    expect(screen.getByText('Verify the published checksums.')).toBeVisible();
    const after = screen.getByRole('img', { name: 'Backup coverage at a glance, now' });
    expect(after).toHaveAttribute(
      'src',
      '/api/updates/release-notes/assets/v6.6.0/release-note-backups-now.png',
    );
    expect(after).toHaveAttribute('referrerpolicy', 'no-referrer');
    expect(
      screen.getByRole('img', { name: 'Backup coverage at a glance, before' }),
    ).toBeInTheDocument();
    const compareSlider = screen.getByRole('slider', {
      name: 'Compare Backup coverage at a glance, before and now',
    });
    expect(compareSlider).toHaveValue('50');
    fireEvent.input(compareSlider, { target: { value: '72' } });
    expect(compareSlider).toHaveValue('72');

    const zoomNowButton = screen.getByRole('button', {
      name: /Zoom Backup coverage at a glance, now/,
    });
    fireEvent.click(zoomNowButton);
    const lightbox = screen.getByTestId('whats-new-lightbox');
    expect(lightbox).toBeVisible();
    expect(screen.getByRole('link', { name: /Open original/ })).toHaveAttribute(
      'rel',
      'noopener noreferrer',
    );
    const lightboxBefore = lightbox.querySelector('button[aria-pressed="false"]');
    expect(lightboxBefore).not.toBeNull();
    fireEvent.click(lightboxBefore as HTMLElement);
    expect(lightboxBefore).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByRole('button', { name: 'Close screenshot preview' }));
    expect(screen.queryByTestId('whats-new-lightbox')).not.toBeInTheDocument();
    expect(screen.getByTestId('whats-new-modal')).toBeVisible();

    fireEvent.error(after);
    expect(screen.getByText('Screenshot unavailable.')).toBeVisible();
    expect(screen.queryByText('Internal installation instructions.')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('leads with a spotlight filmstrip, supports in-app deep links, previews dropdown headlines, and links category screenshots', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.10.0');
    versionInfoMock.mockReturnValue({
      version: '6.11.0',
      isDevelopment: false,
      isSourceBuild: false,
    });
    const assetBase = 'https://github.com/rcourtman/Pulse/releases/download/v6.11.0/';
    getReleaseNotesMock.mockResolvedValue({
      version: '6.11.0',
      releaseNotes: [
        '## Highlights',
        '- Alert filters make large alert lists easier to scan.',
        '- History charts let you drag to zoom.',
        '## Alerts and notifications',
        '- **Filter active alerts.** Narrow alerts by keyword or severity.',
        '- **Group related notifications.** Keep alert threads tidy.',
        '## Disks and storage',
        '- **SMART inventory in machine details.** Inspect drive health quickly.',
        '## Proxmox, PBS and backups',
        '- **Backup coverage shows stale snapshots.** Spot missing protection.',
        '## See the difference',
        '### Alert search and severity filters',
        '',
        '_Alerts and notifications_ · `/alerts`',
        '',
        'Filter active alerts by keyword or severity.',
        '',
        `![Alert filters](${assetBase}release-note-alert-filters-now.png)`,
        '',
        '### Drag-to-zoom history charts',
        '',
        '_Proxmox, PBS and backups_ · `/proxmox/backups`',
        '',
        'Drag across any chart to inspect a spike.',
        '',
        `![History zoom](${assetBase}release-note-history-zoom-now.png)`,
      ].join('\n'),
    });
    const onNavigate = vi.fn();
    await renderCard({ onNavigate });
    fireEvent.click(await screen.findByRole('button', { name: "See what's new in Pulse 6.11.0" }));

    const visualGallery = screen.getByRole('region', { name: 'Visual highlights' });
    const highlights = screen.getByRole('region', { name: 'Highlights' });
    expect(visualGallery).toBeVisible();
    expect(visualGallery.nextElementSibling).toBe(highlights);
    expect(screen.getByText('Visual highlights (2)')).toBeVisible();
    expect(screen.getByTestId('whats-new-filmstrip')).toBeVisible();
    expect(screen.getByText('Filter active alerts · Group related notifications')).toBeVisible();

    // Switch spotlight stage via Next highlight button and confirm deep-link label updates.
    fireEvent.click(screen.getByRole('button', { name: 'Next visual highlight' }));
    expect(screen.getByRole('button', { name: 'Open Backups' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Previous visual highlight' }));
    expect(screen.getByRole('button', { name: 'Open Alerts' })).toBeVisible();

    const alertsToggle = screen.getByRole('button', { name: /Alerts and notifications/i });
    fireEvent.click(alertsToggle);
    expect(screen.queryByText('Filter active alerts · Group related notifications')).toBeNull();
    const thumbButton = screen.getByRole('button', {
      name: 'Open screenshot for Alert search and severity filters',
    });
    expect(thumbButton).toBeVisible();
    fireEvent.click(thumbButton);

    expect(screen.getByTestId('whats-new-lightbox')).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Next screenshot' }));
    expect(screen.getByRole('button', { name: 'Open Backups' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Close screenshot preview' }));
    expect(screen.queryByTestId('whats-new-lightbox')).not.toBeInTheDocument();

    // Clicking the in-app deep link closes the modal and navigates directly to the route.
    fireEvent.click(screen.getByRole('button', { name: 'Open Alerts' }));
    expect(onNavigate).toHaveBeenCalledWith('/alerts');
    expect(screen.queryByTestId('whats-new-modal')).not.toBeInTheDocument();
  });

  it('collapses long known issues, multi-section changes, and multi-item upgrade notes until expanded', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.8.0');
    versionInfoMock.mockReturnValue({
      version: '6.9.0-rc.3',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.9.0-rc.3',
      releaseNotes: [
        '## Highlights',
        '- History charts now show up to 90 days on every plan.',
        '- Docker Applications groups Compose services by project.',
        '## Alerts and notifications',
        '- Rehearsal reports show delivery outcomes.',
        '- Maintenance windows cover PBS datastore alerts.',
        '## Disks and storage',
        '- Machine details include SMART inventory.',
        '## Proxmox, PBS and backups',
        '- Node History includes temperature on hover.',
        '## Known issues',
        '- Pause monitoring before freeze-enabled backups.',
        '- Some Windows guests lack Proxmox disk readings.',
        '- Older ARMv6 agents need a manual update.',
        '## Before you upgrade',
        '- Windows agent binaries are unsigned.',
        '- Roll back to v6.8.0 if needed.',
      ].join('\n'),
    });
    await renderCard();
    fireEvent.click(
      await screen.findByRole('button', { name: "See what's new in Pulse 6.9.0-rc.3" }),
    );

    // Highlights stay visible immediately while long sections stay compact.
    expect(screen.getByText('History charts now show up to 90 days on every plan.')).toBeVisible();
    const knownToggle = screen.getByRole('button', { name: /Known issues\s*3/i });
    expect(knownToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Pause monitoring before freeze-enabled backups.')).toBeNull();

    const alertsToggle = screen.getByRole('button', { name: /Alerts and notifications\s*2/i });
    expect(alertsToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Rehearsal reports show delivery outcomes.')).toBeNull();

    const upgradeToggle = screen.getByRole('button', { name: /Upgrade notes\s*2/i });
    expect(upgradeToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Windows agent binaries are unsigned.')).toBeNull();

    // Expanding Known issues, one category, Expand all, and Upgrade notes reveals details.
    fireEvent.click(knownToggle);
    expect(knownToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Pause monitoring before freeze-enabled backups.')).toBeVisible();

    fireEvent.click(alertsToggle);
    expect(alertsToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Rehearsal reports show delivery outcomes.')).toBeVisible();
    expect(screen.queryByText('Node History includes temperature on hover.')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Expand all' }));
    expect(screen.getByText('Node History includes temperature on hover.')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Collapse all' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Collapse all' }));
    expect(screen.queryByText('Rehearsal reports show delivery outcomes.')).toBeNull();

    fireEvent.click(upgradeToggle);
    expect(upgradeToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByText('Windows agent binaries are unsigned.')).toBeVisible();
  });

  it('renders text-only legacy releases without requiring highlights or images', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    versionInfoMock.mockReturnValue({
      version: '6.1.0',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.1.0',
      releaseNotes:
        '## Fixed\n- Alerts stay dismissed. <script>window.pwned=true</script><img src="https://example.com/tracker.png">',
    });
    await renderCard();
    fireEvent.click(await screen.findByRole('button', { name: "See what's new in Pulse 6.1.0" }));
    expect(screen.getByText(/Alerts stay dismissed/)).toBeVisible();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
    expect(document.querySelector('script')).not.toBeInTheDocument();
  });

  it('stays quiet for development builds', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.0.5');
    versionInfoMock.mockReturnValue({
      version: '6.1.0-rc.1-dirty',
      isDevelopment: true,
      isSourceBuild: false,
    });

    await renderCard();

    expect(screen.queryByTestId('whats-new-modal')).not.toBeInTheDocument();
    expect(getReleaseNotesMock).not.toHaveBeenCalled();
    expect(localStorage.getItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN)).toBe('6.0.5');
  });

  it('opens on demand after the version was already seen and suppresses auto notice when disabled', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.9.0');
    versionInfoMock.mockReturnValue({
      version: '6.9.0',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock.mockResolvedValue({
      version: '6.9.0',
      releaseNotes: '## Highlights\n- Longer history on every plan.',
      releaseDate: '2026-11-22T12:00:00Z',
      isPrerelease: false,
    });

    const { WhatsNewCard, openWhatsNewDialog } = await import('../WhatsNewCard');
    render(() => <WhatsNewCard hasSettingsAccess={false} />);

    expect(screen.queryByTestId('whats-new-notice')).not.toBeInTheDocument();
    expect(getReleaseNotesMock).not.toHaveBeenCalled();

    expect(openWhatsNewDialog()).toBe(true);
    expect(await screen.findByText('Longer history on every plan.')).toBeVisible();
    expect(getReleaseNotesMock).toHaveBeenCalledTimes(1);

    // Reopening in the same session reuses the cached notes without refetching.
    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(openWhatsNewDialog()).toBe(true);
    expect(screen.getByText('Longer history on every plan.')).toBeVisible();
    expect(getReleaseNotesMock).toHaveBeenCalledTimes(1);
  });

  it('shows retryable error and empty states when opened on demand', async () => {
    localStorage.setItem(STORAGE_KEYS.WHATS_NEW_LAST_SEEN, '6.9.0');
    versionInfoMock.mockReturnValue({
      version: '6.9.0',
      isDevelopment: false,
      isSourceBuild: false,
    });
    getReleaseNotesMock
      .mockRejectedValueOnce(new Error('offline'))
      .mockRejectedValueOnce({ status: 404 });

    const { WhatsNewCard, openWhatsNewDialog } = await import('../WhatsNewCard');
    render(() => <WhatsNewCard />);

    openWhatsNewDialog();
    expect(
      await screen.findByText("Couldn't load release notes for v6.9.0 right now."),
    ).toBeVisible();

    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('No release notes are published for v6.9.0 yet.')).toBeVisible();
  });
});
