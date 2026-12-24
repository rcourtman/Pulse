import type { HelpContent } from './types';

/**
 * Help content for Pulse Intelligence (Patrol) features
 */
export const aiHelpContent: HelpContent[] = [
  {
    id: 'ai.openai.baseUrl',
    title: 'Custom OpenAI-Compatible Endpoint',
    description:
      'Use a server with an OpenAI-compatible API instead of the official OpenAI API.\n\n' +
      'Common choices:\n' +
      '- vLLM, llama.cpp, LocalAI or LM Studio on your own hardware\n' +
      '- Azure OpenAI\n\n' +
      'The Pulse server connects to this address, not your browser. ' +
      'If the address has no path, Pulse adds /v1.\n\n' +
      'OpenRouter, Together and Fireworks each have their own provider in Pulse, ' +
      'so set them up there instead.',
    examples: [
      'http://localhost:8000/v1 (vLLM on the same machine as Pulse)',
      'https://your-resource.openai.azure.com/openai/v1 (Azure)',
    ],
    addedInVersion: 'v4.5.0',
  },
  {
    id: 'ai.ollama.baseUrl',
    title: 'Ollama Server URL',
    description:
      'Connect to a local or remote Ollama instance for Patrol and other Pulse Intelligence features.\n\n' +
      'The Pulse server connects to this address, not your browser. ' +
      'If Pulse runs in a container, localhost usually means that container, ' +
      'so enter the address of the machine or container that runs Ollama.\n\n' +
      'Default: http://localhost:11434 (Ollama on the same machine as Pulse)',
    examples: [
      'http://localhost:11434 (same machine)',
      'http://192.168.1.100:11434 (LAN server)',
      'http://ollama:11434 (container named ollama on the same Docker network)',
    ],
    addedInVersion: 'v4.5.0',
  },
  {
    id: 'ai.ollama.keepAlive',
    title: 'Ollama Keep Alive',
    description:
      'Controls the keep_alive value Pulse sends with Ollama chat requests.\n\n' +
      'Use a duration such as 30s, 5m, or 24h. Use 0 to unload immediately after a request, or -1 to keep the model loaded indefinitely. Leave the field blank, which is the default, and the Ollama server uses its own setting.',
    examples: [
      '30s (unload soon after use)',
      '24h (keep loaded for a day)',
      'blank (server default)',
    ],
    related: ['ai.ollama.baseUrl'],
    addedInVersion: 'v6.0.0',
  },
];
