import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { afterEach, beforeAll, expect, it } from 'vitest';
import { UpdateSetup } from './UpdateSetup';

beforeAll(async () => {
  await import('./UpdateSetupDialog');
});

afterEach(cleanup);

it('explains local checks and when remote commands are needed before showing commands', async () => {
  render(() => <UpdateSetup kind="machines" />);
  const trigger = screen.getByRole('button', { name: 'Package setup' });
  fireEvent.click(trigger);
  const dialog = await screen.findByRole('dialog', { name: 'Update checks' });

  expect(dialog).toHaveTextContent(/Local APT checks [^.]*without remote commands/);
  expect(dialog).toHaveTextContent(/inside a VM or LXC container/);
  expect(dialog).toHaveTextContent(
    /refresh package lists with “Check now” or install updates [^.]*both APT checks and remote commands/,
  );
  expect(dialog).toHaveTextContent(
    /Proxmox node[^.]*needs both to check its running LXC containers/,
  );
  expect(dialog).not.toHaveTextContent('PULSE_ENABLE_APT_UPDATE_CHECKS');

  fireEvent.keyDown(document, { key: 'Escape' });
  expect(trigger).toHaveFocus();
});

it('keeps image checks separate from APT and returns focus to Image setup', async () => {
  render(() => <UpdateSetup kind="images" />);
  const trigger = screen.getByRole('button', { name: 'Image setup' });
  fireEvent.click(trigger);
  const dialog = await screen.findByRole('dialog', { name: 'Update checks' });

  expect(dialog).toHaveTextContent(/Image checks don’t need APT permission, remote commands/);
  expect(dialog).toHaveTextContent(/checks image tags every six hours/);
  expect(within(dialog).queryByRole('button', { name: 'How to turn checks on' })).toBeNull();

  fireEvent.click(within(dialog).getByRole('button', { name: 'Close setup guide' }));
  expect(trigger).toHaveFocus();
});
