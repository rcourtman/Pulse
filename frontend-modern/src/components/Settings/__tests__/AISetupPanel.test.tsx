import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import type { APITokenRecord } from '@/api/security';
import { AISetupPanel } from '../AISetupPanel';

const mocks = vi.hoisted(() => ({
  listTokens: vi.fn(),
  createToken: vi.fn(),
  deleteToken: vi.fn(),
  copyToClipboard: vi.fn(),
  canManage: vi.fn(),
  success: vi.fn(),
  error: vi.fn(),
}));

vi.mock('@/api/security', () => ({
  SecurityAPI: {
    listTokens: mocks.listTokens,
    createToken: mocks.createToken,
    deleteToken: mocks.deleteToken,
  },
}));
vi.mock('@/utils/clipboard', () => ({ copyToClipboard: mocks.copyToClipboard }));
vi.mock('@/stores/sessionSettingsCapabilities', () => ({
  sessionCanManageAPIAccess: mocks.canManage,
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: mocks.success, error: mocks.error },
}));

const setupKey = (overrides: Partial<APITokenRecord> = {}): APITokenRecord => ({
  id: 'key-1',
  name: 'AI setup',
  prefix: 'abc',
  suffix: 'xyz',
  createdAt: new Date().toISOString(),
  expiresAt: new Date(Date.now() + 86_400_000).toISOString(),
  scopes: ['setup:assist'],
  ...overrides,
});

const createButton = () => screen.findByRole('button', { name: /create a 24-hour key/i });

describe('AISetupPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.canManage.mockReturnValue(true);
    mocks.listTokens.mockResolvedValue([]);
    mocks.copyToClipboard.mockResolvedValue(true);
    mocks.createToken.mockResolvedValue({ token: 'secret-key', record: setupKey() });
    mocks.deleteToken.mockResolvedValue(undefined);
  });
  afterEach(cleanup);

  it('says what the key can do before one exists', async () => {
    render(() => <AISetupPanel />);

    await createButton();
    expect(screen.getByText('The key lets your AI')).toBeInTheDocument();
    expect(
      screen.getByText('Make other keys, change sign-in, or update Pulse'),
    ).toBeInTheDocument();
    expect(mocks.createToken).not.toHaveBeenCalled();
  });

  it('creates a limited 24-hour key and copies it inside the prompt', async () => {
    render(() => <AISetupPanel />);
    fireEvent.click(await createButton());
    fireEvent.click(await screen.findByRole('button', { name: 'Copy prompt' }));

    expect(mocks.createToken).toHaveBeenCalledWith('AI setup', ['setup:assist'], {
      expiresIn: '24h',
    });
    await screen.findByText('Copied');
    const copied = mocks.copyToClipboard.mock.calls[0][0] as string;
    expect(copied).toContain('secret-key');
    expect(copied).toContain(window.location.origin);
  });

  it('cancels a key and forgets the prompt that held it', async () => {
    render(() => <AISetupPanel />);
    fireEvent.click(await createButton());
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel key' }));

    await createButton();
    expect(mocks.deleteToken).toHaveBeenCalledWith('key-1');
    expect(screen.queryByRole('button', { name: 'Copy prompt' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Cancel key' })).not.toBeInTheDocument();
  });

  it('keeps a key listed when cancelling fails', async () => {
    mocks.listTokens.mockResolvedValue([setupKey()]);
    mocks.deleteToken.mockRejectedValue(new Error('offline'));
    render(() => <AISetupPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel key' }));

    await waitFor(() => expect(mocks.error).toHaveBeenCalled());
    expect(await screen.findByRole('button', { name: 'Cancel key' })).toBeInTheDocument();
    expect(mocks.success).not.toHaveBeenCalled();
  });

  it('lists only setup keys that still work', async () => {
    mocks.listTokens.mockResolvedValue([
      setupKey(),
      setupKey({ id: 'old', expiresAt: new Date(Date.now() - 1000).toISOString() }),
      setupKey({ id: 'other', scopes: ['monitoring:read'] }),
    ]);
    render(() => <AISetupPanel />);

    expect(await screen.findAllByRole('button', { name: 'Cancel key' })).toHaveLength(1);
  });

  it('offers no key to somebody who may not make one', () => {
    mocks.canManage.mockReturnValue(false);
    render(() => <AISetupPanel />);

    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(mocks.listTokens).not.toHaveBeenCalled();
  });
});
