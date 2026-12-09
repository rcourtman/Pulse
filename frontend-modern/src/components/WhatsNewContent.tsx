import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import DOMPurify from 'dompurify';
import { marked } from 'marked';
import AlertTriangleIcon from 'lucide-solid/icons/alert-triangle';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import ChevronLeftIcon from 'lucide-solid/icons/chevron-left';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import ImageIcon from 'lucide-solid/icons/image';
import Maximize2Icon from 'lucide-solid/icons/maximize-2';
import XIcon from 'lucide-solid/icons/x';
import { ActionIconButton, Button } from './shared/Button';
import { Dialog } from './shared/Dialog';
import { ExternalTextLink } from './shared/ExternalTextLink';
import type { ReleaseVisual, WhatsNewContent as ReleaseContent } from './whatsNewModel';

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

function ScreenshotFrame(props: {
  src: string;
  title: string;
  label: string;
  showHeader?: boolean;
  onZoom: () => void;
}) {
  const [failed, setFailed] = createSignal(false);
  return (
    <figure class="min-w-0 overflow-hidden rounded-lg border border-border bg-surface">
      <Show when={props.showHeader !== false}>
        <figcaption class="flex items-center justify-between border-b border-border bg-surface-alt/40 px-3 py-1.5 text-xs font-medium text-muted">
          <span>{props.label}</span>
          <span class="text-[11px] font-normal text-muted/80">Click to zoom</span>
        </figcaption>
      </Show>
      <Show
        when={!failed()}
        fallback={<p class="p-4 text-sm text-muted">Screenshot unavailable.</p>}
      >
        <button
          type="button"
          onClick={() => props.onZoom()}
          aria-label={`View ${props.title}, ${props.label.toLowerCase()}, full size`}
          class="group relative block w-full cursor-zoom-in overflow-hidden bg-surface-alt/20 text-left focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-blue-500"
        >
          <img
            src={proxyAssetUrl(props.src)}
            alt={`${props.title}, ${props.label.toLowerCase()}`}
            class="h-auto w-full object-cover transition-transform duration-200 group-hover:scale-[1.01]"
            loading="lazy"
            decoding="async"
            referrerPolicy="no-referrer"
            onError={() => setFailed(true)}
          />
          <span
            aria-hidden="true"
            class="pointer-events-none absolute bottom-2 right-2 inline-flex items-center gap-1 rounded-md border border-border/80 bg-surface/90 px-2 py-1 text-[11px] font-medium text-base-content opacity-0 shadow-sm backdrop-blur-xs transition-opacity group-hover:opacity-100 group-focus-visible:opacity-100"
          >
            <Maximize2Icon class="h-3 w-3" />
            <span>Zoom</span>
          </span>
        </button>
      </Show>
    </figure>
  );
}

function VisualCard(props: {
  visual: ReleaseVisual;
  asSection?: boolean;
  onZoom: (side: 'before' | 'now') => void;
}) {
  const isComparison = () => Boolean(props.visual.before);

  const cardBody = () => (
    <>
      <div class="flex flex-1 flex-col gap-1 px-4 pt-3.5 pb-3">
        <Show when={props.visual.section}>
          {(section) => (
            <span class="w-fit rounded-full border border-border bg-surface px-2 py-0.5 text-[11px] font-medium text-muted">
              {section()}
            </span>
          )}
        </Show>
        <h3 class="text-sm font-semibold text-base-content">{props.visual.title}</h3>
        <Show when={props.visual.description}>
          <ReleaseText markdown={props.visual.description} compact />
        </Show>
      </div>
      <div class="mt-auto px-3 pb-3">
        <div class={isComparison() ? 'grid gap-3 sm:grid-cols-2' : 'grid gap-3'}>
          <Show when={props.visual.before}>
            {(before) => (
              <ScreenshotFrame
                src={before()}
                title={props.visual.title}
                label="Before"
                showHeader
                onZoom={() => props.onZoom('before')}
              />
            )}
          </Show>
          <ScreenshotFrame
            src={props.visual.after}
            title={props.visual.title}
            label="Now"
            showHeader={isComparison()}
            onZoom={() => props.onZoom('now')}
          />
        </div>
      </div>
    </>
  );

  return (
    <Show
      when={props.asSection}
      fallback={
        <article
          aria-label={props.visual.title}
          class={`flex min-w-0 flex-col overflow-hidden rounded-xl border border-border bg-surface-alt/30 ${
            isComparison() ? 'sm:col-span-2' : ''
          }`}
        >
          {cardBody()}
        </article>
      }
    >
      <section
        aria-label={props.visual.title}
        class="flex flex-col overflow-hidden rounded-xl border border-border bg-surface-alt/30"
      >
        {cardBody()}
      </section>
    </Show>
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
      <div class="h-12 w-20 shrink-0 overflow-hidden rounded border border-border bg-surface-alt/40">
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

            <div class="flex min-h-48 items-center justify-center bg-surface-alt/40 p-4 sm:p-6">
              <Show
                when={failedSrc() !== activeSrc()}
                fallback={<p class="py-8 text-sm text-muted">Screenshot unavailable.</p>}
              >
                <img
                  src={proxyAssetUrl(activeSrc())}
                  alt={`${visual().title}, ${activeSide()}`}
                  class="max-h-[70vh] w-auto max-w-full rounded-lg border border-border bg-surface object-contain shadow-md"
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
              <div class="flex shrink-0 items-center gap-2">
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
 * Post-update release view designed for quick visual scanning: Breaking changes
 * always lead, followed by Highlights and visual feature cards with in-app
 * zoom. Short Known issues, compact change lists, and brief Upgrade notes
 * render inline, while long lists collapse into expandable sections with item
 * counts and linked screenshot previews.
 */
export function WhatsNewContent(props: { content: ReleaseContent }) {
  const [knownIssuesOpen, setKnownIssuesOpen] = createSignal(false);
  const [upgradeNotesOpen, setUpgradeNotesOpen] = createSignal(false);
  const [expandedGroups, setExpandedGroups] = createSignal<Record<string, boolean>>({});
  const [lightbox, setLightbox] = createSignal<LightboxState | null>(null);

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

      <Show when={props.content.visuals.length === 1}>
        <VisualCard
          visual={props.content.visuals[0]}
          asSection
          onZoom={(side) => setLightbox({ index: 0, side })}
        />
      </Show>

      <Show when={props.content.visuals.length > 1}>
        <section aria-label="Visual highlights" class="space-y-3">
          <div class="flex items-center justify-between gap-2">
            <h3 class="text-xs font-semibold uppercase tracking-wide text-muted">
              Visual highlights ({props.content.visuals.length})
            </h3>
            <span class="text-xs text-muted">Click any image to zoom</span>
          </div>
          <div class="grid gap-4 sm:grid-cols-2">
            <For each={props.content.visuals}>
              {(visual, index) => (
                <VisualCard
                  visual={visual}
                  onZoom={(side) => setLightbox({ index: index(), side })}
                />
              )}
            </For>
          </div>
        </section>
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
                        <span class="min-w-0 text-sm font-medium text-base-content">
                          {group.label}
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
                                    onZoom={() => setLightbox({ index: entry.index, side: 'now' })}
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
      />
    </div>
  );
}
