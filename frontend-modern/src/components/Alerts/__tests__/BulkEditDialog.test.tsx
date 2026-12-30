import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { temperatureStore } from '@/utils/temperature';
import { BulkEditDialog } from '../BulkEditDialog';

// Mock ThresholdSlider — renders a range input that calls onChange on input events
vi.mock('../../Workloads/ThresholdSlider', () => ({
  ThresholdSlider: (props: {
    type: string;
    min: number;
    max: number;
    value: number;
    disabled?: boolean;
    onChange: (v: number) => void;
  }) => (
    <input
      type="range"
      data-testid={`slider-${props.type}`}
      min={props.min}
      max={props.max}
      value={props.value}
      disabled={props.disabled}
      onInput={(e) => props.onChange(parseInt(e.currentTarget.value))}
    />
  ),
}));

afterEach(() => {
  temperatureStore.setUnit('celsius');
  cleanup();
});

// ---------------------------------------------------------------------------
// BulkEditDialog component
// ---------------------------------------------------------------------------
describe('BulkEditDialog', () => {
  const defaultProps = () => ({
    isOpen: true,
    onClose: vi.fn(),
    onSave: vi.fn(),
    selectedIds: ['vm-1', 'vm-2', 'vm-3'],
    columns: ['CPU %', 'Memory %', 'Net In MB/s'],
  });

  it('renders the dialog with correct item count', () => {
    const props = defaultProps();
    render(() => <BulkEditDialog {...props} />);

    expect(screen.getByText('Bulk Edit Settings')).toBeInTheDocument();
    expect(screen.getByText(/Applying changes to 3 items/)).toBeInTheDocument();
  });

  it('renders column labels for each column', () => {
    const props = defaultProps();
    render(() => <BulkEditDialog {...props} />);

    expect(screen.getByText('CPU %')).toBeInTheDocument();
    expect(screen.getByText('Memory %')).toBeInTheDocument();
    expect(screen.getByText('Net In MB/s')).toBeInTheDocument();
  });

  it('calls onClose when Cancel is clicked', () => {
    const props = defaultProps();
    render(() => <BulkEditDialog {...props} />);

    fireEvent.click(screen.getByText('Cancel'));
    expect(props.onClose).toHaveBeenCalledTimes(1);
  });

  it('disables Apply and shows no-changes summary until a threshold is staged', () => {
    const props = defaultProps();
    render(() => <BulkEditDialog {...props} />);

    const applyButton = screen.getByRole('button', { name: 'Apply to 3 items' });
    expect(applyButton).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent('No changes staged yet.');
    fireEvent.click(applyButton);
    expect(props.onSave).not.toHaveBeenCalled();
  });

  it('renders ThresholdSlider for cpu/memory/disk/temperature columns', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Memory %', 'Disk %', 'Temp °C'];
    render(() => <BulkEditDialog {...props} />);

    expect(screen.getByTestId('slider-cpu')).toBeInTheDocument();
    expect(screen.getByTestId('slider-memory')).toBeInTheDocument();
    expect(screen.getByTestId('slider-disk')).toBeInTheDocument();
    expect(screen.getByTestId('slider-temperature')).toBeInTheDocument();
  });

  it('renders number inputs for non-slider metrics', () => {
    const props = defaultProps();
    props.columns = ['Restart Count', 'Net In MB/s'];
    render(() => <BulkEditDialog {...props} />);

    const inputs = screen.getAllByRole('spinbutton');
    expect(inputs.length).toBe(2);
  });

  it('excludes backup and snapshot columns', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Backup', 'Snapshot'];
    render(() => <BulkEditDialog {...props} />);

    // CPU should render
    expect(screen.getByTestId('slider-cpu')).toBeInTheDocument();
    // Backup and Snapshot should NOT render as labels (they render null)
    expect(screen.queryByText('Backup')).not.toBeInTheDocument();
    expect(screen.queryByText('Snapshot')).not.toBeInTheDocument();
  });

  it('saves user-entered values via number input', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '5' } });

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({ restartCount: 5 });
  });

  it('saves user-entered values via slider', () => {
    const props = defaultProps();
    props.columns = ['CPU %'];
    render(() => <BulkEditDialog {...props} />);

    const slider = screen.getByTestId('slider-cpu');
    fireEvent.input(slider, { target: { value: '75' } });

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({ cpu: 75 });
  });

  it('returns to unstaged state when input is cleared (NaN)', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    const input = screen.getByRole('spinbutton');
    // Set a value first
    fireEvent.input(input, { target: { value: '10' } });
    expect(screen.getByRole('status')).toHaveTextContent('1 threshold change staged.');
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).not.toBeDisabled();
    // Then clear it
    fireEvent.input(input, { target: { value: '' } });

    expect(screen.getByRole('status')).toHaveTextContent('No changes staged yet.');
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).toBeDisabled();
    expect(props.onSave).not.toHaveBeenCalled();
  });

  it('shows Clear button with metric-specific accessible name only when a threshold is set', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    // Initially no Clear button
    expect(
      screen.queryByRole('button', { name: 'Clear Restart Count change' }),
    ).not.toBeInTheDocument();

    // Set a value
    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '42' } });

    // Clear button should appear with metric-specific accessible name
    expect(screen.getByRole('button', { name: 'Clear Restart Count change' })).toBeInTheDocument();
  });

  it('Clear button resets the threshold to undefined and disables Apply when nothing else is staged', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    // Set a value
    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '42' } });

    // Click Clear
    fireEvent.click(screen.getByRole('button', { name: 'Clear Restart Count change' }));

    expect(screen.getByText('Unchanged')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).toBeDisabled();
  });

  it('off toggle stages -1 for the metric and shows the Off state with metric-specific label', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    const toggle = screen.getByRole('button', { name: 'Restart Count alerts: On' });
    fireEvent.click(toggle);

    // Badge flips to Off and the staged value reads Off, not -1
    expect(screen.getByRole('button', { name: 'Restart Count alerts: Off' })).toBeInTheDocument();
    expect(screen.getByText('Off', { selector: 'span' })).toBeInTheDocument();

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({ restartCount: -1 });
  });

  it('re-enabling a metric stages an explicit threshold the save path can apply', () => {
    // An undefined entry means "unchanged" to the bulk save path, so staging
    // undefined here would leave every selected resource disabled while the
    // badge claimed On. Re-enabling therefore stages the metric's enabled
    // default.
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    fireEvent.click(screen.getByRole('button', { name: 'Restart Count alerts: On' }));
    fireEvent.click(screen.getByRole('button', { name: 'Restart Count alerts: Off' }));

    expect(screen.getByRole('button', { name: 'Restart Count alerts: On' })).toBeInTheDocument();
    expect(screen.queryByText('Unchanged')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({ restartCount: 3 });
  });

  it('Clear still returns a re-enabled metric to Unchanged', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    fireEvent.click(screen.getByRole('button', { name: 'Restart Count alerts: On' }));
    fireEvent.click(screen.getByRole('button', { name: 'Restart Count alerts: Off' }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear Restart Count change' }));

    expect(screen.getByText('Unchanged')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).toBeDisabled();
  });

  it('does not stage 0 through the numeric input', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    fireEvent.input(screen.getByRole('spinbutton'), { target: { value: '0' } });

    expect(screen.getByRole('button', { name: 'Restart Count alerts: On' })).toBeInTheDocument();
    expect(screen.getByText('Unchanged')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).toBeDisabled();
  });

  it('typing a value after turning a metric off replaces the staged -1', () => {
    const props = defaultProps();
    props.columns = ['Restart Count'];
    render(() => <BulkEditDialog {...props} />);

    fireEvent.click(screen.getByRole('button', { name: 'Restart Count alerts: On' }));
    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '7' } });

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({ restartCount: 7 });
  });

  it('displays Unchanged when threshold is not set, and unit-formatted values when staged', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Temp °C', 'Net In MB/s', 'Restart Count', 'Restart Window (s)'];
    render(() => <BulkEditDialog {...props} />);

    // Initially shows Unchanged for every metric and seats sliders at enabled defaults
    expect(screen.getAllByText('Unchanged')).toHaveLength(5);
    expect((screen.getByTestId('slider-cpu') as HTMLInputElement).value).toBe('80');
    expect((screen.getByTestId('slider-temperature') as HTMLInputElement).value).toBe('80');

    // Stage values across units
    fireEvent.input(screen.getByTestId('slider-cpu'), { target: { value: '85' } });
    fireEvent.input(screen.getByTestId('slider-temperature'), { target: { value: '70' } });
    fireEvent.input(screen.getByRole('spinbutton', { name: 'Net In MB/s threshold' }), {
      target: { value: '500' },
    });
    fireEvent.input(screen.getByRole('spinbutton', { name: 'Restart Count threshold' }), {
      target: { value: '12' },
    });
    fireEvent.input(screen.getByRole('spinbutton', { name: 'Restart Window (s) threshold' }), {
      target: { value: '300' },
    });

    expect(screen.getByText('85%')).toBeInTheDocument();
    expect(screen.getByText('70°C')).toBeInTheDocument();
    expect(screen.getByText('500 MB/s')).toBeInTheDocument();
    expect(screen.getByText('12')).toBeInTheDocument();
    expect(screen.getByText('300s')).toBeInTheDocument();
    expect(screen.queryByText('Unchanged')).not.toBeInTheDocument();

    // Respects Fahrenheit display preference on column headings, accessible names, and staged values
    temperatureStore.setUnit('fahrenheit');
    expect(screen.getByText('Temp °F')).toBeInTheDocument();
    expect(screen.queryByText('Temp °C')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Temp °F alerts: On' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Clear Temp °F change' })).toBeInTheDocument();
    expect(screen.getByText('158°F')).toBeInTheDocument();
  });

  it('resets thresholds when the dialog is reopened', () => {
    const onSave = vi.fn();
    const [isOpen, setIsOpen] = createSignal(true);

    render(() => (
      <BulkEditDialog
        isOpen={isOpen()}
        onClose={() => setIsOpen(false)}
        onSave={onSave}
        selectedIds={['a']}
        columns={['Restart Count']}
      />
    ));

    // Set a value
    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '50' } });

    // Close and reopen
    setIsOpen(false);
    setIsOpen(true);

    // After reopening, thresholds reset and Apply is disabled again with singular grammar
    expect(screen.getByText(/Applying changes to 1 item\./)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Apply to 1 item' })).toBeDisabled();
  });

  it('handles multiple columns with mixed input types', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Restart Count', 'Memory %'];
    render(() => <BulkEditDialog {...props} />);

    // Slider for CPU
    const cpuSlider = screen.getByTestId('slider-cpu');
    fireEvent.input(cpuSlider, { target: { value: '80' } });

    // Number input for Restart Count
    const input = screen.getByRole('spinbutton');
    fireEvent.input(input, { target: { value: '3' } });

    // Slider for Memory
    const memSlider = screen.getByTestId('slider-memory');
    fireEvent.input(memSlider, { target: { value: '60' } });

    fireEvent.click(screen.getByText(/Apply to 3 items/));
    expect(props.onSave).toHaveBeenCalledWith({
      cpu: 80,
      restartCount: 3,
      memory: 60,
    });
  });

  it('does not render when isOpen is false', () => {
    const props = defaultProps();
    props.isOpen = false;
    render(() => <BulkEditDialog {...props} />);

    // Dialog component wraps with <Show when={isOpen}>, so nothing renders
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('passes positive bounds for percentage metrics (1-100)', () => {
    const props = defaultProps();
    props.columns = ['CPU %'];
    render(() => <BulkEditDialog {...props} />);

    const slider = screen.getByTestId('slider-cpu') as HTMLInputElement;
    expect(slider.min).toBe('1');
    expect(slider.max).toBe('100');
  });

  it('passes canonical bounds for temperature metrics (1-150) matching inline editing', () => {
    const props = defaultProps();
    props.columns = ['Temp °C'];
    render(() => <BulkEditDialog {...props} />);

    const slider = screen.getByTestId('slider-temperature') as HTMLInputElement;
    expect(slider.min).toBe('1');
    expect(slider.max).toBe('150');
    expect(slider.value).toBe('80');
  });

  it('passes canonical bounds for restart metrics (restartCount 1-50, restartWindow 1-86400 step 1)', () => {
    const props = defaultProps();
    props.columns = ['Restart Count', 'Restart Window (s)'];
    render(() => <BulkEditDialog {...props} />);

    const countInput = screen.getByRole('spinbutton', {
      name: 'Restart Count threshold',
    }) as HTMLInputElement;
    expect(countInput.min).toBe('1');
    expect(countInput.max).toBe('50');
    expect(countInput.step).toBe('1');

    const windowInput = screen.getByRole('spinbutton', {
      name: 'Restart Window (s) threshold',
    }) as HTMLInputElement;
    expect(windowInput.min).toBe('1');
    expect(windowInput.max).toBe('86400');
    expect(windowInput.step).toBe('1');

    fireEvent.input(windowInput, { target: { value: '7200' } });
    expect(screen.getByText('7200s')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Apply to 3 items' }));
    expect(props.onSave).toHaveBeenCalledWith({ restartWindow: 7200 });
  });

  it('passes canonical bounds for snapshot size metrics (0.01-100000 step any) and formats GiB', () => {
    const props = defaultProps();
    props.columns = ['Warning Size (GiB)', 'Critical Size (GiB)'];
    render(() => <BulkEditDialog {...props} />);

    const warnInput = screen.getByRole('spinbutton', {
      name: 'Warning Size (GiB) threshold',
    }) as HTMLInputElement;
    expect(warnInput.min).toBe('0.01');
    expect(warnInput.max).toBe('100000');
    expect(warnInput.step).toBe('any');

    fireEvent.input(warnInput, { target: { value: '0.5' } });
    expect(screen.getByText('0.5 GiB')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Apply to 3 items' }));
    expect(props.onSave).toHaveBeenCalledWith({ warningSizeGiB: 0.5 });
  });

  it('passes canonical fallback bounds for unknown metrics (1-10000 step 1)', () => {
    const props = defaultProps();
    props.columns = ['Custom Widget'];
    render(() => <BulkEditDialog {...props} />);

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    expect(input.min).toBe('1');
    expect(input.max).toBe('10000');
    expect(input.step).toBe('1');
  });

  it('renders correct Apply button text with selectedIds count', () => {
    const props = defaultProps();
    props.selectedIds = ['a', 'b', 'c', 'd', 'e'];
    render(() => <BulkEditDialog {...props} />);

    expect(screen.getByText('Apply to 5 items')).toBeInTheDocument();
  });

  it('renders directly inside Dialog without a nested fixed overlay and links aria-labelledby', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Memory %'];
    render(() => <BulkEditDialog {...props} />);

    const dialog = screen.getByRole('dialog', { name: 'Bulk Edit Settings' });
    expect(dialog.querySelector('.fixed')).toBeNull();
    expect(dialog).toHaveAttribute('aria-labelledby');

    const cancelButton = screen.getByRole('button', { name: 'Cancel' });
    const applyButton = screen.getByRole('button', { name: /Apply to 3 items/ });
    expect(cancelButton.className).toContain('min-h-11');
    expect(cancelButton.className).toContain('focus-visible:ring-2');
    expect(applyButton.className).toContain('min-h-11');
    expect(applyButton.className).toContain('focus-visible:ring-2');
  });

  it('disables slider controls while a metric is toggled Off and re-enables them when toggled On', () => {
    const props = defaultProps();
    props.columns = ['CPU %'];
    render(() => <BulkEditDialog {...props} />);

    const slider = screen.getByTestId('slider-cpu') as HTMLInputElement;
    expect(slider.disabled).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: 'CPU % alerts: On' }));
    expect(slider.disabled).toBe(true);
    expect(screen.getByRole('button', { name: 'Clear CPU % change' }).className).toContain(
      'focus-visible:ring-2',
    );

    fireEvent.click(screen.getByRole('button', { name: 'CPU % alerts: Off' }));
    expect(slider.disabled).toBe(false);
  });

  it('renders ThresholdSlider for Disk Temp °C at 55°C default with canonical 1-150 bounds', () => {
    const props = defaultProps();
    props.columns = ['Disk Temp °C'];
    render(() => <BulkEditDialog {...props} />);

    const slider = screen.getByTestId('slider-temperature') as HTMLInputElement;
    expect(slider.min).toBe('1');
    expect(slider.max).toBe('150');
    expect(slider.value).toBe('55');

    fireEvent.input(slider, { target: { value: '64' } });
    expect(screen.getByText('64°C')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Apply to 3 items' }));
    expect(props.onSave).toHaveBeenCalledWith({ diskTemperature: 64 });
  });

  it('aligns throughput bounds (0.01-10000, step any) and saves fractional/high values', () => {
    const props = defaultProps();
    props.columns = ['Disk R MB/s', 'Net In MB/s'];
    render(() => <BulkEditDialog {...props} />);

    const [diskReadInput, netInInput] = screen.getAllByRole('spinbutton') as HTMLInputElement[];
    expect(diskReadInput.min).toBe('0.01');
    expect(diskReadInput.max).toBe('10000');
    expect(diskReadInput.step).toBe('any');

    fireEvent.input(diskReadInput, { target: { value: '0.5' } });
    fireEvent.input(netInInput, { target: { value: '2500' } });
    fireEvent.click(screen.getByRole('button', { name: 'Apply to 3 items' }));
    expect(props.onSave).toHaveBeenCalledWith({ diskRead: 0.5, networkIn: 2500 });
  });

  it('shows inline validation and blocks Apply on out-of-range numeric edits until cleared or fixed', () => {
    const props = defaultProps();
    props.columns = ['CPU %', 'Usage %'];
    render(() => <BulkEditDialog {...props} />);

    // Stage a valid CPU slider change first
    fireEvent.input(screen.getByTestId('slider-cpu'), { target: { value: '88' } });
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).not.toBeDisabled();

    // Enter an out-of-range Usage % value
    const usageInput = screen.getByRole('spinbutton', { name: 'Usage % threshold' });
    fireEvent.input(usageInput, { target: { value: '150' } });

    expect(usageInput).toHaveAttribute('aria-invalid', 'true');
    const errorEl = screen.getByRole('alert');
    expect(errorEl).toHaveTextContent('Enter a value between 1 and 100.');
    expect(usageInput).toHaveAttribute('aria-describedby', errorEl.id);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Fix 1 out-of-range value before applying.',
    );
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).toBeDisabled();

    // Clear removes the error and re-enables Apply for the staged CPU change
    fireEvent.click(screen.getByRole('button', { name: 'Clear Usage % change' }));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(usageInput).not.toHaveAttribute('aria-invalid');
    expect(screen.getByRole('button', { name: 'Apply to 3 items' })).not.toBeDisabled();
  });
});
