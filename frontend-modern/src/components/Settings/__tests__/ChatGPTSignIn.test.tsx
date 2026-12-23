import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ChatGPTSignIn } from '@/components/Settings/ChatGPTSignIn';
import { AIAPI } from '@/api/ai';

vi.mock('@/api/ai', () => ({
  AIAPI: {
    getChatGPTStatus: vi.fn(),
    startChatGPTSignIn: vi.fn(),
    completeChatGPTSignIn: vi.fn(),
  },
}));

const api = vi.mocked(AIAPI);
const connected = { connected: true, needs_sign_in: false, email: 'person@example.com' };

describe('ChatGPTSignIn', () => {
  beforeEach(() => {
    vi.spyOn(window, 'open').mockReturnValue(null);
    api.getChatGPTStatus.mockResolvedValue({ connected: false, needs_sign_in: false });
    api.startChatGPTSignIn.mockResolvedValue({ url: 'https://auth.openai.com/x' });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    vi.clearAllMocks();
  });

  it('opens the sign-in page and finishes with the pasted address', async () => {
    const onSignedIn = vi.fn();
    api.completeChatGPTSignIn.mockRejectedValueOnce(new Error('This sign-in has expired.'));
    api.completeChatGPTSignIn.mockResolvedValueOnce(connected);
    render(() => <ChatGPTSignIn connected={false} onSignedIn={onSignedIn} />);

    fireEvent.click(await screen.findByRole('button', { name: 'Continue with ChatGPT' }));
    const input = await screen.findByLabelText('Address');
    expect(window.open).toHaveBeenCalledWith(
      'https://auth.openai.com/x',
      '_blank',
      'noopener,noreferrer',
    );
    expect(screen.getByRole('link', { name: /Open it here/ })).toHaveAttribute(
      'href',
      'https://auth.openai.com/x',
    );

    fireEvent.input(input, { target: { value: ' http://127.0.0.1:5/auth/callback?code=a ' } });
    fireEvent.click(screen.getByRole('button', { name: 'Finish sign-in' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('This sign-in has expired.');
    expect(onSignedIn).not.toHaveBeenCalled();

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(await screen.findByText("You're using your ChatGPT plan")).toBeInTheDocument();
    expect(api.completeChatGPTSignIn).toHaveBeenLastCalledWith(
      'http://127.0.0.1:5/auth/callback?code=a',
    );
    expect(onSignedIn).toHaveBeenCalledOnce();
    expect(screen.getByText('person@example.com')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Got it' }));
    expect(screen.queryByText("You're using your ChatGPT plan")).not.toBeInTheDocument();
  });

  it('opens nothing when the sign-in cannot start', async () => {
    api.startChatGPTSignIn.mockRejectedValue(new Error('No luck'));
    render(() => <ChatGPTSignIn connected={false} onSignedIn={vi.fn()} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Continue with ChatGPT' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('No luck');
    expect(window.open).not.toHaveBeenCalled();
  });

  it('asks for a new sign-in once the old one has ended', async () => {
    api.getChatGPTStatus.mockResolvedValue({ ...connected, needs_sign_in: true });
    render(() => <ChatGPTSignIn connected={false} onSignedIn={vi.fn()} />);
    expect(await screen.findByText('Your sign-in has ended')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Continue with ChatGPT' })).toBeInTheDocument();
  });

  it('forgets the account once the plan is removed', async () => {
    api.getChatGPTStatus.mockResolvedValueOnce(connected);
    const [isConnected, setConnected] = createSignal(true);
    render(() => <ChatGPTSignIn connected={isConnected()} onSignedIn={vi.fn()} />);
    expect(await screen.findByText('person@example.com')).toBeInTheDocument();
    setConnected(false);
    expect(
      await screen.findByRole('button', { name: 'Continue with ChatGPT' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('person@example.com')).not.toBeInTheDocument();
  });
});
