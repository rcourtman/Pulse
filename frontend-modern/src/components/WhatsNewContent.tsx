import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import type { NewFeature } from '@/utils/newFeatures';
import DOMPurify from 'dompurify';
import { marked } from 'marked';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import ArrowUpRightIcon from 'lucide-solid/icons/arrow-up-right';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import ChevronLeftIcon from 'lucide-solid/icons/chevron-left';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import ChevronsLeftRightIcon from 'lucide-solid/icons/chevrons-left-right';
import ImageIcon from 'lucide-solid/icons/image';
import Maximize2Icon from 'lucide-solid/icons/maximize-2';
import XIcon from 'lucide-solid/icons/x';
import { ActionIconButton, Button } from './shared/Button';
import { Dialog } from './shared/Dialog';
import { ExternalTextLink } from './shared/ExternalTextLink';
import {
  routeActionLabel,
  type ReleaseVisual,
  type WhatsNewContent as ReleaseContent,
} from './whatsNewModel';

const COMPACT_KNOWN_ISSUES_MAX_ITEMS = 2;
const COMPACT_KNOWN_ISSUES_MAX_CHARS = 420;
const COMPACT_CHANGE_GROUPS_MAX_SECTIONS = 2;
const COMPACT_CHANGE_GROUPS_MAX_ITEMS = 12;
const COMPACT_CHANGE_GROUPS_MAX_CHARS = 1600;
const COMPACT_UPGRADE_NOTES_MAX_ITEMS = 1;
const COMPACT_UPGRADE_NOTES_MAX_CHARS = 320;

const RELEASE_DOWNLOAD_PREFIX = 'https://github.com/rcourtman/Pulse/releases/download/';
const RELEASE_ASSET_PROXY_PREFIX = '/api/updates/release-notes/assets/';

const proxyAssetUrl = (src: string): string =>
  src.replace(RELEASE_DOWNLOAD_PREFIX, RELEASE_ASSET_PROXY_PREFIX);

type LightboxState = {
  index: number;
  side: 'before' | 'now';
};

type CompareMode = 'split' | 'before' | 'now';

// Release text and screenshot assets have separate rendering boundaries. Images
// never enter this HTML renderer, and text cannot supply application classes.
const releaseText = (markdown: string): string =>
  DOMPurify.sanitize(marked.parse(markdown, { async: false }), {
    ALLOWED_TAGS: [
      'p',
      'br',
      'strong',
      'em',
      'code',
      'pre',
      'blockquote',
      'ul',
      'ol',
      'li',
      'h3',
      'h4',
      'a',
    ],
    ALLOWED_ATTR: ['href'],
    ALLOWED_URI_REGEXP: /^(?:https?:|mailto:)/i,
  });

function ReleaseText(props: { markdown: string; compact?: boolean }) {
  return (
    <div
      class={`${
        props.compact ? 'text-xs leading-relaxed' : 'text-sm leading-relaxed'
      } text-base-content/85 [&_strong]:font-semibold [&_strong]:text-base-content [&_h3]:mb-2 [&_h3]:mt-5 [&_h3:first-child]:mt-0 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-base-content [&_h4]:mt-3 [&_h4]:font-medium [&_h4]:text-base-content [&_ul]:list-disc [&_ul]:space-y-2 [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:space-y-2 [&_ol]:pl-5 [&_p+p]:mt-2 [&_a]:text-blue-600 [&_a]:underline dark:[&_a]:text-blue-400 [&_code]:font-mono [&_code]:text-xs`}
      // eslint-disable-next-line solid/no-innerhtml -- releaseText sanitizes release Markdown
      innerHTML={releaseText(props.markdown)}
    />
  );
}

function ScreenshotFrame(props: { src: string; title: string; label: string; onZoom: () => void }) {
  const [failed, setFailed] = createSignal(false);
  return (
    <figure class="min-w-0 rounded-lg border border-border/80 bg-page p-1.5 shadow-inner dark:border-white/10">
      <Show
        when={!failed()}
        fallback={
          <p class="rounded-md bg-surface p-4 text-center text-sm text-muted">
            Screenshot unavailable.
          </p>
        }
      >
        <button
          type="button"
          onClick={() => props.onZoom()}
          aria-label={`View ${props.title}, ${props.label.toLowerCase()}, full size`}
          class="group relative block w-full cursor-zoom-in overflow-hidden rounded-md bg-surface text-left shadow-sm ring-1 ring-black/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:ring-white/12"
        >
          <img
            src={proxyAssetUrl(props.src)}
            alt={`${props.title}, ${props.label.toLowerCase()}`}
            class="max-h-[420px] w-full object-contain bg-page transition-transform duration-200 group-hover:scale-[1.01]"
            loading="lazy"
            decoding="async"
            referrerPolicy="no-referrer"
            onError={() => setFailed(true)}
          />
          <span
            aria-hidden="true"
            class="pointer-events-none absolute bottom-2 right-2 inline-flex items-center gap-1 rounded-md border border-white/15 bg-black/75 px-2 py-1 text-[11px] font-medium text-white opacity-0 shadow-sm backdrop-blur-xs transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100"
          >
            <Maximize2Icon class="h-3 w-3" />
            <span>Zoom</span>
          </span>
        </button>
      </Show>
    </figure>
  );
}

