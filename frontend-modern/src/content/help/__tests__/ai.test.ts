import { describe, expect, it } from 'vitest';
import { aiHelpContent } from '../ai';

const helpText = (id: string) => {
  const entry = aiHelpContent.find((item) => item.id === id);
  return [entry?.description, ...(entry?.examples ?? [])].join('\n');
};

describe('AI help content', () => {
  it('describes a blank keep-alive as the default, not a Pulse-set duration', () => {
    const help = helpText('ai.ollama.keepAlive');
    expect(help).toContain('blank, which is the default');
    expect(help).not.toMatch(/Pulse default/i);
  });

  it('gives Azure an address with its path, because Pulse adds only /v1 to a bare host', () => {
    expect(helpText('ai.openai.baseUrl')).toContain('.openai.azure.com/openai/v1');
  });

  it('says the server, not the browser, connects to a provider address', () => {
    for (const id of ['ai.openai.baseUrl', 'ai.ollama.baseUrl']) {
      expect(helpText(id)).toContain('The Pulse server connects to this address, not your browser');
    }
  });
});
