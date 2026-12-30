import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { For, createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  FilterMobileToggleButton,
  FilterPopoverTrigger,
  FilterToolbarPanel,
  FilterSegmentedControl,
  LabeledFilterSelect,
  LabeledFilterToggleGroup,
  isCompactFilterToggleGroupEligible,
  filterPanelDefaultWidthClass,
  filterPanelClass,
  resolveFilterSelectDomValue,
} from './FilterToolbar';
import { FilterBar } from './FilterBar/FilterBar';
import type { FilterDef } from './FilterBar/filterCatalog';

describe('FilterHeader', () => {
  afterEach(() => {
    cleanup();
  });

  it('keeps segmented controls on value callbacks while forwarding div attributes', async () => {
    const onChange = vi.fn();
    render(() => (
      <FilterSegmentedControl
        value="all"
        onChange={onChange}
        options={[
          { value: 'all', label: 'All' },
          { value: 'warnings', label: 'Warnings' },
        ]}
        data-testid="segmented-control"
      />
    ));

    expect(screen.getByTestId('segmented-control')).toBeInTheDocument();
    screen.getByRole('button', { name: 'Warnings' }).click();
    expect(onChange).toHaveBeenCalledWith('warnings');
  });

  it('preserves segmented-control focus and selection across live label projections', () => {
    const [healthyCount, setHealthyCount] = createSignal(1);
    const [selected, setSelected] = createSignal('online');
    const onChange = vi.fn();
    render(() => (
      <FilterSegmentedControl
        value={selected()}
        onChange={(next) => {
          setSelected(next);
          onChange(next);
        }}
        options={[
          {
            value: 'online',
            label: <span>Healthy {healthyCount()}</span>,
            ariaLabel: `Healthy, ${healthyCount()}`,
          },
          {
            value: 'degraded',
            label: <span>Degraded {1 - healthyCount()}</span>,
            ariaLabel: `Degraded, ${1 - healthyCount()}`,
          },
        ]}
      />
    ));
    const healthy = screen.getByRole('button', { name: 'Healthy, 1' });
    const degraded = screen.getByRole('button', { name: 'Degraded, 0' });
    healthy.focus();
    setHealthyCount(0);
    expect(screen.getByRole('button', { name: 'Healthy, 0' })).toBe(healthy);
    // The toolbar names its own choices, so none gets a second, hidden name.
    expect(healthy).toHaveAttribute('aria-label', 'Healthy, 0');
    expect(healthy).toHaveTextContent(/^Healthy 0$/);
    expect(document.activeElement).toBe(healthy);
    expect(healthy).toHaveAttribute('aria-pressed', 'true');
    degraded.click();
    expect(onChange).toHaveBeenCalledExactlyOnceWith('degraded');
    expect(healthy).toHaveAttribute('aria-pressed', 'false');
    expect(degraded).toHaveAttribute('aria-pressed', 'true');
    degraded.focus();
    setHealthyCount(1);
    expect(screen.getByRole('button', { name: 'Degraded, 0' })).toBe(degraded);
    expect(document.activeElement).toBe(degraded);
    expect(degraded).toHaveAttribute('aria-pressed', 'true');
  });

  it('uses labeled toggle groups for compact stable filter choices', () => {
    const onChange = vi.fn();
    render(() => (
      <LabeledFilterToggleGroup
        id="status-filter"
        label="Status"
        value="all"
        onChange={onChange}
        options={[
          { value: 'all', label: 'All' },
          { value: 'running', label: 'Running' },
          { value: 'stopped', label: 'Stopped' },
        ]}
      />
    ));

    const statusGroup = screen.getByRole('group', { name: 'Status' });
    expect(statusGroup).toBeInTheDocument();
    expect(statusGroup).toHaveClass('hidden');
    expect(statusGroup).toHaveClass('xl:inline-flex');
    const fallbackSelect = screen.getByLabelText('Status', { selector: 'select' });
    expect(fallbackSelect).toBeInTheDocument();
    const fallbackLabel = document.querySelector(`label[for="${fallbackSelect.id}"]`);
    expect(fallbackLabel?.parentElement).toHaveClass('xl:hidden');
    const runningButton = screen.getByRole('button', { name: 'Running' });
    expect(runningButton).toHaveAttribute('aria-pressed', 'false');

    runningButton.click();

    expect(onChange).toHaveBeenCalledWith('running');
    expect(
      isCompactFilterToggleGroupEligible([
        { value: 'all', label: 'All' },
        { value: 'running', label: 'Running' },
        { value: 'degraded', label: 'Degraded' },
        { value: 'stopped', label: 'Stopped' },
      ]),
    ).toBe(true);
    expect(
      isCompactFilterToggleGroupEligible([
        { value: 'all', label: 'All' },
        { value: 'one', label: 'One' },
        { value: 'two', label: 'Two' },
        { value: 'three', label: 'Three' },
        { value: 'four', label: 'Four' },
      ]),
    ).toBe(true);
    expect(
      isCompactFilterToggleGroupEligible([
        { value: 'all', label: 'All' },
        { value: 'one', label: 'One' },
        { value: 'two', label: 'Two' },
        { value: 'three', label: 'Three' },
        { value: 'four', label: 'Four' },
        { value: 'five', label: 'Five' },
      ]),
    ).toBe(false);
  });

  it('keeps controlled select state when options materialize asynchronously', async () => {
    const [options, setOptions] = createSignal<{ value: string; label: string }[]>([]);

    render(() => (
      <>
        <button
          type="button"
          onClick={() =>
            setOptions([
              { value: 'all', label: 'All platforms' },
              { value: 'truenas', label: 'TrueNAS' },
            ])
          }
        >
          Load options
        </button>
        <LabeledFilterSelect label="Platform" value="truenas" data-testid="platform-filter">
          <For each={options()}>
            {(option) => <option value={option.value}>{option.label}</option>}
          </For>
        </LabeledFilterSelect>
      </>
    ));

    const select = screen.getByTestId('platform-filter') as HTMLSelectElement;
    expect(select.value).toBe('');

    screen.getByRole('button', { name: 'Load options' }).click();

    await waitFor(() => expect(select.value).toBe('truenas'));
    expect((screen.getByRole('option', { name: 'TrueNAS' }) as HTMLOptionElement).selected).toBe(
      true,
    );
  });

  it('keeps stale controlled select values out of the native DOM value', () => {
    expect(resolveFilterSelectDomValue('proxmox-pve', ['', 'docker'])).toBe('');
    expect(resolveFilterSelectDomValue('docker', ['', 'docker'])).toBe('docker');
    expect(resolveFilterSelectDomValue(undefined, ['', 'docker'])).toBeUndefined();
  });

  it('keeps the label association current when a dynamic select id changes', async () => {
    const [mode, setMode] = createSignal<'node' | 'k8s'>('node');
    const filterConfig = () =>
      mode() === 'node'
        ? {
            id: 'workloads-node-filter',
            label: 'Node',
            options: [{ value: '', label: 'All nodes' }],
          }
        : {
            id: 'workloads-k8s-context-filter',
            label: 'K8s cluster',
            options: [{ value: '', label: 'All K8s clusters' }],
          };

    render(() => (
      <>
        <button type="button" onClick={() => setMode('k8s')}>
          Show pods
        </button>
        <LabeledFilterSelect
          id={filterConfig().id}
          label={filterConfig().label}
          value=""
          data-testid="dynamic-filter"
        >
          <For each={filterConfig().options}>
            {(option) => <option value={option.value}>{option.label}</option>}
          </For>
        </LabeledFilterSelect>
      </>
    ));

    expect(screen.getByLabelText('Node')).toBe(screen.getByTestId('dynamic-filter'));

    screen.getByRole('button', { name: 'Show pods' }).click();

    await waitFor(() =>
      expect(screen.getByLabelText('K8s cluster')).toBe(screen.getByTestId('dynamic-filter')),
    );
  });

  it('keeps shared filter popovers above nested table and card shells', () => {
    expect(filterPanelClass).toContain('absolute');
    expect(filterPanelClass).toContain('z-80');
    expect(filterPanelClass).not.toContain('w-[min(40rem,calc(100vw-2rem))]');
    expect(filterPanelDefaultWidthClass).toContain('w-[min(40rem,calc(100vw-2rem))]');
  });

  it('keeps the mobile Filters button a phone-sized touch target with its active count', () => {
    render(() => <FilterMobileToggleButton count={2} />);

    const button = screen.getByRole('button', { name: /Filters/ });
    expect(button).toHaveClass('min-h-11');
    expect(button).toHaveClass('sm:min-h-10');
    expect(button).toHaveTextContent('2');
  });

  it('keeps peer popover triggers aligned and exposes their disclosure state', () => {
    const [open, setOpen] = createSignal(false);
    render(() => (
      <FilterPopoverTrigger
        open={open()}
        onClick={() => setOpen((current) => !current)}
        aria-expanded={open()}
      >
        Saved
      </FilterPopoverTrigger>
    ));

    const trigger = screen.getByRole('button', { name: 'Saved' });
    const chevron = trigger.querySelector('svg');
    expect(trigger).toHaveClass('min-h-11');
    expect(trigger).toHaveClass('sm:h-7');
    expect(trigger).toHaveClass('sm:min-h-0');
    expect(trigger).toHaveClass('text-base-content');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(chevron).not.toHaveClass('rotate-180');

    trigger.click();

    expect(trigger).toHaveAttribute('aria-expanded', 'true');
    expect(chevron).toHaveClass('rotate-180');
  });

  it('allows narrow shared popovers to opt out of the default wide panel width', () => {
    render(() => (
      <FilterToolbarPanel widthClass="w-56 max-w-[calc(100vw-2rem)]" data-testid="panel">
        Panel
      </FilterToolbarPanel>
    ));

    const panel = screen.getByTestId('panel');
    expect(panel).toHaveClass('w-56');
    expect(panel).toHaveClass('max-w-[calc(100vw-2rem)]');
    expect(panel).not.toHaveClass('w-[min(40rem,calc(100vw-2rem))]');
  });
});

describe('A folded FilterBar', () => {
  afterEach(cleanup);

  it('opens on the word the button shows, and folds away again', () => {
    const type: FilterDef = {
      id: 'type',
      label: 'Type',
      inline: true,
      value: () => 'all',
      setValue: () => {},
      defaultValue: 'all',
      options: () => [
        { value: 'all', label: 'All' },
        { value: 'vm', label: 'VMs' },
      ],
    };
    const [total, setTotal] = createSignal(3);
    render(() => (
      <FilterBar
        search={{ value: () => '', setValue: () => {}, placeholder: 'Search' }}
        filters={[type]}
        isMobile={() => false}
        folded={() => total() < 12}
      />
    ));

    const group = () => screen.queryByRole('group', { name: 'Type' });
    const button = screen.getByRole('button', { name: 'Filters' });
    fireEvent.click(button);
    expect(group()).toBeInTheDocument();
    fireEvent.click(button);
    expect(group()).toBeNull();

    // A list that grows past the limit gets its filters without being asked.
    setTotal(12);
    expect(group()).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Filters' })).toBeNull();
  });
});