function ComparisonStage(props: {
  before: string;
  after: string;
  title: string;
  onZoom: (side: 'before' | 'now') => void;
}) {
  const [mode, setMode] = createSignal<CompareMode>('split');
  const [split, setSplit] = createSignal(50);
  const [dragging, setDragging] = createSignal(false);
  const [beforeFailed, setBeforeFailed] = createSignal(false);
  const [afterFailed, setAfterFailed] = createSignal(false);
  let stageRef: HTMLDivElement | undefined;

  const updateSplitFromClientX = (clientX: number) => {
    if (!stageRef) return;
    const rect = stageRef.getBoundingClientRect();
    if (rect.width <= 0) return;
    const pct = ((clientX - rect.left) / rect.width) * 100;
    setSplit(Math.max(4, Math.min(96, Math.round(pct))));
  };

  const handlePointerDown = (event: PointerEvent) => {
    if (mode() !== 'split') return;
    if ((event.target as HTMLElement | null)?.closest('input[type="range"]')) return;
    event.preventDefault();
    setDragging(true);
    updateSplitFromClientX(event.clientX);
    (event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId);
  };

  const handlePointerMove = (event: PointerEvent) => {
    if (!dragging()) return;
    updateSplitFromClientX(event.clientX);
  };

  const handlePointerEnd = () => {
    setDragging(false);
  };

  const activeZoomSide = (): 'before' | 'now' => (mode() === 'before' ? 'before' : 'now');

  return (
    <div class="space-y-2" data-testid="whats-new-comparison-stage">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div
          class="inline-flex rounded-lg border border-border bg-surface p-0.5 text-xs"
          role="group"
          aria-label={`Compare view mode for ${props.title}`}
        >
          <button
            type="button"
            aria-pressed={mode() === 'split'}
            onClick={() => setMode('split')}
            class={`rounded-md px-2.5 py-1 font-medium transition-colors ${
              mode() === 'split'
                ? 'bg-blue-600 text-white shadow-xs'
                : 'text-muted hover:text-base-content'
            }`}
          >
            Split
          </button>
          <button
            type="button"
            aria-pressed={mode() === 'before'}
            onClick={() => setMode('before')}
            class={`rounded-md px-2.5 py-1 font-medium transition-colors ${
              mode() === 'before'
                ? 'bg-blue-600 text-white shadow-xs'
                : 'text-muted hover:text-base-content'
            }`}
          >
            Before
          </button>
          <button
            type="button"
            aria-pressed={mode() === 'now'}
            onClick={() => setMode('now')}
            class={`rounded-md px-2.5 py-1 font-medium transition-colors ${
              mode() === 'now'
                ? 'bg-blue-600 text-white shadow-xs'
                : 'text-muted hover:text-base-content'
            }`}
          >
            Now
          </button>
        </div>

        <div class="flex items-center gap-2">
          <Show when={mode() === 'split'}>
            <span class="hidden text-[11px] text-muted sm:inline">Drag slider to compare</span>
          </Show>
          <button
            type="button"
            onClick={() => props.onZoom(activeZoomSide())}
            aria-label={`View ${props.title}, ${activeZoomSide()}, full size`}
            class="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface px-2.5 py-1 text-xs font-medium text-base-content transition-colors hover:bg-surface-alt focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
          >
            <Maximize2Icon class="h-3.5 w-3.5 text-muted" aria-hidden="true" />
            <span>Zoom</span>
          </button>
        </div>
      </div>

      <figure class="min-w-0 rounded-lg border border-border/80 bg-page p-1.5 shadow-inner dark:border-white/10">
        <Show
          when={!afterFailed()}
          fallback={
            <p class="rounded-md bg-surface p-4 text-center text-sm text-muted">
              Screenshot unavailable.
            </p>
          }
        >
          <Show
            when={mode() === 'split' && !beforeFailed()}
            fallback={
              <button
                type="button"
                onClick={() => props.onZoom(activeZoomSide())}
                aria-label={`Enlarge ${props.title}, ${activeZoomSide()}`}
                class="group relative block w-full cursor-zoom-in overflow-hidden rounded-md bg-surface text-left shadow-sm ring-1 ring-black/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:ring-white/12"
              >
                <img
                  src={proxyAssetUrl(mode() === 'before' ? props.before : props.after)}
                  alt={`${props.title}, ${activeZoomSide()}`}
                  class="max-h-[420px] w-full object-contain bg-page"
                  loading="lazy"
                  decoding="async"
                  referrerPolicy="no-referrer"
                  onError={() => {
                    if (mode() === 'before') setBeforeFailed(true);
                    else setAfterFailed(true);
                  }}
                />
                <span
                  aria-hidden="true"
                  class="pointer-events-none absolute top-2.5 left-2.5 rounded-md border border-white/15 bg-black/75 px-2 py-0.5 text-[11px] font-semibold text-white backdrop-blur-xs"
                >
                  {mode() === 'before' ? 'Before' : 'Now'}
                </span>
              </button>
            }
          >
            <div
              ref={stageRef}
              onPointerDown={handlePointerDown}
              onPointerMove={handlePointerMove}
              onPointerUp={handlePointerEnd}
              onPointerCancel={handlePointerEnd}
              style={{ 'touch-action': dragging() ? 'none' : 'pan-y' }}
              class="relative select-none overflow-hidden rounded-md bg-surface shadow-sm ring-1 ring-black/10 cursor-ew-resize dark:ring-white/12"
            >
              {/* Base layer: Now */}
              <img
                src={proxyAssetUrl(props.after)}
                alt={`${props.title}, now`}
                class="block max-h-[420px] w-full object-cover pointer-events-none"
                loading="lazy"
                decoding="async"
                draggable={false}
                referrerPolicy="no-referrer"
                onError={() => setAfterFailed(true)}
              />

              {/* Overlay layer: Before, clipped from right edge */}
              <div
                class="pointer-events-none absolute inset-0 overflow-hidden"
                style={{ 'clip-path': `inset(0 ${100 - split()}% 0 0)` }}
              >
                <img
                  src={proxyAssetUrl(props.before)}
                  alt={`${props.title}, before`}
                  class="block h-full w-full object-cover"
                  loading="lazy"
                  decoding="async"
                  draggable={false}
                  referrerPolicy="no-referrer"
                  onError={() => setBeforeFailed(true)}
                />
              </div>

              {/* Corner badges */}
              <span
                aria-hidden="true"
                class={`pointer-events-none absolute top-2.5 left-2.5 rounded-md border border-white/15 bg-black/75 px-2 py-0.5 text-[11px] font-semibold text-white backdrop-blur-xs transition-opacity ${
                  split() > 14 ? 'opacity-100' : 'opacity-0'
                }`}
              >
                Before
              </span>
              <span
                aria-hidden="true"
                class={`pointer-events-none absolute top-2.5 right-2.5 rounded-md border border-emerald-400/40 bg-emerald-950/85 px-2 py-0.5 text-[11px] font-semibold text-emerald-200 backdrop-blur-xs transition-opacity ${
                  split() < 86 ? 'opacity-100' : 'opacity-0'
                }`}
              >
                Now
              </span>

              {/* Vertical divider + tactile handle */}
              <div
                aria-hidden="true"
                class="pointer-events-none absolute inset-y-0 -translate-x-1/2"
                style={{ left: `${split()}%` }}
              >
                <div class="h-full w-0.5 bg-white shadow-[0_0_8px_rgba(0,0,0,0.7)]" />
                <div class="absolute top-1/2 left-1/2 flex h-8 w-8 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border-2 border-white bg-blue-600 text-white shadow-lg">
                  <ChevronsLeftRightIcon class="h-4 w-4" />
                </div>
              </div>

              {/* Keyboard-accessible range control */}
              <input
                type="range"
                min="4"
                max="96"
                value={split()}
                aria-label={`Compare ${props.title}, before and now`}
                onInput={(event) => setSplit(Number(event.currentTarget.value))}
                class="sr-only focus:not-sr-only focus:absolute focus:bottom-2 focus:left-1/2 focus:-translate-x-1/2 focus:z-10 focus:w-48 focus:rounded focus:bg-surface focus:p-1"
              />
            </div>
          </Show>
        </Show>
      </figure>
    </div>
  );
}

