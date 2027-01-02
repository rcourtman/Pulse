import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DiscoverySettingsForm } from '../DiscoverySettingsForm';

const parseSubnetList = (value: string) => {
  const seen = new Set<string>();
  return value
    .split(',')
    .map((token) => token.trim())
    .filter((token) => {
      if (!token || token.toLowerCase() === 'auto' || seen.has(token)) {
        return false;
      }
      seen.add(token);
      return true;
    });
};

const normalizeSubnetList = (value: string) => parseSubnetList(value).join(', ');

function renderDiscoverySettingsForm(options: { initialMode?: 'auto' | 'custom' } = {}) {
  const [discoveryEnabled, setDiscoveryEnabled] = createSignal(true);
  const [discoveryMode, setDiscoveryMode] = createSignal<'auto' | 'custom'>(
    options.initialMode ?? 'auto',
  );
  const [discoverySubnetDraft, setDiscoverySubnetDraft] = createSignal('');
  const [lastCustomSubnet, setLastCustomSubnet] = createSignal('');
  const [discoverySubnetError, setDiscoverySubnetError] = createSignal<string | undefined>();
  const [savingDiscoverySettings] = createSignal(false);
  const [envOverrides] = createSignal<Record<string, boolean>>({});

  const handleDiscoveryModeChange = vi.fn(async (mode: 'auto' | 'custom') => {
    setDiscoveryMode(mode);
    if (mode === 'auto') {
      setDiscoverySubnetDraft('');
    } else {
      setDiscoverySubnetDraft(normalizeSubnetList(lastCustomSubnet()));
    }
  });
  const commitDiscoverySubnet = vi.fn(async (value: string) => {
    setDiscoverySubnetDraft(normalizeSubnetList(value));
    return true;
  });

  render(() => (
    <DiscoverySettingsForm
      discoveryEnabled={discoveryEnabled}
      discoveryMode={discoveryMode}
      discoverySubnetDraft={discoverySubnetDraft}
      discoverySubnetError={discoverySubnetError}
      savingDiscoverySettings={savingDiscoverySettings}
      envOverrides={envOverrides}
      handleDiscoveryEnabledChange={async (enabled) => {
        setDiscoveryEnabled(enabled);
        return true;
      }}
      handleDiscoveryModeChange={handleDiscoveryModeChange}
      setDiscoveryMode={setDiscoveryMode}
      setDiscoverySubnetDraft={setDiscoverySubnetDraft}
      setDiscoverySubnetError={setDiscoverySubnetError}
      setLastCustomSubnet={setLastCustomSubnet}
      commitDiscoverySubnet={commitDiscoverySubnet}
      parseSubnetList={parseSubnetList}
      normalizeSubnetList={normalizeSubnetList}
      isValidCIDR={(value) => parseSubnetList(value).length > 0}
      currentDraftSubnetValue={() => discoverySubnetDraft()}
    />
  ));

  return {
    commitDiscoverySubnet,
    discoveryMode,
    discoverySubnetDraft,
    handleDiscoveryModeChange,
    setDiscoverySubnetError,
  };
}

describe('DiscoverySettingsForm', () => {
  afterEach(() => cleanup());

  it('switches scan scope when the custom subnets row is clicked', async () => {
    const { discoveryMode, handleDiscoveryModeChange } = renderDiscoverySettingsForm();

    const customScope = screen.getByRole('radio', { name: /Custom subnets \(targeted\)/i });
    fireEvent.click(customScope);

    await waitFor(() => expect(handleDiscoveryModeChange).toHaveBeenCalledWith('custom'));
    expect(discoveryMode()).toBe('custom');
    expect(customScope).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('button', { name: '192.168.1.0/24' })).toBeInTheDocument();
  });

  it('uses one tab stop and arrow keys to move and select within the scan scope group', async () => {
    const { discoveryMode, handleDiscoveryModeChange } = renderDiscoverySettingsForm();

    const autoScope = screen.getByRole('radio', { name: /Automatic scan \(full network scope\)/i });
    const customScope = screen.getByRole('radio', { name: /Custom subnets \(targeted\)/i });

    expect(autoScope).toHaveAttribute('tabindex', '0');
    expect(customScope).toHaveAttribute('tabindex', '-1');

    autoScope.focus();
    fireEvent.keyDown(autoScope, { key: 'ArrowDown' });

    await waitFor(() => expect(discoveryMode()).toBe('custom'));
    expect(customScope).toHaveFocus();
    expect(handleDiscoveryModeChange).toHaveBeenLastCalledWith('custom');
    expect(autoScope).toHaveAttribute('tabindex', '-1');
    expect(customScope).toHaveAttribute('tabindex', '0');

    fireEvent.keyDown(customScope, { key: 'ArrowRight' });

    await waitFor(() => expect(discoveryMode()).toBe('auto'));
    expect(autoScope).toHaveFocus();
    expect(handleDiscoveryModeChange).toHaveBeenLastCalledWith('auto');
  });

  it('commits a common custom subnet chip from the scan scope control', async () => {
    const { commitDiscoverySubnet, discoverySubnetDraft } = renderDiscoverySettingsForm({
      initialMode: 'custom',
    });

    fireEvent.click(screen.getByRole('button', { name: '192.168.0.0/24' }));

    await waitFor(() => expect(commitDiscoverySubnet).toHaveBeenCalledWith('192.168.0.0/24'));
    expect(discoverySubnetDraft()).toBe('192.168.0.0/24');
    expect(screen.getByLabelText('Discovery subnets')).toHaveValue('192.168.0.0/24');
  });

  it('adds and removes common networks without dropping earlier picks', async () => {
    const { commitDiscoverySubnet, discoverySubnetDraft } = renderDiscoverySettingsForm({
      initialMode: 'custom',
    });
    const first = screen.getByRole('button', { name: '192.168.0.0/24' });
    const second = screen.getByRole('button', { name: '10.0.0.0/24' });

    fireEvent.click(first);
    await waitFor(() => expect(first).toHaveAttribute('aria-pressed', 'true'));
    fireEvent.click(second);

    await waitFor(() =>
      expect(commitDiscoverySubnet).toHaveBeenLastCalledWith('192.168.0.0/24, 10.0.0.0/24'),
    );
    expect(second).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(first);
    await waitFor(() => expect(discoverySubnetDraft()).toBe('10.0.0.0/24'));
    expect(first).toHaveAttribute('aria-pressed', 'false');
    expect(second).toHaveAttribute('aria-pressed', 'true');
  });

  it('names the scanning switch and links a subnet error to its field', () => {
    const { setDiscoverySubnetError } = renderDiscoverySettingsForm({ initialMode: 'custom' });
    expect(screen.getByRole('button', { name: 'Automatic scanning' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );

    setDiscoverySubnetError('Use a subnet such as 192.168.1.0/24.');
    expect(screen.getByRole('alert')).toHaveTextContent('Use a subnet such as 192.168.1.0/24.');
    const field = document.getElementById('discoverySubnetInput');
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(field).toHaveAccessibleDescription(/Use a subnet such as/);
  });
});
