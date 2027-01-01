import {
  Accessor,
  Component,
  createEffect,
  For,
  JSX,
  on,
  onCleanup,
  onMount,
  Setter,
  Show,
} from 'solid-js';
import ChevronRight from 'lucide-solid/icons/chevron-right';
import { Card } from '@/components/shared/Card';
import { PageHeader } from '@/components/shared/PageHeader';
import { SearchInput } from '@/components/shared/SearchInput';
import {
  getSettingsSearchCount,
  getSettingsSearchEmptyState,
  getSettingsShellCopy,
  getSettingsUnsavedChangesBanner,
} from '@/utils/settingsShellPresentation';
import type { SettingsHeaderMeta, SettingsNavGroup, SettingsTab } from './settingsNavigationModel';
import { setShowsAllSettings, showsAllSettings } from '@/features/firstSystem/shortSettings';
import { startedSimple } from '@/features/firstSystem/startedSimple';
import { isInfrastructureSettingsTab } from './settingsNavigationModel';

interface SettingsPageShellProps {
  headerMeta: Accessor<SettingsHeaderMeta>;
  hasUnsavedChanges: Accessor<boolean>;
  activeTabSaveBehavior: Accessor<'system' | undefined>;
  saveSettings: () => void;
  discardChanges: () => void;
  isMobileMenuOpen: Accessor<boolean>;
  setIsMobileMenuOpen: Setter<boolean>;
  sidebarCollapsed: Accessor<boolean>;
  setSidebarCollapsed: Setter<boolean>;
  searchQuery: Accessor<string>;
  setSearchQuery: Setter<string>;
  filteredTabGroups: Accessor<SettingsNavGroup[]>;
  flatTabs: Accessor<SettingsNavGroup['items']>;
  activeTab: Accessor<SettingsTab>;
  setActiveTab: (tab: SettingsTab) => void;
  isPro: Accessor<boolean>;
  children: JSX.Element;
}

