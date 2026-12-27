import { fireEvent, screen } from '@solidjs/testing-library';

/** Opens every closed alert row, since a row keeps its detail and secondary actions inside. */
export function openAlertRows(label = 'More'): void {
  for (const button of screen.getAllByRole('button', { name: new RegExp(`^${label}: `) })) {
    if (button.getAttribute('aria-expanded') === 'false') fireEvent.click(button);
  }
}