function VisualCard(props: {
  visual: ReleaseVisual;
  asSection?: boolean;
  onZoom: (side: 'before' | 'now') => void;
  onNavigate?: (route: string) => void;
}) {
  const cardBody = () => (
    <>
      <div class="flex flex-wrap items-start justify-between gap-3 px-4 pt-3.5 pb-3">
        <div class="min-w-0 flex-1 space-y-1">
          <Show when={props.visual.section}>
            {(section) => (
              <span class="inline-block rounded-full border border-border bg-surface px-2 py-0.5 text-[11px] font-medium text-muted">
                {section()}
              </span>
            )}
          </Show>
          <h3 class="text-sm font-semibold text-base-content sm:text-base">{props.visual.title}</h3>
          <Show when={props.visual.description}>
            <ReleaseText markdown={props.visual.description} compact />
          </Show>
        </div>

        <Show when={props.visual.route && props.onNavigate}>
          <button
            type="button"
            onClick={() => props.visual.route && props.onNavigate?.(props.visual.route)}
            class="inline-flex shrink-0 items-center gap-1 rounded-lg border border-border bg-surface px-2.5 py-1.5 text-xs font-medium text-blue-600 transition-colors hover:border-blue-400/70 hover:bg-surface-alt focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400"
          >
            <span>{routeActionLabel(props.visual.route!)}</span>
            <ArrowUpRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        </Show>
      </div>
      <div class="mt-auto px-3 pb-3">
        <Show
          when={props.visual.before}
          fallback={
            <ScreenshotFrame
              src={props.visual.after}
              title={props.visual.title}
              label="Now"
              onZoom={() => props.onZoom('now')}
            />
          }
        >
          {(before) => (
            <ComparisonStage
              before={before()}
              after={props.visual.after}
              title={props.visual.title}
              onZoom={props.onZoom}
            />
          )}
        </Show>
      </div>
    </>
  );

  return (
    <Show
      when={props.asSection}
      fallback={
        <article
          aria-label={props.visual.title}
          class="flex min-w-0 flex-col overflow-hidden rounded-xl border border-border bg-surface-alt/35"
        >
          {cardBody()}
        </article>
      }
    >
      <section
        aria-label={props.visual.title}
        class="flex flex-col overflow-hidden rounded-xl border border-border bg-surface-alt/35"
      >
        {cardBody()}
      </section>
    </Show>
  );
}

