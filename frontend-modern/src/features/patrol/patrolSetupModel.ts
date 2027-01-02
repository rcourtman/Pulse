import type { SelectionCardOption } from '@/components/shared/SelectionCardGroup';
import type {
  AIProviderTestResult,
  AISettingsUpdateRequest,
  ModelInfo,
  PatrolCostProjection,
  PatrolModelGuidanceResponse,
  PatrolModelReadinessSnapshot,
} from '@/types/ai';
import {
  formatPatrolCostUSD,
  formatPatrolIntervalPhrase,
  getPatrolGuidedModelIds,
  getPatrolIntervalAutoAdjust,
  PATROL_COST_DEFAULT_INTERVAL_MINUTES,
  resolvePatrolModelGuidance,
  splitModelRoute,
  type PatrolIntervalAutoAdjust,
} from '@/utils/aiPatrolCostPresentation';

/**
 * One-page Patrol setup, shown on the Patrol page when no provider is
 * configured or Pulse Intelligence is off. It covers the two routes most
 * paid installs use (a cloud API key, or Ollama on their own hardware) and a
 * ChatGPT plan where OpenAI allows it,
 * picks the Patrol model from Pulse's guidance table instead of a raw list,
 * prices it before anything is saved, and runs the Patrol model check in the
 * same step. Everything else (subscription CLIs, custom endpoints, other
 * providers, model overrides) stays on Provider & Models.
 */

export type PatrolSetupProvider =
  'anthropic' | 'openai' | 'chatgpt' | 'gemini' | 'deepseek' | 'openrouter' | 'ollama';

export const PATROL_SETUP_PROVIDER_OPTIONS: SelectionCardOption<PatrolSetupProvider>[] = [
  { value: 'anthropic', title: 'Anthropic', description: 'Claude' },
  { value: 'openai', title: 'OpenAI', description: 'GPT' },
  { value: 'chatgpt', title: 'ChatGPT plan', description: 'No API key' },
  { value: 'gemini', title: 'Gemini', description: 'Google' },
  { value: 'deepseek', title: 'DeepSeek', description: 'Low cost' },
  { value: 'openrouter', title: 'OpenRouter', description: 'Many models' },
  { value: 'ollama', title: 'Ollama', description: 'Your hardware' },
];

const PATROL_SETUP_API_KEY_FIELDS: Record<
  Exclude<PatrolSetupProvider, 'ollama' | 'chatgpt'>,
  keyof AISettingsUpdateRequest
> = {
  anthropic: 'anthropic_api_key',
  openai: 'openai_api_key',
  gemini: 'gemini_api_key',
  deepseek: 'deepseek_api_key',
  openrouter: 'openrouter_api_key',
};

export const PATROL_SETUP_DEFAULT_OLLAMA_URL = 'http://localhost:11434';

/** Start on the provider readiness names (the one that refused), else Anthropic. */
export function getPatrolSetupInitialProvider(
  readinessProvider?: string | null,
): PatrolSetupProvider {
  const named = readinessProvider?.trim().toLowerCase();
  const match = PATROL_SETUP_PROVIDER_OPTIONS.find((option) => option.value === named);
  return match ? match.value : 'anthropic';
}

export type PatrolSetupPhase = 'idle' | 'connecting' | 'checking' | 'ready' | 'failed';

interface PatrolSetupInput {
  apiKey: string;
  ollamaUrl: string;
  /** Signed in with ChatGPT, which takes the place of a key. */
  signedIn?: boolean;
}

export interface PatrolSetupApiKeyIssue {
  message: string;
  actionLabel?: string;
  suggestedApiKey?: string;
  suggestedProvider?: PatrolSetupProvider;
}

export interface PatrolSetupOllamaUrlIssue {
  message: string;
  actionLabel?: string;
  suggestedUrl?: string;
}

const INVALID_OLLAMA_URL_MESSAGE =
  'Enter a valid http:// or https:// Ollama server URL (for example, http://localhost:11434).';
const OLLAMA_ENDPOINT_SUFFIX_RE =
  /\/(?:api\/(?:tags|chat|generate|show|ps|version|embed|embeddings|pull)|v1(?:\/(?:chat\/completions|completions|models|embeddings))?)\/?$/i;

const providerTitle = (provider: PatrolSetupProvider): string =>
  PATROL_SETUP_PROVIDER_OPTIONS.find((option) => option.value === provider)?.title ?? provider;

