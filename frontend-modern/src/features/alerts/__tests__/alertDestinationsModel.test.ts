import { describe, expect, it } from 'vitest';

import {
  buildAppriseConfigPayload,
  buildEmailConfigPayload,
  normalizeAppriseConfig,
} from '../alertDestinationsModel';

describe('alertDestinationsModel', () => {
  it('normalizes apprise config into the UI model', () => {
    expect(
      normalizeAppriseConfig({
        enabled: true,
        mode: 'http',
        targets: ['https://notify.example.test'],
        serverUrl: 'https://apprise.example.test',
        timeoutSeconds: 30,
        minimumSeverity: 'critical',
      }),
    ).toEqual(
      expect.objectContaining({
        enabled: true,
        mode: 'http',
        targetsText: 'https://notify.example.test',
        serverUrl: 'https://apprise.example.test',
        savedServerUrl: 'https://apprise.example.test',
        savedSkipTlsVerify: false,
        timeoutSeconds: 30,
        minimumSeverity: 'critical',
      }),
    );
  });

  it('trims and drops empty recipient lines when building the email payload', () => {
    expect(
      buildEmailConfigPayload({
        enabled: true,
        provider: 'smtp',
        server: 'smtp.internal',
        port: 587,
        username: 'ops@example.com',
        password: '',
        from: 'pulse@example.com',
        // Raw lines as they would be while the user is mid-edit in the
        // textarea — whitespace, empties, trailing newline.
        to: ['alice@test.com', '', '  charlie@test.com  ', ''],
        tls: true,
        startTLS: true,
        rateLimit: 0,
      }).to,
    ).toEqual(['alice@test.com', 'charlie@test.com']);
  });

  it('includes explicit email tag routing, including an empty filter used to clear routing', () => {
    expect(
      buildEmailConfigPayload({
        enabled: true,
        provider: 'smtp',
        server: 'smtp.internal',
        port: 587,
        username: 'ops@example.com',
        password: '',
        from: 'pulse@example.com',
        to: ['alerts@example.com'],
        tls: true,
        startTLS: true,
        rateLimit: 0,
        tagFilter: [],
        tagFilterMode: 'any',
        minimumSeverity: 'critical',
      }),
    ).toEqual(
      expect.objectContaining({
        tagFilter: [],
        tagFilterMode: 'any',
        minimumSeverity: 'critical',
      }),
    );
  });

  it('builds outbound email and apprise payloads from UI state', () => {
    expect(
      buildEmailConfigPayload({
        enabled: true,
        provider: 'smtp',
        server: 'smtp.internal',
        port: 587,
        username: 'ops@example.com',
        password: '',
        from: 'pulse@example.com',
        to: ['alerts@example.com'],
        tls: true,
        startTLS: true,
        rateLimit: 0,
        minimumSeverity: 'critical',
      }),
    ).toEqual(
      expect.objectContaining({
        server: 'smtp.internal',
        to: ['alerts@example.com'],
        minimumSeverity: 'critical',
      }),
    );

    expect(
      buildAppriseConfigPayload({
        enabled: true,
        mode: 'http',
        targetsText: 'https://notify.internal',
        cliPath: 'apprise',
        timeoutSeconds: 15,
        serverUrl: 'https://apprise.internal',
        configKey: '',
        apiKey: '',
        apiKeyHeader: 'X-API-KEY',
        skipTlsVerify: false,
        hasApiKey: false,
        minimumSeverity: 'critical',
      }),
    ).toEqual(
      expect.objectContaining({
        mode: 'http',
        targets: ['https://notify.internal'],
        serverUrl: 'https://apprise.internal',
        minimumSeverity: 'critical',
      }),
    );
  });

  it('preserves the warning floor through email and Apprise round trips', () => {
    expect(
      buildEmailConfigPayload({
        enabled: true,
        provider: 'smtp',
        server: 'smtp.internal',
        port: 587,
        username: '',
        password: '',
        from: 'pulse@example.com',
        to: ['alerts@example.com'],
        tls: true,
        startTLS: true,
        rateLimit: 0,
        minimumSeverity: 'warning',
      }).minimumSeverity,
    ).toBe('warning');

    expect(normalizeAppriseConfig({ minimumSeverity: 'warning' }).minimumSeverity).toBe('warning');
    // Without command-line access, an unused form starts on the mode that saves.
    const noCommandLine = { commandLineAllowed: false };
    expect(normalizeAppriseConfig({ mode: 'cli' }, noCommandLine).mode).toBe('http');
    expect(
      normalizeAppriseConfig({ mode: 'cli', targets: ['tgram://a/b'] }, noCommandLine).mode,
    ).toBe('cli');
    expect(normalizeAppriseConfig({ mode: 'cli' }).mode).toBe('cli');
  });

  it('preserves warning-only through email and Apprise round trips (#2430)', () => {
    expect(
      buildEmailConfigPayload({
        enabled: true,
        provider: 'smtp',
        server: 'smtp.internal',
        port: 587,
        username: '',
        password: '',
        from: 'pulse@example.com',
        to: ['alerts@example.com'],
        tls: true,
        startTLS: true,
        rateLimit: 0,
        minimumSeverity: 'warning-only',
      }).minimumSeverity,
    ).toBe('warning-only');

    expect(normalizeAppriseConfig({ minimumSeverity: 'warning-only' }).minimumSeverity).toBe(
      'warning-only',
    );
    expect(
      normalizeAppriseConfig({ minimumSeverity: 'warning_only' as never }).minimumSeverity,
    ).toBe('all');
  });

  it('trims Apprise strings, defaults blank CLI/header values, and clamps timeout consistently for Save and Test', () => {
    expect(
      buildAppriseConfigPayload({
        enabled: true,
        mode: 'http',
        targetsText: '  mailto://ops@example.com  ',
        cliPath: '   ',
        timeoutSeconds: 2,
        serverUrl: '  https://apprise.internal:8000  ',
        configKey: '  prod-alerts  ',
        apiKey: '  secret-token  ',
        apiKeyHeader: '   ',
        skipTlsVerify: false,
        hasApiKey: false,
        minimumSeverity: 'warning',
      }),
    ).toEqual({
      enabled: true,
      mode: 'http',
      targets: ['mailto://ops@example.com'],
      cliPath: 'apprise',
      timeoutSeconds: 5,
      serverUrl: 'https://apprise.internal:8000',
      configKey: 'prod-alerts',
      apiKey: 'secret-token',
      apiKeyHeader: 'X-API-KEY',
      skipTlsVerify: false,
      minimumSeverity: 'warning',
    });

    // Whitespace-only API key must normalize to empty so the backend keeps the saved key
    // instead of treating spaces as a replacement and trimming them to blank.
    expect(
      buildAppriseConfigPayload({
        enabled: true,
        mode: 'http',
        targetsText: '',
        cliPath: 'apprise',
        timeoutSeconds: 15,
        serverUrl: 'https://apprise.internal:8000',
        configKey: '',
        apiKey: '   ',
        apiKeyHeader: 'X-API-KEY',
        skipTlsVerify: false,
        hasApiKey: true,
        minimumSeverity: 'all',
      }).apiKey,
    ).toBe('');
  });
});