function FilmstripThumb(props: { visual: ReleaseVisual; active: boolean; onSelect: () => void }) {
  const [failed, setFailed] = createSignal(false);
  return (
    <button
      type="button"
      aria-pressed={props.active}
      onClick={() => props.onSelect()}
      class={`group flex min-w-0 flex-col gap-1.5 rounded-lg border p-1.5 text-left transition-all focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 ${
        props.active
          ? 'border-blue-500 bg-surface ring-2 ring-blue-500/25 shadow-xs'
          : 'border-border bg-surface-alt/30 hover:border-blue-400/60 hover:bg-surface'
      }`}
    >
      <div class="relative h-14 w-full overflow-hidden rounded border border-border/80 bg-page dark:border-white/10">
        <Show
          when={!failed()}
          fallback={
            <div class="flex h-full w-full items-center justify-center text-muted">
              <ImageIcon class="h-4 w-4" aria-hidden="true" />
            </div>
          }
        >
          <img
            src={proxyAssetUrl(props.visual.after)}
            alt=""
            class="h-full w-full object-cover transition-transform duration-200 group-hover:scale-105"
            loading="lazy"
            decoding="async"
            referrerPolicy="no-referrer"
            onError={() => setFailed(true)}
          />
        </Show>
        <Show when={props.visual.before}>
          <span
            aria-hidden="true"
            class="pointer-events-none absolute top-1 right-1 rounded bg-black/75 px-1.5 py-0.5 text-[10px] font-semibold text-white"
          >
            Before / Now
          </span>
        </Show>
      </div>
      <div class="min-w-0 px-0.5">
        <p class="truncate text-xs font-medium text-base-content">{props.visual.title}</p>
        <Show when={props.visual.section}>
          {(section) => (
            <p aria-hidden="true" class="truncate text-[11px] text-muted">
              {section()}
            </p>
          )}
        </Show>
      </div>
    </button>
  );
}

function GroupVisualThumb(props: { visual: ReleaseVisual; onZoom: () => void }) {
  const [failed, setFailed] = createSignal(false);
  return (
    <button
      type="button"
      onClick={() => props.onZoom()}
      aria-label={`Open screenshot for ${props.visual.title}`}
      class="group flex items-center gap-3 rounded-lg border border-border bg-surface p-2 text-left transition-colors hover:border-blue-400/70 hover:bg-surface-alt/50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
    >
      <div class="h-12 w-20 shrink-0 overflow-hidden rounded border border-border/80 bg-page p-0.5 dark:border-white/10">
        <Show
          when={!failed()}
          fallback={
            <div class="flex h-full w-full items-center justify-center text-muted">
              <ImageIcon class="h-4 w-4" aria-hidden="true" />
            </div>
          }
        >
          <img
            src={proxyAssetUrl(props.visual.after)}
            alt=""
            class="h-full w-full rounded-[3px] object-cover transition-transform duration-200 group-hover:scale-105"
            loading="lazy"
            decoding="async"
            referrerPolicy="no-referrer"
            onError={() => setFailed(true)}
          />
        </Show>
      </div>
      <div class="min-w-0 flex-1">
        <p class="truncate text-xs font-semibold text-base-content">{props.visual.title}</p>
        <p class="mt-0.5 flex items-center gap-1 text-[11px] text-blue-600 dark:text-blue-400">
          <Maximize2Icon class="h-3 w-3 shrink-0" aria-hidden="true" />
          <span>View screenshot</span>
        </p>
      </div>
    </button>
  );
}

