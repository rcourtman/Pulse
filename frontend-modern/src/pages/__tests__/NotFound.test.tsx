import { render, screen } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';

import NotFound from '@/pages/NotFound';

const navigate = vi.fn();

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({ pathname: '/missing', search: '?from=test' }),
  useNavigate: () => navigate,
}));

describe('NotFound', () => {
  it('renders a single PageHeader heading, the address, and a way back', () => {
    render(() => <NotFound />);

    expect(screen.getAllByRole('heading')).toHaveLength(1);
    expect(screen.getByRole('heading', { level: 1, name: 'Page not found' })).toBeInTheDocument();
    expect(screen.getByText('/missing?from=test')).toBeInTheDocument();
    const action = screen.getByRole('button', { name: 'Back to Pulse' });
    expect(action).toHaveClass('min-h-11');

    action.click();
    expect(navigate).toHaveBeenCalledWith('/');
  });
});
