import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { CollapsibleSection } from '../CollapsibleSection';
import {
  ALERT_THRESHOLDS_SECTION_DISABLED_LABEL,
  ALERT_THRESHOLDS_SECTION_UNSAVED_CHANGES_TITLE,
} from '@/utils/alertThresholdsSectionPresentation';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

afterEach(() => {
  cleanup();
});

// ---------------------------------------------------------------------------
// CollapsibleSection
// ---------------------------------------------------------------------------
describe('CollapsibleSection', () => {
  it('renders title and children when expanded', () => {
    render(() => (
      <CollapsibleSection id="test" title="Nodes">
        <p>Child content</p>
      </CollapsibleSection>
    ));

    expect(screen.getByText('Nodes')).toBeInTheDocument();
    expect(screen.getByText('Child content')).toBeInTheDocument();
  });

  it('states the default limits in the collapsed header, except while disabled', () => {
    const [disabled, setDisabled] = createSignal(false);
    const { container } = render(() => (
      <CollapsibleSection
        id="guests"
        title="VMs & Containers"
        collapsed
        defaultsSummary="Defaults: CPU 80% · Memory 85% · Disk 90%"
        isGloballyDisabled={disabled()}
      >
        <p>Rows</p>
      </CollapsibleSection>
    ));

    const summary = () => container.querySelector('[data-thresholds-defaults-summary]');
    expect(summary()?.textContent).toBe('Defaults: CPU 80% · Memory 85% · Disk 90%');
    expect(summary()?.closest('button')?.getAttribute('aria-expanded')).toBe('false');

    setDisabled(true);
    expect(summary()).toBeNull();
    expect(screen.getByText(ALERT_THRESHOLDS_SECTION_DISABLED_LABEL)).toBeInTheDocument();
  });

  it('uses default data-testid from id prop', () => {
    const { container } = render(() => (
      <CollapsibleSection id="vms" title="VMs">
        <span />
      </CollapsibleSection>
    ));

    expect(container.querySelector('[data-testid="section-vms"]')).toBeInTheDocument();
  });

  it('uses custom testId when provided', () => {
    const { container } = render(() => (
      <CollapsibleSection id="vms" title="VMs" testId="custom-id">
        <span />
      </CollapsibleSection>
    ));

    expect(container.querySelector('[data-testid="custom-id"]')).toBeInTheDocument();
  });

  it('shows resource count badge when resourceCount is provided', () => {
    render(() => (
      <CollapsibleSection id="vms" title="VMs" resourceCount={5}>
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByText('5')).toBeInTheDocument();
  });

  it('does not show resource count badge when resourceCount is undefined', () => {
    const { container } = render(() => (
      <CollapsibleSection id="vms" title="VMs">
        <span />
      </CollapsibleSection>
    ));

    // No badge element should exist — the rounded-full badge span is only rendered conditionally
    const badges = container.querySelectorAll('span.rounded-full');
    // Filter to count badges specifically (they contain numeric text)
    const countBadges = Array.from(badges).filter((el) => /^\d+$/.test(el.textContent || ''));
    expect(countBadges.length).toBe(0);
  });

  it('shows resource count badge for zero count', () => {
    render(() => (
      <CollapsibleSection id="vms" title="VMs" resourceCount={0}>
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByText('0')).toBeInTheDocument();
  });

  it('sets aria-expanded=true when section is expanded (default)', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title">
        <span />
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    expect(button).toHaveAttribute('aria-expanded', 'true');
  });

  it('sets aria-expanded=false when collapsed prop is true', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" collapsed={true}>
        <span />
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    expect(button).toHaveAttribute('aria-expanded', 'false');

    const panel = document.getElementById('section-content-test');
    expect(panel).toHaveAttribute('inert');
    expect(panel).toHaveAttribute('aria-hidden', 'true');
  });

  it('keeps expanded content exposed to keyboard and assistive technology users', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title">
        <button type="button">Child action</button>
      </CollapsibleSection>
    ));

    const panel = document.getElementById('section-content-test');
    expect(panel).not.toHaveAttribute('inert');
    expect(panel).not.toHaveAttribute('aria-hidden');
  });

  it('sets aria-controls to match content element id', () => {
    render(() => (
      <CollapsibleSection id="my-section" title="Title">
        <span />
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    expect(button).toHaveAttribute('aria-controls', 'section-content-my-section');
  });

  it('toggles collapsed state on click in uncontrolled mode', () => {
    const onToggle = vi.fn();
    render(() => (
      <CollapsibleSection id="test" title="Title" onToggle={onToggle}>
        <span />
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    // Initially expanded (collapsed=false)
    expect(button).toHaveAttribute('aria-expanded', 'true');

    fireEvent.click(button);
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(onToggle).toHaveBeenNthCalledWith(1, true); // now collapsed
    expect(button).toHaveAttribute('aria-expanded', 'false');
    expect(document.getElementById('section-content-test')).toHaveAttribute('inert');

    fireEvent.click(button);
    expect(onToggle).toHaveBeenCalledTimes(2);
    expect(onToggle).toHaveBeenNthCalledWith(2, false); // now expanded again
    expect(button).toHaveAttribute('aria-expanded', 'true');
    expect(document.getElementById('section-content-test')).not.toHaveAttribute('inert');
  });

  it('respects controlled collapsed prop over local state', () => {
    const onToggle = vi.fn();
    // Controlled: always collapsed
    render(() => (
      <CollapsibleSection id="test" title="Title" collapsed={true} onToggle={onToggle}>
        <span />
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    expect(button).toHaveAttribute('aria-expanded', 'false');

    // Click will call onToggle but since collapsed prop is still true, aria-expanded stays false
    fireEvent.click(button);
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect(onToggle).toHaveBeenNthCalledWith(1, false); // wants to expand
    // Since the controlled prop is still true, the section stays collapsed
    expect(button).toHaveAttribute('aria-expanded', 'false');
  });

  it('preserves an edited threshold across controlled collapse and reopen', () => {
    const [collapsed, setCollapsed] = createSignal(true);
    render(() => (
      <CollapsibleSection
        id="snapshots"
        title="Snapshot Age"
        collapsed={collapsed()}
        onToggle={setCollapsed}
      >
        <label>
          Warning days
          <input type="number" value="7" />
        </label>
      </CollapsibleSection>
    ));

    const disclosure = screen.getByRole('button', { name: 'Snapshot Age' });
    const panel = document.getElementById(disclosure.getAttribute('aria-controls')!);
    expect(panel).toHaveAttribute('inert');
    expect(panel).toHaveAttribute('aria-hidden', 'true');

    fireEvent.click(disclosure);
    expect(disclosure).toHaveAttribute('aria-expanded', 'true');
    expect(panel).not.toHaveAttribute('inert');
    expect(panel).not.toHaveAttribute('aria-hidden');
    const input = screen.getByRole('spinbutton', { name: 'Warning days' });
    fireEvent.input(input, { target: { value: '14' } });

    fireEvent.click(disclosure);
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    expect(panel).toHaveAttribute('inert');
    expect(panel).toHaveAttribute('aria-hidden', 'true');

    fireEvent.click(disclosure);
    expect(disclosure).toHaveAttribute('aria-expanded', 'true');
    expect(panel).not.toHaveAttribute('inert');
    expect(panel).not.toHaveAttribute('aria-hidden');
    expect(screen.getByRole('spinbutton', { name: 'Warning days' })).toBe(input);
    expect(input).toHaveValue(14);
  });

  it('shows "Disabled" badge when isGloballyDisabled is true', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" isGloballyDisabled={true}>
        <span />
      </CollapsibleSection>
    ));

    const badge = screen.getByText(ALERT_THRESHOLDS_SECTION_DISABLED_LABEL);
    expect(badge).toBeInTheDocument();
    expect(badge.className).toContain('text-amber-950');
    expect(badge.className).toContain('bg-amber-100');
  });

  it('does not show "Disabled" badge by default', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title">
        <span />
      </CollapsibleSection>
    ));

    expect(screen.queryByText(ALERT_THRESHOLDS_SECTION_DISABLED_LABEL)).not.toBeInTheDocument();
  });

  it('shows unsaved changes indicator when hasChanges is true', () => {
    const { container } = render(() => (
      <CollapsibleSection id="test" title="Title" hasChanges={true}>
        <span />
      </CollapsibleSection>
    ));

    const dot = container.querySelector(
      `[title="${ALERT_THRESHOLDS_SECTION_UNSAVED_CHANGES_TITLE}"]`,
    );
    expect(dot).toBeInTheDocument();
  });

  it('does not show unsaved changes indicator by default', () => {
    const { container } = render(() => (
      <CollapsibleSection id="test" title="Title">
        <span />
      </CollapsibleSection>
    ));

    const dot = container.querySelector(
      `[title="${ALERT_THRESHOLDS_SECTION_UNSAVED_CHANGES_TITLE}"]`,
    );
    expect(dot).not.toBeInTheDocument();
  });

  it('shows subtitle when provided', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" subtitle="Some description">
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByText('Some description')).toBeInTheDocument();
  });

  it('shows icon when provided', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" icon={<span data-testid="custom-icon">IC</span>}>
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByTestId('custom-icon')).toBeInTheDocument();
  });

  it('shows empty message when resourceCount is 0 and expanded', () => {
    render(() => (
      <CollapsibleSection
        id="test"
        title="Title"
        resourceCount={0}
        emptyMessage="No resources found"
      >
        <span>Children</span>
      </CollapsibleSection>
    ));

    expect(screen.getByText('No resources found')).toBeInTheDocument();
  });

  it('does not show empty message when resourceCount is 0 but collapsed', () => {
    render(() => (
      <CollapsibleSection
        id="test"
        title="Title"
        resourceCount={0}
        collapsed={true}
        emptyMessage="No resources found"
      >
        <span>Children</span>
      </CollapsibleSection>
    ));

    // The empty message should not appear since the section is collapsed
    // (content is hidden via max-h-0 opacity-0, but the DOM element may exist)
    // The showEmpty() check requires isCollapsed() === false
    expect(screen.queryByText('No resources found')).not.toBeInTheDocument();
  });

  it('shows children when resourceCount > 0', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" resourceCount={3} emptyMessage="No resources">
        <span>Actual content</span>
      </CollapsibleSection>
    ));

    expect(screen.getByText('Actual content')).toBeInTheDocument();
    expect(screen.queryByText('No resources')).not.toBeInTheDocument();
  });

  it('shows children when no emptyMessage is provided even if resourceCount is 0', () => {
    render(() => (
      <CollapsibleSection id="test" title="Title" resourceCount={0}>
        <span>Fallback content</span>
      </CollapsibleSection>
    ));

    expect(screen.getByText('Fallback content')).toBeInTheDocument();
  });

  it('renders a Reset filters action inside the empty state when onClearFilters is provided', () => {
    const onClearFilters = vi.fn();
    render(() => (
      <CollapsibleSection
        id="test"
        title="PBS Servers"
        resourceCount={0}
        emptyMessage="No PBS servers match the current filters."
        onClearFilters={onClearFilters}
      >
        <span>Hidden children</span>
      </CollapsibleSection>
    ));

    const resetButton = screen.getByRole('button', { name: 'Reset filters' });
    expect(resetButton.className).toContain('min-h-11');
    fireEvent.click(resetButton);
    expect(onClearFilters).toHaveBeenCalledTimes(1);
  });

  it('renders custom emptyAction ahead of onClearFilters when provided', () => {
    const onClearFilters = vi.fn();
    render(() => (
      <CollapsibleSection
        id="test"
        title="Title"
        resourceCount={0}
        emptyMessage="No items"
        emptyAction={<button type="button">Custom recovery</button>}
        onClearFilters={onClearFilters}
      >
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByRole('button', { name: 'Custom recovery' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Reset filters' })).not.toBeInTheDocument();
  });

  it('renders headerActions and clicking them does not toggle the section', () => {
    const onToggle = vi.fn();
    const actionClick = vi.fn();
    render(() => (
      <CollapsibleSection
        id="test"
        title="Title"
        onToggle={onToggle}
        headerActions={<button onClick={actionClick}>Edit</button>}
      >
        <span />
      </CollapsibleSection>
    ));

    const toggleButton = screen.getByRole('button', { name: 'Title' });
    const editButton = screen.getByRole('button', { name: 'Edit' });
    expect(toggleButton).not.toContainElement(editButton);

    fireEvent.click(editButton);

    expect(actionClick).toHaveBeenCalledTimes(1);
    // onToggle should NOT fire because the actions container uses stopPropagation
    expect(onToggle).not.toHaveBeenCalled();
  });

  it('uses the title as a semantic section heading', () => {
    render(() => (
      <CollapsibleSection id="test" title="Node thresholds">
        <span />
      </CollapsibleSection>
    ));

    expect(screen.getByRole('heading', { level: 3, name: 'Node thresholds' })).toBeInTheDocument();
  });

  it('applies globally disabled styling', () => {
    const { container } = render(() => (
      <CollapsibleSection id="test" title="Title" isGloballyDisabled={true}>
        <span />
      </CollapsibleSection>
    ));

    const wrapper = container.querySelector('[data-testid="section-test"]')!;
    expect(wrapper.className).toContain('border-border');
    expect(wrapper.className).toContain('bg-surface-alt');
    expect(wrapper.className).toContain(ALERT_THRESHOLDS_DIMMED_CLASS);
  });

  it('applies hasChanges ring styling', () => {
    const { container } = render(() => (
      <CollapsibleSection id="test" title="Title" hasChanges={true}>
        <span />
      </CollapsibleSection>
    ));

    const wrapper = container.querySelector('[data-testid="section-test"]')!;
    expect(wrapper.className).toContain('ring-2');
    expect(wrapper.className).toContain('ring-blue-400/50');
    expect(wrapper.className).not.toContain('ring-opacity-50');
  });
});

// ---------------------------------------------------------------------------
// CollapsibleSection — aria-controls target existence
// ---------------------------------------------------------------------------
describe('CollapsibleSection aria-controls', () => {
  it('aria-controls value matches an existing content element id', () => {
    const { container } = render(() => (
      <CollapsibleSection id="verify" title="Verify">
        <span>Content</span>
      </CollapsibleSection>
    ));

    const button = screen.getByRole('button');
    const controlsId = button.getAttribute('aria-controls')!;
    const contentEl = container.querySelector(`#${controlsId}`);
    expect(contentEl).toBeInTheDocument();
  });
});
