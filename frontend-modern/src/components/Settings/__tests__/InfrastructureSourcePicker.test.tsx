import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { InfrastructureSourcePicker } from '../InfrastructureSourcePicker';

describe('InfrastructureSourcePicker', () => {
  afterEach(() => {
    cleanup();
  });

  it('labels admitted VMware as Preview and keeps Pulse Agent on the host profile path', () => {
    render(() => <InfrastructureSourcePicker onSelectStep={vi.fn()} />);

    expect(screen.getByPlaceholderText('Search sources, devices, services...')).toBeInTheDocument();
    // Picker now leads with API detection and agent installation; endpoint
    // probes live under Settings -> Monitoring -> Availability checks.
    expect(screen.getByText('Choose how Pulse should connect')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Monitor network endpoint/i })).toBeNull();
    expect(screen.getByText('Or pick a specific source')).toBeInTheDocument();
    // VMware lives behind 'Show more sources' since it is a less common
    // homelab choice; expand the long tail to verify the Preview badge still
    // renders for it.
    fireEvent.click(screen.getByRole('button', { name: /Show \d+ more sources?/i }));
    expect(screen.getByText('Preview')).toBeInTheDocument();
    expect(screen.queryByText('Available now')).toBeNull();
    expect(screen.getByText('Unraid')).toBeInTheDocument();
    expect(screen.queryByText('Linux, macOS, Windows host')).toBeNull();
    expect(screen.getByText('Array health, disks, Docker, host telemetry')).toBeInTheDocument();
    expect(screen.queryByText('Agent telemetry')).toBeNull();
  });

  it('routes user-facing catalog choices into the canonical setup flow', () => {
    const onSelectStep = vi.fn();
    render(() => <InfrastructureSourcePicker onSelectStep={onSelectStep} />);

    const unraidButton = screen.getByText('Unraid').closest('button');
    expect(unraidButton).not.toBeNull();
    fireEvent.click(unraidButton!);
    expect(onSelectStep).toHaveBeenLastCalledWith('unraid');

    const trueNasButton = screen.getByText('TrueNAS SCALE').closest('button');
    expect(trueNasButton).not.toBeNull();
    fireEvent.click(trueNasButton!);
    expect(onSelectStep).toHaveBeenLastCalledWith('truenas');
  });

  it('filters the catalog by user-recognizable names and aliases', () => {
    const onSelectStep = vi.fn();
    render(() => <InfrastructureSourcePicker onSelectStep={onSelectStep} />);

    fireEvent.input(screen.getByPlaceholderText('Search sources, devices, services...'), {
      target: { value: 'nas' },
    });

    expect(screen.getByText('Matching choices')).toBeInTheDocument();
    expect(screen.getByText('TrueNAS SCALE')).toBeInTheDocument();
    expect(screen.getByText('Unraid')).toBeInTheDocument();
    expect(screen.queryByText('VMware vCenter')).toBeNull();

    fireEvent.input(screen.getByPlaceholderText('Search sources, devices, services...'), {
      target: { value: 'mqtt' },
    });

    expect(screen.queryByText('Network endpoint')).toBeNull();

    fireEvent.input(screen.getByPlaceholderText('Search sources, devices, services...'), {
      target: { value: 'windows' },
    });

    const hostButton = screen.getByText('Linux, macOS, Windows host').closest('button');
    expect(hostButton).not.toBeNull();
    fireEvent.click(hostButton!);
    expect(onSelectStep).toHaveBeenLastCalledWith('linux-host');
  });

  it('hands an address to detection only on request and keeps its original case', () => {
    const detect = vi.fn();
    render(() => (
      <InfrastructureSourcePicker onSelectStep={vi.fn()} onDetectApiPlatform={detect} />
    ));
    const search = screen.getByRole('textbox', { name: 'Search infrastructure type' });
    const handoff = () => screen.queryByRole('button', { name: 'Use as API address' });
    fireEvent.input(search, { target: { value: 'laser printer' } });
    expect(screen.getByText(/No matching source/)).toHaveTextContent(/Docker/);
    expect(handoff()).toBeNull();
    fireEvent.input(search, { target: { value: '  https://NAS.example.test/Case  ' } });
    fireEvent.keyDown(search, { key: 'Enter' });
    expect(detect).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Use as API address' }));
    expect(detect.mock.calls).toEqual([['https://NAS.example.test/Case']]);

    fireEvent.input(search, { target: { value: 'docker' } });
    expect(handoff()).toBeNull();
    fireEvent.input(search, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /^Detect API platform/ }));
    expect(detect).toHaveBeenLastCalledWith();
  });

  it('keeps a missed search recoverable without a detection handler', () => {
    render(() => <InfrastructureSourcePicker onSelectStep={vi.fn()} />);
    const search = screen.getByRole('textbox', { name: 'Search infrastructure type' });
    fireEvent.input(search, { target: { value: '192.0.2.9' } });
    expect(screen.queryByRole('button', { name: 'Use as API address' })).toBeNull();
    expect(screen.getByText(/No matching source/)).not.toHaveTextContent(/endpoint address/);
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect(screen.getByText('TrueNAS SCALE')).toBeVisible();
  });

  it('finds the Docker source when searching for Podman', () => {
    const onSelectStep = vi.fn();
    render(() => <InfrastructureSourcePicker onSelectStep={onSelectStep} />);
    fireEvent.input(screen.getByPlaceholderText('Search sources, devices, services...'), {
      target: { value: 'podman' },
    });
    fireEvent.click(screen.getByText('Docker').closest('button')!);
    expect(onSelectStep).toHaveBeenLastCalledWith('docker');
  });

  it('moves to the first added source when more sources are shown', async () => {
    render(() => <InfrastructureSourcePicker onSelectStep={vi.fn()} />);
    const before = new Set(screen.getAllByRole('button'));
    const more = screen.getByRole('button', { name: /Show \d+ more sources?/i });
    more.focus();
    fireEvent.click(more);
    await waitFor(() => expect(document.body).not.toHaveFocus());
    expect(before.has(document.activeElement as HTMLElement)).toBe(false);
  });
});