export const SettingsPageShell: Component<SettingsPageShellProps> = (props) => {
  const shellCopy = () => getSettingsShellCopy();
  const unsavedChangesBanner = () => getSettingsUnsavedChangesBanner();
  const infrastructureWorkspaceActive = () => isInfrastructureSettingsTab(props.activeTab());
  const searchResultCount = () =>
    getSettingsSearchCount(
      props.filteredTabGroups().reduce((total, group) => total + group.items.length, 0),
    );
  const isSidebarItemActive = (itemId: SettingsTab) =>
    itemId === 'infrastructure-systems'
      ? isInfrastructureSettingsTab(props.activeTab())
      : props.activeTab() === itemId;

  let searchInput: HTMLInputElement | undefined;
  let mobileTrigger: HTMLButtonElement | undefined;
  let sidebarToggle: HTMLButtonElement | undefined;

  const closeMobileMenu = (returnFocus: boolean) => {
    if (!props.isMobileMenuOpen()) return;
    props.setIsMobileMenuOpen(false);
    if (returnFocus) mobileTrigger?.focus();
  };

  // Wait until the route update is rendered before focusing the newly visible trigger.
  // Back and Forward can also move between two URLs for the same tab.
  const revealDestination = () => {
    if (props.isMobileMenuOpen()) queueMicrotask(() => closeMobileMenu(true));
  };
  createEffect(on(props.activeTab, revealDestination, { defer: true }));
  onMount(() => {
    window.addEventListener('popstate', revealDestination);
    onCleanup(() => window.removeEventListener('popstate', revealDestination));
  });

  const toggleSidebar = (event: MouseEvent) => {
    props.setIsMobileMenuOpen(false);
    props.setSidebarCollapsed((collapsed) => !collapsed);
    if (event.detail === 0) sidebarToggle?.focus();
  };

  const handleMenuKeyDown = (event: KeyboardEvent) => {
    if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return;
    if (props.searchQuery()) {
      props.setSearchQuery('');
      searchInput?.focus();
    } else if (props.isMobileMenuOpen()) {
      closeMobileMenu(true);
    } else {
      return;
    }
    event.preventDefault();
  };

  const showsUnsavedBar = () =>
    props.hasUnsavedChanges() && props.activeTabSaveBehavior() === 'system';
  let contentBody: HTMLDivElement | undefined;
  let lastContentControl: HTMLElement | undefined;
  let savingFromBar = false;
  // Saving removes the bar and its buttons. Go back to the setting that was being
  // edited instead of the top of the page.
  createEffect(
    on(
      showsUnsavedBar,
      (shown) => {
        if (shown || !savingFromBar) return;
        savingFromBar = false;
        queueMicrotask(() => {
          if (document.activeElement && document.activeElement !== document.body) return;
          const control = lastContentControl;
          const target =
            control?.isConnected && !control.matches(':disabled') ? control : contentBody;
          target?.focus({ preventScroll: true });
        });
      },
      { defer: true },
    ),
  );

  let mobileHeader: HTMLDivElement | undefined;
  const revealFocusedControl = ({ target }: FocusEvent) => {
    if (target instanceof HTMLElement && target !== contentBody) lastContentControl = target;
    const header = mobileHeader;
    if (!header?.offsetHeight || !(target instanceof HTMLElement)) return;
    if (!target.matches(':focus-visible')) return;
    const scroll = header.closest<HTMLElement>('.app-scroll-shell');
    if (!scroll) return;

    // The browser may do no scrolling when a focused control is within the
    // scroll area but behind the sticky header. Allow its own focus scrolling
    // first, then move only enough to reveal the control and its outline.
    requestAnimationFrame(() => {
      if (!header.isConnected || document.activeElement !== target) return;
      const overlay = header.getBoundingClientRect();
      const control = target.getBoundingClientRect();
      const left = Math.max(overlay.left, control.left);
      const right = Math.min(overlay.right, control.right);
      const top = Math.max(overlay.top, control.top);
      const bottom = Math.min(overlay.bottom, control.bottom);
      if (right <= left || bottom <= top) return;
      const hit = document.elementFromPoint((left + right) / 2, (top + bottom) / 2);
      if (header.contains(hit)) {
        scroll.scrollBy({
          top: Math.floor(control.top - overlay.bottom) - 4,
          behavior: 'instant',
        });
      }
    });
  };

  return (
    <div data-settings-shell class="min-w-0 max-w-full space-y-0 lg:space-y-6">
      <div class="hidden lg:block">
        <PageHeader title={props.headerMeta().title} description={props.headerMeta().description} />
      </div>

      <Card
        padding="none"
        border={false}
        class="relative flex min-w-0 max-w-full overflow-visible border-y border-border max-sm:rounded-none sm:border lg:min-h-[600px] lg:flex-row lg:overflow-hidden"
      >
        <nav
          data-settings-navigation
          on:keydown={handleMenuKeyDown}
          class={`${props.isMobileMenuOpen() ? 'flex w-full flex-col' : 'hidden lg:flex lg:flex-col'} ${props.sidebarCollapsed() ? 'lg:w-16 lg:min-w-16 lg:max-w-16 lg:basis-16' : 'lg:w-72 lg:min-w-[18rem] lg:max-w-[18rem] lg:basis-[18rem]'} relative z-10 max-h-[calc(100dvh-var(--pulse-mobile-nav-height,4rem)-4.5rem)] shrink-0 overflow-y-auto overscroll-contain border-b border-border bg-surface transition-all duration-200 lg:max-h-none lg:overflow-visible lg:border-b-0 lg:border-r lg:bg-transparent lg:align-top`}
          aria-label={shellCopy().navigationAriaLabel}
        >
          <div
            class={`${props.sidebarCollapsed() ? 'px-2' : 'px-3 lg:px-4'} space-y-4 pt-3 pb-[calc(var(--pulse-mobile-nav-height,0px)+1rem)] transition-all duration-200 lg:sticky lg:top-0 lg:space-y-5 lg:py-5`}
          >
            <Show when={!props.sidebarCollapsed()}>
              <div class="flex min-h-11 items-center justify-between border-b border-border pb-2 lg:min-h-0">
                <div
                  role="heading"
                  // On a phone the open list replaces the page and its title.
                  aria-level={props.isMobileMenuOpen() ? '1' : '2'}
                  class="text-base font-semibold tracking-tight text-base-content lg:text-sm"
                >
                  {shellCopy().navigationTitle}
                </div>
                <button
                  type="button"
                  onClick={(event) => closeMobileMenu(event.detail === 0)}
                  class="inline-flex min-h-11 min-w-11 items-center justify-center rounded-md text-muted transition-colors active:bg-surface-hover lg:hidden"
                  aria-label={shellCopy().mobileCloseLabel}
                >
                  <svg
                    class="h-5 w-5"
                    fill="none"
                    viewBox="0 0 24 24"
                    stroke="currentColor"
                    stroke-width="2"
                  >
                    <path stroke-linecap="round" stroke-linejoin="round" d="M6 18 18 6M6 6l12 12" />
                  </svg>
                </button>
                <button
                  type="button"
                  ref={sidebarToggle}
                  onClick={toggleSidebar}
                  class="hidden rounded-md p-1 transition-colors hover:bg-surface-hover lg:inline-flex"
                  aria-label={shellCopy().collapseSidebarLabel}
                  aria-controls="settings-sidebar-menu"
                  aria-expanded="true"
                >
                  <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path
                      stroke-linecap="round"
                      stroke-linejoin="round"
                      stroke-width="2"
                      d="M11 19l-7-7 7-7m8 14l-7-7 7-7"
                    />
                  </svg>
                </button>
              </div>
            </Show>
            <Show when={props.sidebarCollapsed()}>
              <button
                type="button"
                ref={sidebarToggle}
                onClick={toggleSidebar}
                class="hidden w-full rounded-md p-2 transition-colors hover:bg-surface-hover lg:block"
                aria-label={shellCopy().expandSidebarLabel}
                aria-controls="settings-sidebar-menu"
                aria-expanded="false"
              >
                <svg class="w-5 h-5 mx-auto" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    stroke-width="2"
                    d="M13 5l7 7-7 7M5 5l7 7-7 7"
                  />
                </svg>
              </button>
            </Show>
            <div id="settings-sidebar-menu" class="space-y-4">
              <Show when={!props.sidebarCollapsed()}>
                <div class="pb-1 lg:px-2 lg:pb-2">
                  <SearchInput
                    inputRef={(input) => (searchInput = input)}
                    typeToSearch={Boolean(searchInput?.offsetWidth)}
                    value={props.searchQuery}
                    onChange={props.setSearchQuery}
                    placeholder={shellCopy().searchPlaceholder}
                    class="w-full"
                    captureBackspace
                    clearOnEscape
                    shortcutHint={shellCopy().searchShortcutHint}
                  />
                </div>
              </Show>

              {/* Stays in the page so a search result is read out when it changes. */}
              <div role="status" class="contents">
                <Show when={props.searchQuery().trim().length > 0}>
                  <Show
                    when={props.filteredTabGroups().length === 0}
                    fallback={<span class="sr-only">{searchResultCount()}</span>}
                  >
                    <div class="py-4 px-4 text-center text-sm text-muted">
                      {getSettingsSearchEmptyState(props.searchQuery()).text}
                    </div>
                  </Show>
                </Show>
              </div>

              <For each={props.filteredTabGroups()}>
                {(group) => (
                  <div role="group" aria-label={group.label} class="mb-4 lg:mb-2 lg:space-y-2">
                    <Show
                      when={
                        !props.sidebarCollapsed() &&
                        !(group.items.length === 1 && group.items[0]?.label === group.label)
                      }
                    >
                      <p class="mb-1.5 px-2 text-[11px] font-semibold uppercase tracking-wider text-muted lg:mb-0 lg:px-0 lg:text-xs lg:font-medium">
                        {group.label}
                      </p>
                    </Show>
                    <div class="flex flex-col divide-y divide-border-subtle overflow-hidden rounded-md border border-border-subtle bg-surface-alt lg:space-y-1.5 lg:divide-y-0 lg:overflow-visible lg:rounded-none lg:border-0 lg:bg-transparent">
                      <For each={group.items}>
                        {(item) => {
                          const isActive = () => isSidebarItemActive(item.id);
                          return (
                            <button
                              type="button"
                              aria-current={isActive() ? 'page' : undefined}
                              disabled={item.disabled}
                              class={`group flex min-h-12 w-full items-center ${props.sidebarCollapsed() ? 'justify-center' : 'justify-between'} lg:min-h-0 lg:rounded-md ${props.sidebarCollapsed() ? 'px-2 py-2.5' : 'px-3 py-2.5 lg:px-3 lg:py-2'} text-sm font-medium transition-colors ${item.disabled ? 'cursor-not-allowed text-muted opacity-60' : isActive() ? 'bg-surface text-blue-600 dark:text-blue-300 lg:bg-blue-50 lg:dark:bg-blue-900/25 lg:dark:text-blue-200' : 'hover:text-base-content active:bg-surface-hover lg:hover:bg-surface-hover lg:active:bg-transparent'}`}
                              onClick={(event) => {
                                if (item.disabled) return;
                                closeMobileMenu(event.detail === 0);
                                props.setActiveTab(item.id);
                              }}
                              aria-label={props.sidebarCollapsed() ? item.label : undefined}
                              title={props.sidebarCollapsed() ? item.label : undefined}
                            >
                              <div class="flex w-full items-center gap-3 lg:gap-2.5">
                                <div
                                  class={`flex h-8 w-8 items-center justify-center rounded-md lg:h-auto lg:w-auto lg:rounded-none ${isActive() ? 'bg-blue-100 text-blue-600 dark:bg-blue-900/25 dark:text-blue-400 lg:bg-transparent' : 'bg-surface text-muted lg:bg-transparent lg:text-inherit'}`}
                                >
                                  <item.icon
                                    class="w-5 h-5 lg:w-4 lg:h-4"
                                    aria-hidden="true"
                                    {...(item.iconProps || {})}
                                  />
                                </div>
                                <Show when={!props.sidebarCollapsed()}>
                                  <span
                                    class={`truncate flex-1 text-left ${isActive() ? 'font-semibold lg:font-medium' : ''}`}
                                  >
                                    {item.label}
                                  </span>
                                  <Show when={item.badge && !props.isPro()}>
                                    <span class="ml-auto px-1.5 py-0.5 text-[10px] font-bold uppercase tracking-wider bg-indigo-600 text-white rounded-md shadow-none">
                                      {item.badge}
                                    </span>
                                  </Show>
                                  <ChevronRight class="w-4 h-4 lg:hidden text-muted ml-1 shrink-0" />
                                </Show>
                              </div>
                            </button>
                          );
                        }}
                      </For>
                    </div>
                  </div>
                )}
              </For>
              <Show
                when={startedSimple() && !props.sidebarCollapsed() && !props.searchQuery().trim()}
              >
                <button
                  type="button"
                  aria-expanded={showsAllSettings()}
                  aria-controls="settings-sidebar-menu"
                  onClick={() => setShowsAllSettings(!showsAllSettings())}
                  class="min-h-11 w-full rounded-md px-3 text-left text-sm font-medium text-blue-700 hover:bg-surface-hover focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500 dark:text-blue-300 lg:min-h-9"
                >
                  {showsAllSettings() ? shellCopy().showFewerLabel : shellCopy().showAllLabel}
                </button>
              </Show>
            </div>
          </div>
        </nav>

        <div
          data-settings-content
          class={`min-w-0 flex-1 overflow-visible lg:overflow-hidden ${props.isMobileMenuOpen() ? 'hidden lg:block' : 'block'}`}
        >
          <Show when={props.flatTabs().length > 0}>
            <div
              ref={mobileHeader}
              class="sticky top-0 z-40 flex min-h-12 items-center border-b border-border-subtle bg-surface/95 px-2 backdrop-blur-sm lg:hidden"
            >
              <button
                type="button"
                ref={mobileTrigger}
                onClick={(event) => {
                  props.setSidebarCollapsed(false);
                  props.setIsMobileMenuOpen(true);
                  // A tap opens the list without bringing up the phone keyboard.
                  if (event.detail === 0) searchInput?.focus();
                }}
                class="flex min-h-11 items-center gap-1 rounded-md px-2 py-1.5 text-sm font-medium text-blue-600 transition-colors active:bg-blue-50 dark:text-blue-400 dark:active:bg-blue-900/25"
              >
                <svg
                  class="h-5 w-5 -ml-1 shrink-0"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2.5"
                  viewBox="0 0 24 24"
                >
                  <path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" />
                </svg>
                {shellCopy().mobileBackLabel}
              </button>
              <div
                role="heading"
                aria-level="1"
                class="ml-auto truncate pr-2 text-sm font-semibold text-base-content"
              >
                <Show keyed when={props.flatTabs().find((tab) => tab.id === props.activeTab())}>
                  {(tab) => tab.label}
                </Show>
              </div>
            </div>
          </Show>

          <div
            data-settings-content-body
            ref={contentBody}
            tabindex={-1}
            on:focusin={revealFocusedControl}
            class={`min-w-0 focus:outline-hidden ${infrastructureWorkspaceActive() ? 'p-0 sm:p-4 lg:p-5' : 'py-3 sm:p-6 lg:p-8'}`}
          >
            {props.children}
          </div>
        </div>
      </Card>

      <span role="status" class="sr-only">
        {showsUnsavedBar() ? unsavedChangesBanner().title : ''}
      </span>
      <Show when={showsUnsavedBar()}>
        {/* Pinned to the foot of the scroll area: at the top of the page it was
            out of sight from any setting further down, so an edit there looked
            as if it had already been saved. */}
        <div
          data-fixed-bottom-actions=""
          class="sticky bottom-(--pulse-mobile-nav-height) z-20 border-l-4 border-amber-500 bg-amber-50 p-3 shadow-lg dark:border-amber-400 dark:bg-amber-950 sm:rounded-r-lg sm:p-4 lg:bottom-0"
        >
          <div class="flex flex-row items-center justify-between gap-3 max-[380px]:flex-col max-[380px]:items-start max-[380px]:gap-2 sm:gap-4">
            <div class="flex min-w-0 items-start gap-3">
              <svg
                class="w-5 h-5 text-amber-600 dark:text-amber-400 shrink-0 mt-0.5"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="2"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z"
                />
              </svg>
              <div>
                <p class="font-semibold text-amber-900 dark:text-amber-100">
                  {unsavedChangesBanner().title}
                </p>
                <p class="mt-0.5 hidden text-sm text-amber-700 dark:text-amber-200 sm:block">
                  {unsavedChangesBanner().description}
                </p>
              </div>
            </div>
            <div class="flex shrink-0 gap-2 sm:gap-3">
              <button
                type="button"
                class="px-5 py-2.5 text-sm font-medium bg-amber-700 text-white rounded-md hover:bg-amber-800 shadow-xs transition-colors"
                onClick={() => {
                  savingFromBar = true;
                  props.saveSettings();
                }}
              >
                {unsavedChangesBanner().saveLabel}
              </button>
              <button
                type="button"
                class="px-4 py-2.5 text-sm font-medium text-amber-700 dark:text-amber-200 hover:underline transition-colors"
                onClick={props.discardChanges}
              >
                {unsavedChangesBanner().discardLabel}
              </button>
            </div>
          </div>
        </div>
      </Show>
    </div>
  );
};