const stripMatchingWrapper = (value: string, allowAngleBrackets = false): string | null => {
  if (value.length < 3) return null;
  const pairs: readonly [string, string][] = allowAngleBrackets
    ? [
        ['"', '"'],
        ["'", "'"],
        ['`', '`'],
        ['<', '>'],
      ]
    : [
        ['"', '"'],
        ["'", "'"],
        ['`', '`'],
      ];
  for (const [open, close] of pairs) {
    if (value.startsWith(open) && value.endsWith(close)) return value.slice(1, -1).trim();
  }
  return null;
};

const detectApiKeyProvider = (key: string): PatrolSetupProvider | null => {
  if (/^sk-ant-/i.test(key)) return 'anthropic';
  if (/^sk-or-/i.test(key)) return 'openrouter';
  if (/^AIza[0-9A-Za-z_-]{4,}$/.test(key)) return 'gemini';
  if (/^sk-(?:proj|svcacct|live|test)-/i.test(key)) return 'openai';
  return null;
};

const isPlaceholderApiKey = (key: string): boolean =>
  /(?:\.\.\.|…|<[^>]+>|\{[^}]+\}|\[[^\]]+\])/.test(key) ||
  /^(?:(?:your|my|paste|insert|enter|replace)[_-]?)?(?:anthropic|openai|gemini|google|deepseek|openrouter|provider|api)?[_-]?(?:api[_-]?)?key(?:[_-]?(?:here|placeholder|value))?$/i.test(
    key,
  ) ||
  /^(?:changeme|placeholder|replace[-_]?me|xxx+|redacted|example[-_]?key)$/i.test(key);

const unwrapApiKey = (trimmed: string): string | null => {
  let candidate = trimmed;
  let changed = false;
  for (let pass = 0; pass < 4; pass++) {
    const before = candidate;
    candidate = candidate.replace(/^(?:export\s+)?[A-Z][A-Z0-9_]{2,}\s*=\s*/i, '').trim();
    candidate = candidate
      .replace(
        /^(?:(?:authorization|x-api-key|x-goog-api-key)\s*:\s*(?:bearer\s+)?|bearer\s+)/i,
        '',
      )
      .trim();
    if (candidate.endsWith(';') && candidate.length > 1) candidate = candidate.slice(0, -1).trim();
    candidate = stripMatchingWrapper(candidate) ?? candidate;
    if (candidate === before) break;
    changed = true;
  }
  return changed && candidate ? candidate : null;
};

/** Catch pasted headers, env assignments, placeholders, and wrong-provider keys before saving. */
export function getPatrolSetupApiKeyIssue(
  provider: PatrolSetupProvider,
  raw: string,
): PatrolSetupApiKeyIssue | null {
  if (provider === 'ollama' || provider === 'chatgpt') return null;
  const trimmed = raw.trim();
  if (!trimmed) return null;

  const unwrapped = unwrapApiKey(trimmed);
  if (unwrapped) {
    if (isPlaceholderApiKey(unwrapped)) {
      return { message: 'Replace the placeholder with your actual API key.' };
    }
    if (!/\s/.test(unwrapped) && !/^https?:\/\//i.test(unwrapped)) {
      const detected = detectApiKeyProvider(unwrapped);
      if (detected && detected !== provider) {
        const target = providerTitle(detected);
        return {
          message: `Paste only the API key without headers, variable names, or quotes. This key matches ${target}.`,
          actionLabel: `Use key in ${target}`,
          suggestedApiKey: unwrapped,
          suggestedProvider: detected,
        };
      }
      return {
        message: 'Paste only the API key without headers, variable names, or quotes.',
        actionLabel: 'Use key',
        suggestedApiKey: unwrapped,
      };
    }
  }
  if (/^https?:\/\//i.test(trimmed)) {
    return { message: 'Paste the API key itself, not a web page address.' };
  }
  if (isPlaceholderApiKey(trimmed)) {
    return { message: 'Replace the placeholder with your actual API key.' };
  }
  if (/\s/.test(trimmed)) {
    return { message: 'API key must not contain spaces or line breaks.' };
  }
  const detected = detectApiKeyProvider(trimmed);
  if (detected && detected !== provider) {
    const target = providerTitle(detected);
    return {
      message: `This key matches ${target}, not ${providerTitle(provider)}.`,
      actionLabel: `Switch to ${target}`,
      suggestedProvider: detected,
    };
  }
  return null;
}