function VisualLightbox(props: {
  visuals: ReleaseVisual[];
  state: LightboxState | null;
  onClose: () => void;
  onChange: (next: LightboxState) => void;
  onNavigate?: (route: string) => void;
}) {
  const [failedSrc, setFailedSrc] = createSignal<string | null>(null);

  const activeVisual = createMemo(() => {
    const current = props.state;
    if (!current) return null;
    return props.visuals[current.index] ?? null;
  });

  const activeSide = createMemo<'before' | 'now'>(() => {
    const current = props.state;
    const visual = activeVisual();
    if (!current || !visual) return 'now';
    return current.side === 'before' && visual.before ? 'before' : 'now';
  });

  const activeSrc = createMemo(() => {
    const visual = activeVisual();
    if (!visual) return '';
    return activeSide() === 'before' && visual.before ? visual.before : visual.after;
  });

  const step = (delta: number) => {
    const current = props.state;
    if (!current || props.visuals.length <= 1) return;
    const nextIndex = (current.index + delta + props.visuals.length) % props.visuals.length;
    props.onChange({ index: nextIndex, side: 'now' });
  };

  createEffect(() => {
    if (!props.state || typeof window === 'undefined') return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'ArrowLeft') {
        event.preventDefault();
        step(-1);
      } else if (event.key === 'ArrowRight') {
        event.preventDefault();
        step(1);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    onCleanup(() => window.removeEventListener('keydown', onKeyDown));
  });

  return (
    <Show when={activeVisual()}>
      {(visual) => (
        <Dialog
          isOpen={Boolean(props.state)}
          onClose={props.onClose}
          panelClass="max-w-5xl"
          ariaLabelledBy="whats-new-lightbox-title"
        >
          <div class="w-full" data-testid="whats-new-lightbox">
            <div class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-3.5">
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                  <h2
                    id="whats-new-lightbox-title"
                    class="truncate text-sm font-semibold text-base-content sm:text-base"
                  >
                    {visual().title}
                  </h2>
                  <Show when={visual().section}>
                    {(section) => (
                      <span class="rounded-full border border-border bg-surface-alt px-2 py-0.5 text-[11px] font-medium text-muted">
                        {section()}
                      </span>
                    )}
                  </Show>
                  <Show when={props.visuals.length > 1 && props.state}>
                    {(state) => (
                      <span class="text-xs tabular-nums text-muted">
                        {state().index + 1} / {props.visuals.length}
                      </span>
                    )}
                  </Show>
                </div>
              </div>

              <div class="flex items-center gap-2">
                <Show when={visual().before}>
                  <div
                    class="inline-flex rounded-lg border border-border bg-surface-alt p-0.5 text-xs"
                    role="group"
                    aria-label="Comparison view"
                  >
                    <button
                      type="button"
                      aria-pressed={activeSide() === 'before'}
                      onClick={() =>
                        props.state && props.onChange({ index: props.state.index, side: 'before' })
                      }
                      class={`rounded-md px-2.5 py-1 font-medium transition-colors ${
                        activeSide() === 'before'
                          ? 'bg-blue-600 text-white shadow-xs'
                          : 'text-muted hover:text-base-content'
                      }`}
                    >
                      Before
                    </button>
                    <button
                      type="button"
                      aria-pressed={activeSide() === 'now'}
                      onClick={() =>
                        props.state && props.onChange({ index: props.state.index, side: 'now' })
                      }
                      class={`rounded-md px-2.5 py-1 font-medium transition-colors ${
                        activeSide() === 'now'
                          ? 'bg-blue-600 text-white shadow-xs'
                          : 'text-muted hover:text-base-content'
                      }`}
                    >
                      Now
                    </button>
                  </div>
                </Show>

                <ActionIconButton
                  type="button"
                  onClick={props.onClose}
                  label="Close screenshot preview"
                  title="Close"
                  tone="muted"
                  size="sm"
                >
                  <XIcon class="h-4 w-4" aria-hidden="true" />
                </ActionIconButton>
              </div>
            </div>

            <div class="flex min-h-48 items-center justify-center bg-page p-4 sm:p-6">
              <Show
                when={failedSrc() !== activeSrc()}
                fallback={<p class="py-8 text-sm text-muted">Screenshot unavailable.</p>}
              >
                <img
                  src={proxyAssetUrl(activeSrc())}
                  alt={`${visual().title}, ${activeSide()}`}
                  class="max-h-[70vh] w-auto max-w-full rounded-lg bg-surface object-contain shadow-lg ring-1 ring-black/10 dark:ring-white/12"
                  referrerPolicy="no-referrer"
                  onError={() => setFailedSrc(activeSrc())}
                />
              </Show>
            </div>

            <div class="flex flex-wrap items-center justify-between gap-3 border-t border-border bg-surface-alt px-5 py-3">
              <div class="min-w-0 flex-1">
                <Show when={visual().description}>
                  <p class="text-xs leading-relaxed text-muted">{visual().description}</p>
                </Show>
              </div>
              <div class="flex shrink-0 flex-wrap items-center gap-2">
                <Show when={visual().route && props.onNavigate}>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      const route = visual().route;
                      props.onClose();
                      if (route) props.onNavigate?.(route);
                    }}
                  >
                    <span>{routeActionLabel(visual().route!)}</span>
                    <ArrowUpRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </Show>
                <Show when={props.visuals.length > 1}>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => step(-1)}
                    aria-label="Previous screenshot"
                  >
                    <ChevronLeftIcon class="h-4 w-4" aria-hidden="true" />
                    <span>Previous</span>
                  </Button>
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() => step(1)}
                    aria-label="Next screenshot"
                  >
                    <span>Next</span>
                    <ChevronRightIcon class="h-4 w-4" aria-hidden="true" />
                  </Button>
                </Show>
                <ExternalTextLink href={activeSrc()} variant="inline" class="text-xs">
                  Open original
                </ExternalTextLink>
              </div>
            </div>
          </div>
        </Dialog>
      )}
    </Show>
  );
}

/**
 * Post-update release view designed for quick visual exploration: Breaking
 * changes always lead, visual-rich releases open directly into a featured
 * spotlight stage with a clickable thumbnail filmstrip, drag-to-compare
 * Before/Now sliders, safe in-app deep links, and collapsed change groups
 * that preview their top headlines inline.
 */
