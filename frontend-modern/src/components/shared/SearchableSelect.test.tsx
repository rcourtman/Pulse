import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SearchableSelect } from './SearchableSelect';

const options = Array.from({ length: 120 }, (_, index) => ({
  id: `vm-${index}`,
  label: `web-${index} · vm · ${index % 2 ? 'Staging' : 'Production'}`,
}));

const renderSelect = (onChange = vi.fn()) => {
  const [value, setValue] = createSignal('vm-0');
  render(() => (
    <SearchableSelect
      label="Resource"
      optionNoun="resource"
      options={options}
      value={value()}
      onChange={(id) => {
        onChange(id);
        setValue(id);
      }}
    />
  ));
  return { onChange, field: screen.getByRole('combobox', { name: 'Resource' }) };
};

describe('SearchableSelect', () => {
  afterEach(cleanup);

  it('shows a bounded list and narrows it by every typed word', () => {
    const { field, onChange } = renderSelect();
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();

    fireEvent.click(field);
    expect(screen.getAllByRole('option')).toHaveLength(50);
    expect(screen.getByRole('status')).toHaveTextContent('70 more. Type to narrow the list.');

    fireEvent.input(field, { target: { value: 'staging web-11' } });
    expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual(
      ['11', '111', '113', '115', '117', '119'].map((n) => `web-${n} · vm · Staging`),
    );

    fireEvent.click(screen.getByRole('option', { name: /web-113/ }));
    expect(onChange).toHaveBeenCalledWith('vm-113');
    expect(field).toHaveValue('web-113 · vm · Staging');
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument();
  });

  it('works from the keyboard and keeps the choice on Escape or blur', () => {
    const { field, onChange } = renderSelect();
    fireEvent.keyDown(field, { key: 'ArrowDown' });
    fireEvent.keyDown(field, { key: 'ArrowDown' });
    const active = document.getElementById(field.getAttribute('aria-activedescendant') ?? '');
    expect(active).toHaveTextContent('web-1 · vm · Staging');
    fireEvent.keyDown(field, { key: 'Enter' });
    expect(onChange).toHaveBeenCalledWith('vm-1');

    fireEvent.input(field, { target: { value: 'nothing like this' } });
    expect(screen.getByRole('status')).toHaveTextContent('No resource matches.');
    fireEvent.keyDown(field, { key: 'Enter' });
    fireEvent.keyDown(field, { key: 'Escape' });
    expect(field).toHaveValue('web-1 · vm · Staging');

    fireEvent.input(field, { target: { value: 'web-9' } });
    fireEvent.blur(field);
    expect(field).toHaveValue('web-1 · vm · Staging');
    expect(onChange).toHaveBeenCalledTimes(1);
  });
});