const isOllamaPlaceholder = (raw: string, parsed?: URL): boolean =>
  /(?:<[^>]+>|\{[^}]+\}|%3c[^%]+%3e|%7b[^%]+%7d)/i.test(raw) ||
  Boolean(
    parsed &&
    /^(?:your[-_]?(?:ollama(?:[-_]?host)?|host|server|ip)|ollama[-_]?host|host[-_]?ip)$/i.test(
      parsed.hostname,
    ),
  );

const formatOllamaBaseUrl = (url: URL): string =>
  `${url.origin}${url.pathname.replace(OLLAMA_ENDPOINT_SUFFIX_RE, '').replace(/\/+$/, '')}`;

const parseOllamaUrl = (raw: string): URL | null => {
  try {
    return new URL(raw);
  } catch {
    return null;
  }
};

const suggestOllamaUrl = (raw: string): string | null => {
  const cleaned = raw.trim().replace(/^["'`<]+|["'`>,;)]+$/g, '');
  const withScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(cleaned) ? cleaned : `http://${cleaned}`;
  const parsed = parseOllamaUrl(withScheme);
  if (
    !parsed ||
    (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') ||
    !parsed.hostname ||
    isOllamaPlaceholder(withScheme, parsed)
  ) {
    return null;
  }
  return formatOllamaBaseUrl(parsed);
};

/** Catch pasted commands, missing schemes, placeholders, and API endpoint paths before saving. */
export function getPatrolSetupOllamaUrlIssue(raw: string): PatrolSetupOllamaUrlIssue | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  if (/^(?:curl|wget)\s+/i.test(trimmed)) {
    const urlToken = trimmed.match(/https?:\/\/[^\s"'`<>]+/i)?.[0];
    const suggestedUrl = urlToken ? suggestOllamaUrl(urlToken) : null;
    return {
      message: 'Paste only the Ollama server URL, not the full command.',
      ...(suggestedUrl ? { actionLabel: 'Use URL', suggestedUrl } : {}),
    };
  }
  const unwrapped = stripMatchingWrapper(trimmed, /https?:\/\//i.test(trimmed));
  const unwrappedUrl = unwrapped ? suggestOllamaUrl(unwrapped) : null;
  if (unwrappedUrl) {
    return {
      message: 'Remove the extra quotes or brackets around the Ollama server URL.',
      actionLabel: 'Use URL',
      suggestedUrl: unwrappedUrl,
    };
  }
  const duplicateScheme = trimmed.match(/^https?:\/\/(https?:\/\/.+)$/i);
  if (duplicateScheme) {
    const suggestedUrl = suggestOllamaUrl(duplicateScheme[1]);
    return {
      message: 'Remove the duplicate http:// or https:// prefix.',
      ...(suggestedUrl ? { actionLabel: 'Use URL', suggestedUrl } : {}),
    };
  }
  if (/\s/.test(trimmed)) {
    return { message: 'Ollama server URL must not contain spaces or line breaks.' };
  }
  if (isOllamaPlaceholder(trimmed)) {
    return { message: 'Replace the placeholder with your actual Ollama server address.' };
  }
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed)) {
    const looksLikeHost =
      /^(?:localhost(?::\d+)?|\[[^\]]+\](?::\d+)?|[a-z0-9-]+(?:\.[a-z0-9-]+)+(?::\d+)?|[a-z0-9-]+:\d+)(?:\/.*)?$/i.test(
        trimmed,
      );
    const suggestedUrl = looksLikeHost ? suggestOllamaUrl(trimmed) : null;
    return suggestedUrl
      ? {
          message: 'Include http:// or https:// before the Ollama server address.',
          actionLabel: 'Add http://',
          suggestedUrl,
        }
      : { message: INVALID_OLLAMA_URL_MESSAGE };
  }

  const parsed = parseOllamaUrl(trimmed);
  if (!parsed || !parsed.hostname) return { message: INVALID_OLLAMA_URL_MESSAGE };
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { message: 'Ollama server URL must start with http:// or https://.' };
  }
  if (isOllamaPlaceholder(trimmed, parsed)) {
    return { message: 'Replace the placeholder with your actual Ollama server address.' };
  }
  if (OLLAMA_ENDPOINT_SUFFIX_RE.test(parsed.pathname)) {
    return {
      message:
        'Use the Ollama server base URL without the API endpoint path. Pulse adds the Ollama API path automatically.',
      actionLabel: 'Use base URL',
      suggestedUrl: formatOllamaBaseUrl(parsed),
    };
  }
  return null;
}

/**
 * The settings write that connects the provider and turns Pulse
 * Intelligence on, or null while the required field is empty or invalid.
 */
export function buildPatrolSetupConnectRequest(
  provider: PatrolSetupProvider,
  input: PatrolSetupInput,
): AISettingsUpdateRequest | null {
  if (provider === 'ollama') {
    const url = input.ollamaUrl.trim();
    return url && !getPatrolSetupOllamaUrlIssue(url)
      ? { enabled: true, ollama_base_url: url }
      : null;
  }
  if (provider === 'chatgpt') return input.signedIn ? { enabled: true } : null;
  const key = input.apiKey.trim();
  if (!key || getPatrolSetupApiKeyIssue(provider, key)) return null;
  return { enabled: true, [PATROL_SETUP_API_KEY_FIELDS[provider]]: key };
}

/**
 * The provider:model route Pulse's guidance table names for a provider
 * (recommended before suggested), used to price Patrol before anything is
 * saved. The exact model id comes from the provider's own list after connect.
 */
export function getPatrolSetupSuggestedRoute(
  provider: PatrolSetupProvider,
  guidance: PatrolModelGuidanceResponse | null | undefined,
): string {
  const rules = (guidance?.rules ?? []).filter(
    (rule) =>
      rule.provider.toLowerCase() === provider &&
      (rule.level === 'recommended' || rule.level === 'suggested'),
  );
  const best = rules.find((rule) => rule.level === 'recommended') ?? rules[0];
  return best ? `${provider}:${best.model_prefix}` : '';
}

/**
 * Pick the Patrol model from the connected provider's list: the best guided
 * level wins, and among equals the shortest id, which is the undated alias
 * when the provider lists both (claude-haiku-4-5 before its dated build).
 */
export function pickPatrolSetupModel(
  provider: PatrolSetupProvider,
  models: Pick<ModelInfo, 'id' | 'provider'>[],
  guidance: PatrolModelGuidanceResponse | null | undefined,
): string | null {
  const own = models.filter(
    (model) => (model.provider?.trim() || splitModelRoute(model.id).provider) === provider,
  );
  // A plan lists its models in OpenAI's own order, and Pulse has no advice of
  // its own on them. The check that follows decides whether the first will do.
  if (provider === 'chatgpt') return own[0]?.id ?? null;
  const annotations = resolvePatrolModelGuidance(own, guidance);
  const ranked = getPatrolGuidedModelIds(annotations);
  if (ranked.length === 0) return null;
  const topLevel = annotations.get(ranked[0])?.level;
  const top = ranked.filter((id) => annotations.get(id)?.level === topLevel);
  return [...top].sort((a, b) => a.length - b.length || a.localeCompare(b))[0] ?? null;
}

/**
 * The schedule the setup saves with the model: a per-token model on the
 * untouched 6-hour default gets the cost model's slower schedule, exactly as
 * picking it on Patrol settings would. A schedule the operator chose stays.
 */
export function getPatrolSetupIntervalAdjust(
  projection: PatrolCostProjection | null | undefined,
  savedIntervalMinutes: number,
): PatrolIntervalAutoAdjust | null {
  return getPatrolIntervalAutoAdjust(projection, {
    currentIntervalMinutes: savedIntervalMinutes,
    savedIntervalMinutes,
  });
}

/** The settings write that selects the Patrol model (and schedule, when adjusted). */
export function buildPatrolSetupModelRequest(
  modelId: string,
  options: { sharedModel: string; intervalAdjust: PatrolIntervalAutoAdjust | null },
): AISettingsUpdateRequest {
  const request: AISettingsUpdateRequest = { patrol_model: modelId };
  // A fresh install has no shared model either; use the same one so the
  // provider the operator just connected also serves reports and other AI calls.
  if (!options.sharedModel.trim()) request.model = modelId;
  if (options.intervalAdjust) request.patrol_interval_minutes = options.intervalAdjust.to;
  return request;
}

function intervalEstimateUSD(projection: PatrolCostProjection, minutes: number): number | null {
  const match = projection.interval_estimates?.find((entry) => entry.interval_minutes === minutes);
  return match ? match.projected_30d_usd : null;
}

/**
 * One sentence for what Patrol will cost on this route, at the schedule the
 * setup will save. Empty until the preview loads.
 */
export function getPatrolSetupCostLine(
  projection: PatrolCostProjection | null | undefined,
  savedIntervalMinutes: number = PATROL_COST_DEFAULT_INTERVAL_MINUTES,
): string {
  if (!projection) return '';
  if (!projection.pricing_known) {
    return 'Pulse has no price on file for this model, so check the provider’s pricing page.';
  }
  if (!projection.billed_per_token) {
    return 'No per-token bill: Patrol runs on your own hardware.';
  }
  const adjust = getPatrolSetupIntervalAdjust(projection, savedIntervalMinutes);
  const minutes = adjust ? adjust.to : projection.interval_minutes;
  const usd = intervalEstimateUSD(projection, minutes) ?? projection.projected_30d_usd;
  const schedule = formatPatrolIntervalPhrase(minutes);
  const slowed = adjust
    ? ' Pulse slows the schedule from every 6 hours to keep the bill down.'
    : '';
  return `About ${formatPatrolCostUSD(usd)} a month on your provider bill, checking ${schedule}. Investigating new findings adds to this.${slowed}`;
}

export interface PatrolSetupCheckVerdict {
  ready: boolean;
  headline: string;
  detail: string;
}

/** Plain-language verdict for the Patrol model check the setup runs. */
export function getPatrolSetupCheckVerdict(
  result: PatrolModelReadinessSnapshot | null | undefined,
): PatrolSetupCheckVerdict {
  if (!result) {
    return {
      ready: false,
      headline: 'The Patrol model check did not finish',
      detail: 'Check again. If it keeps stopping, open Provider & Models to test the provider.',
    };
  }
  if (result.max_verified_mode === 'approval') {
    return {
      ready: true,
      headline: 'Patrol is ready',
      detail: 'The model passed Patrol’s check for Watch only and Ask first.',
    };
  }
  if (result.max_verified_mode === 'monitor') {
    return {
      ready: true,
      headline: 'Patrol is ready to watch',
      detail:
        'The model passed Patrol’s check for Watch only. Investigations need a model that also passes for Ask first.',
    };
  }
  const detail = [result.summary, result.recommendation]
    .map((part) => part?.trim())
    .filter(Boolean)
    .join(' ');
  return {
    ready: false,
    headline: 'The model did not pass Patrol’s check',
    detail: detail || 'Choose another model on Provider & Models and check again.',
  };
}

/**
 * Why the provider refused the connection, from the same provider test
 * Provider & Models runs, or '' when it answered. A rejected key is fixed
 * right here, so say that instead of pointing at the settings page.
 */
export function getPatrolSetupProviderFailure(
  providerTitle: string,
  result: AIProviderTestResult | null | undefined,
): string {
  if (!result || result.success) return '';
  // The test probes the provider's default model. A model-level cause
  // (model_unavailable and friends) means the provider answered; setup is
  // about to pick its own model, and the model list says what is missing.
  const cause = result.cause?.trim();
  if (cause && !cause.startsWith('provider_')) return '';
  const raw = (result.summary || result.message || '').trim();
  const summary = raw && !/[.!?]$/.test(raw) ? `${raw}.` : raw;
  const lead = `${providerTitle} did not accept the connection${summary ? `: ${summary}` : '.'}`;
  if (result.cause === 'provider_auth') return `${lead} Check the API key and connect again.`;
  const next = result.recommendation?.trim();
  return next ? `${lead} ${next}` : lead;
}

/** Before connecting Ollama: the model has to be on the server already. */
export function getPatrolSetupOllamaHint(suggestedRoute: string): string {
  const model = splitModelRoute(suggestedRoute).model || 'qwen3:8b';
  return `Install ${model} on the Ollama server first: ollama pull ${model}. It is about a 5 GB download and needs 8 GB of free memory.`;
}

/** What to say when the connected provider lists no model Pulse can pick. */
export function getPatrolSetupNoModelMessage(
  provider: PatrolSetupProvider,
  suggestedRoute: string,
): string {
  if (provider === 'ollama') {
    const model = splitModelRoute(suggestedRoute).model || 'qwen3:8b';
    return `Pulse reached Ollama, but ${model} is not installed there. Run "ollama pull ${model}" on the Ollama server, then try again. It is about a 5 GB download and needs 8 GB of free memory.`;
  }
  return 'Pulse connected, but none of this provider’s models has a Patrol suggestion. Choose a model on Provider & Models.';
}