export function WhatsNewContent(props: {
  content: ReleaseContent;
  newFeatures?: readonly NewFeature[];
  onNavigate?: (route: string) => void;
}) {
  const [knownIssuesOpen, setKnownIssuesOpen] = createSignal(false);
  const [upgradeNotesOpen, setUpgradeNotesOpen] = createSignal(false);
  const [expandedGroups, setExpandedGroups] = createSignal<Record<string, boolean>>({});
  const [spotlightIndex, setSpotlightIndex] = createSignal(0);
  const [lightbox, setLightbox] = createSignal<LightboxState | null>(null);

  const clampedSpotlightIndex = createMemo(() => {
    const count = props.content.visuals.length;
    if (count === 0) return 0;
    return Math.min(spotlightIndex(), count - 1);
  });

  const activeSpotlightVisual = createMemo(
    () => props.content.visuals[clampedSpotlightIndex()] ?? null,
  );

  const stepSpotlight = (delta: number) => {
    const count = props.content.visuals.length;
    if (count <= 1) return;
    setSpotlightIndex((current) => (current + delta + count) % count);
  };

  const knownIssuesCompact = createMemo(
    () =>
      props.content.knownIssuesCount <= COMPACT_KNOWN_ISSUES_MAX_ITEMS &&
      (props.content.knownIssues?.length ?? 0) <= COMPACT_KNOWN_ISSUES_MAX_CHARS,
  );

  const upgradeNotesCompact = createMemo(
    () =>
      props.content.upgradeNotesCount <= COMPACT_UPGRADE_NOTES_MAX_ITEMS &&
      (props.content.upgradeNotes?.length ?? 0) <= COMPACT_UPGRADE_NOTES_MAX_CHARS,
  );

  const totalChangeItems = createMemo(() =>
    props.content.changeGroups.reduce((sum, group) => sum + Math.max(group.itemCount, 1), 0),
  );

  const totalChangeChars = createMemo(() =>
    props.content.changeGroups.reduce((sum, group) => sum + group.body.length, 0),
  );

  const shouldCollapseGroups = createMemo(
    () =>
      props.content.changeGroups.length > COMPACT_CHANGE_GROUPS_MAX_SECTIONS ||
      totalChangeItems() > COMPACT_CHANGE_GROUPS_MAX_ITEMS ||
      totalChangeChars() > COMPACT_CHANGE_GROUPS_MAX_CHARS,
  );

  const leadsWithVisualGallery = createMemo(() => props.content.visuals.length > 1);

  const visualsBySection = createMemo(() => {
    const map = new Map<string, { visual: ReleaseVisual; index: number }[]>();
    props.content.visuals.forEach((visual, index) => {
      if (!visual.section) return;
      const existing = map.get(visual.section);
      if (existing) {
        existing.push({ visual, index });
      } else {
        map.set(visual.section, [{ visual, index }]);
      }
    });
    return map;
  });

  const isGroupExpanded = (label: string) => Boolean(expandedGroups()[label]);

  const allGroupsExpanded = createMemo(
    () =>
      props.content.changeGroups.length > 0 &&
      props.content.changeGroups.every((group) => Boolean(expandedGroups()[group.label])),
  );

  const toggleGroup = (label: string) => {
    setExpandedGroups((current) => ({ ...current, [label]: !current[label] }));
  };

  const toggleAllGroups = () => {
    const nextOpen = !allGroupsExpanded();
    const next: Record<string, boolean> = {};
    for (const group of props.content.changeGroups) {
      next[group.label] = nextOpen;
    }
    setExpandedGroups(next);
  };

  const highlightsSection = () => (
    <Show when={props.content.highlights.length > 0}>
      <section aria-label="Highlights" class="space-y-2.5">
        <Show when={props.content.changeGroups.length > 0 || props.content.visuals.length > 0}>
          <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">Highlights</h3>
        </Show>
        <ul class="space-y-2">
          <For each={props.content.highlights}>
            {(item) => (
              <li class="flex items-start gap-2.5 text-sm leading-relaxed text-base-content">
                <span
                  class="mt-2 h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500 dark:bg-emerald-400"
                  aria-hidden="true"
                />
                <span>{item}</span>
              </li>
            )}
          </For>
        </ul>
      </section>
    </Show>
  );

  return (
    <div class="space-y-5">
      <Show when={props.content.breakingChanges}>
        {(breaking) => (
          <section
            aria-label="Breaking changes"
            class="rounded-lg border border-amber-500/40 bg-amber-500/5 p-4"
          >
            <div class="mb-2 flex items-center gap-2 text-amber-700 dark:text-amber-300">
              <AlertTriangleIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
              <h3 class="text-sm font-semibold">Breaking changes</h3>
            </div>
            <ReleaseText markdown={breaking()} />
          </section>
        )}
      </Show>

      <Show when={props.newFeatures?.length}>
        <section aria-label="New pages" class="space-y-2">
          <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">New pages</h3>
          <ul class="divide-y divide-border rounded-lg border border-border">
            <For each={props.newFeatures}>
              {(feature) => (
                <li class="flex flex-col gap-2 p-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
                  <div class="min-w-0 text-sm">
                    <p class="font-semibold text-base-content">{feature.name}</p>
                    <p class="text-muted">{feature.summary}</p>
                  </div>
                  <Show when={props.onNavigate}>
                    {(navigate) => (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        class="min-h-11 shrink-0 self-start sm:min-h-0 sm:self-auto"
                        onClick={() => navigate()(feature.route)}
                      >
                        Open {feature.name}
                      </Button>
                    )}
                  </Show>
                </li>
              )}
            </For>
          </ul>
        </section>
      </Show>

      <Show when={leadsWithVisualGallery()}>
        <section aria-label="Visual highlights" class="space-y-3">
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">
              Visual highlights ({props.content.visuals.length})
            </h3>
            <div class="flex items-center gap-1.5">
              <span class="text-xs tabular-nums text-muted">
                {clampedSpotlightIndex() + 1} / {props.content.visuals.length}
              </span>
              <ActionIconButton
                type="button"
                onClick={() => stepSpotlight(-1)}
                label="Previous visual highlight"
                title="Previous"
                tone="muted"
                size="sm"
              >
                <ChevronLeftIcon class="h-4 w-4" aria-hidden="true" />
              </ActionIconButton>
              <ActionIconButton
                type="button"
                onClick={() => stepSpotlight(1)}
                label="Next visual highlight"
                title="Next"
                tone="muted"
                size="sm"
              >
                <ChevronRightIcon class="h-4 w-4" aria-hidden="true" />
              </ActionIconButton>
            </div>
          </div>

          <Show when={activeSpotlightVisual()} keyed>
            {(visual) => (
              <VisualCard
                visual={visual}
                onZoom={(side) => setLightbox({ index: clampedSpotlightIndex(), side })}
                onNavigate={props.onNavigate}
              />
            )}
          </Show>

          <div
            class="grid grid-cols-2 gap-2.5 sm:grid-cols-3"
            data-testid="whats-new-filmstrip"
            aria-label="Visual highlight switcher"
          >
            <For each={props.content.visuals}>
              {(visual, index) => (
                <FilmstripThumb
                  visual={visual}
                  active={clampedSpotlightIndex() === index()}
                  onSelect={() => setSpotlightIndex(index())}
                />
              )}
            </For>
          </div>
        </section>
      </Show>

      {highlightsSection()}

      <Show when={props.content.visuals.length === 1}>
        <VisualCard
          visual={props.content.visuals[0]}
          asSection
          onZoom={(side) => setLightbox({ index: 0, side })}
          onNavigate={props.onNavigate}
        />
      </Show>

      <Show when={props.content.knownIssues}>
        {(knownIssues) => (
          <Show
            when={knownIssuesCompact()}
            fallback={
              <section
                aria-label="Known issues"
                class="overflow-hidden rounded-lg border border-amber-500/40 bg-amber-500/5"
              >
                <button
                  type="button"
                  aria-expanded={knownIssuesOpen()}
                  aria-controls="whats-new-known-issues"
                  onClick={() => setKnownIssuesOpen((open) => !open)}
                  class="flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition-colors hover:bg-amber-500/10 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-blue-500"
                >
                  <span class="flex min-w-0 items-center gap-2 text-amber-700 dark:text-amber-300">
                    <AlertTriangleIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
                    <span class="text-sm font-medium">Known issues</span>
                  </span>
                  <span class="flex shrink-0 items-center gap-2">
                    <span class="rounded-full bg-amber-500/15 px-2 py-0.5 text-xs font-medium tabular-nums text-amber-800 dark:text-amber-200">
                      {props.content.knownIssuesCount}
                    </span>
                    <ChevronDownIcon
                      class={`h-4 w-4 text-amber-700 transition-transform dark:text-amber-300 ${
                        knownIssuesOpen() ? 'rotate-180' : ''
                      }`}
                      aria-hidden="true"
                    />
                  </span>
                </button>
                <Show when={knownIssuesOpen()}>
                  <div id="whats-new-known-issues" class="border-t border-amber-500/20 px-4 py-3">
                    <ReleaseText markdown={knownIssues()} />
                  </div>
                </Show>
              </section>
            }
          >
            <section
              aria-label="Known issues"
              class="rounded-lg border border-amber-500/40 bg-amber-500/5 p-3.5"
            >
              <div class="mb-2 flex items-center gap-2 text-amber-700 dark:text-amber-300">
                <AlertTriangleIcon class="h-4 w-4 shrink-0" aria-hidden="true" />
                <h3 class="text-sm font-semibold">Known issues</h3>
              </div>
              <ReleaseText markdown={knownIssues()} />
            </section>
          </Show>
        )}
      </Show>

      <Show when={props.content.changeGroups.length > 0}>
        <Show
          when={shouldCollapseGroups()}
          fallback={
            <section aria-label="Changes" class="space-y-4">
              <For each={props.content.changeGroups}>
                {(group) => (
                  <div class="space-y-2">
                    <h3 class="text-sm font-semibold text-base-content">{group.label}</h3>
                    <ReleaseText markdown={group.body} />
                  </div>
                )}
              </For>
            </section>
          }
        >
          <section aria-label="Changes" class="space-y-2">
            <div class="flex items-center justify-between gap-2">
              <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">
                All changes ({totalChangeItems()})
              </h3>
              <button
                type="button"
                onClick={toggleAllGroups}
                class="rounded text-xs font-medium text-blue-600 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-400"
              >
                {allGroupsExpanded() ? 'Collapse all' : 'Expand all'}
              </button>
            </div>
            <div class="divide-y divide-border overflow-hidden rounded-lg border border-border bg-surface">
              <For each={props.content.changeGroups}>
                {(group, index) => {
                  const panelId = `whats-new-group-${index()}`;
                  const linkedVisuals = () => visualsBySection().get(group.label) ?? [];
                  return (
                    <div>
                      <button
                        type="button"
                        aria-expanded={isGroupExpanded(group.label)}
                        aria-controls={panelId}
                        onClick={() => toggleGroup(group.label)}
                        class="flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition-colors hover:bg-surface-alt/60 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-blue-500"
                      >
                        <span class="min-w-0 flex-1">
                          <span class="block text-sm font-medium text-base-content">
                            {group.label}
                          </span>
                          <Show
                            when={!isGroupExpanded(group.label) && group.previewTitles.length > 0}
                          >
                            <span
                              aria-hidden="true"
                              class="mt-0.5 block truncate text-xs font-normal text-muted"
                            >
                              {group.previewTitles.join(' · ')}
                            </span>
                          </Show>
                        </span>
                        <span class="flex shrink-0 items-center gap-2">
                          <Show when={linkedVisuals().length > 0}>
                            <span
                              class="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium tabular-nums text-emerald-700 dark:text-emerald-300"
                              title={`${linkedVisuals().length} screenshot${linkedVisuals().length === 1 ? '' : 's'}`}
                            >
                              <ImageIcon class="h-3 w-3" aria-hidden="true" />
                              <span>{linkedVisuals().length}</span>
                            </span>
                          </Show>
                          <span class="rounded-full bg-surface-alt px-2 py-0.5 text-xs tabular-nums text-muted">
                            {group.itemCount}
                          </span>
                          <ChevronDownIcon
                            class={`h-4 w-4 text-muted transition-transform ${
                              isGroupExpanded(group.label) ? 'rotate-180' : ''
                            }`}
                            aria-hidden="true"
                          />
                        </span>
                      </button>
                      <Show when={isGroupExpanded(group.label)}>
                        <div
                          id={panelId}
                          class="space-y-3 border-t border-border/60 bg-surface-alt/25 px-4 py-3"
                        >
                          <Show when={linkedVisuals().length > 0}>
                            <div class="grid gap-2 sm:grid-cols-2">
                              <For each={linkedVisuals()}>
                                {(entry) => (
                                  <GroupVisualThumb
                                    visual={entry.visual}
                                    onZoom={() => {
                                      setSpotlightIndex(entry.index);
                                      setLightbox({ index: entry.index, side: 'now' });
                                    }}
                                  />
                                )}
                              </For>
                            </div>
                          </Show>
                          <ReleaseText markdown={group.body} />
                        </div>
                      </Show>
                    </div>
                  );
                }}
              </For>
            </div>
          </section>
        </Show>
      </Show>

      <Show when={props.content.upgradeNotes}>
        {(upgradeNotes) => (
          <Show
            when={upgradeNotesCompact()}
            fallback={
              <section
                aria-label="Upgrade notes"
                class="overflow-hidden rounded-lg border border-border bg-surface"
              >
                <button
                  type="button"
                  aria-expanded={upgradeNotesOpen()}
                  aria-controls="whats-new-upgrade-notes"
                  onClick={() => setUpgradeNotesOpen((open) => !open)}
                  class="flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left transition-colors hover:bg-surface-alt/60 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-blue-500"
                >
                  <span class="text-sm font-medium text-base-content">Upgrade notes</span>
                  <span class="flex shrink-0 items-center gap-2">
                    <span class="rounded-full bg-surface-alt px-2 py-0.5 text-xs tabular-nums text-muted">
                      {props.content.upgradeNotesCount}
                    </span>
                    <ChevronDownIcon
                      class={`h-4 w-4 text-muted transition-transform ${
                        upgradeNotesOpen() ? 'rotate-180' : ''
                      }`}
                      aria-hidden="true"
                    />
                  </span>
                </button>
                <Show when={upgradeNotesOpen()}>
                  <div
                    id="whats-new-upgrade-notes"
                    class="border-t border-border/60 bg-surface-alt/25 px-4 py-3"
                  >
                    <ReleaseText markdown={upgradeNotes()} />
                  </div>
                </Show>
              </section>
            }
          >
            <section aria-label="Upgrade notes" class="space-y-2 border-t border-border pt-4">
              <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">
                Upgrade notes
              </h3>
              <ReleaseText markdown={upgradeNotes()} />
            </section>
          </Show>
        )}
      </Show>

      <VisualLightbox
        visuals={props.content.visuals}
        state={lightbox()}
        onClose={() => setLightbox(null)}
        onChange={(next) => setLightbox(next)}
        onNavigate={props.onNavigate}
      />
    </div>
  );
}
