import { render, screen } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';
import { LocalAddressCommandNote } from '../LocalAddressCommandNote';

describe('LocalAddressCommandNote', () => {
  it.each([
    'http://localhost:7655',
    "curl -fsSL 'http://127.0.0.1:7655/install.sh'",
    'https://[::1]:7655',
  ])('says a command built from %s only works on this machine', (text) => {
    render(() => <LocalAddressCommandNote text={text} />);
    expect(screen.getByRole('status')).toHaveTextContent('only works on the machine running Pulse');
    expect(screen.getByRole('link', { name: 'Settings > Network' })).toHaveAttribute(
      'href',
      '/settings/system-network',
    );
  });

  it.each([
    '',
    undefined,
    'http://192.0.2.10:7655',
    'https://pulse.example.com',
    'http://localhost.example.com',
  ])('says nothing for %s', (text) => {
    render(() => <LocalAddressCommandNote text={text} />);
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });
});
