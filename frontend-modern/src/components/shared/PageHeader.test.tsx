import { render, screen } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';

import { PageHeader } from '@/components/shared/PageHeader';
import { SectionHeader } from '@/components/shared/SectionHeader';

describe('PageHeader', () => {
  it('keeps a compact phone heading and action on one responsive row', () => {
    const { container } = render(() => (
      <PageHeader
        title="Alerts Overview"
        description="Current alert delivery and incident state."
        actions={<button type="button">Pause</button>}
      />
    ));

    const header = container.querySelector('[data-page-header]');
    expect(header).toHaveClass('flex-row', 'items-start', 'justify-between', 'gap-2', 'sm:gap-4');

    const heading = screen.getByRole('heading', { name: 'Alerts Overview' });
    expect(heading).toHaveClass('text-xl', 'sm:text-2xl');

    const action = screen.getByRole('button', { name: 'Pause' }).parentElement;
    expect(action).toHaveClass('w-auto', 'shrink-0');
  });
});

describe('titles', () => {
  // What a browser draws is checked by scanForHeavyTitles in the trust specs.
  it.each([
    ['a page title', () => <PageHeader title="Storage" />, 'font-normal'],
    ['a section title', () => <SectionHeader title="Storage" />, 'font-medium'],
  ])('draws %s without heavy black type', (_name, view, weight) => {
    render(view);
    const title = screen.getByRole('heading', { name: 'Storage' });
    expect(title).toHaveClass('text-heading', weight);
    expect(title).not.toHaveClass('font-bold');
    expect(title).not.toHaveClass('font-semibold');
    expect(title).not.toHaveClass('text-base-content');
  });
});
