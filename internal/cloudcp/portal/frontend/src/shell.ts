import { renderAccountUI } from './account_view';
import { subscribePortalServerClock } from './server_clock';
import type { PortalStore } from './store';
import {
  renderAuthenticatedPortalHTML,
  renderHeaderHTML,
  renderSignedOutPortalHTML,
} from './shell_view';
import type { PortalShellSection } from './types';

export interface ShellDeps {
  store: PortalStore;
  onSectionChange?: (section: PortalShellSection) => void;
}

export function installShell(deps: ShellDeps): void {
  var renderedPrincipal = '';

  function revealActiveNavLink(activeLink: HTMLElement | null) {
    if (!activeLink) return;
    var group = activeLink.closest('.portal-tab-bar') as HTMLElement | null;
    if (!group || group.scrollWidth <= group.clientWidth) return;
    if (typeof activeLink.scrollIntoView === 'function') {
      activeLink.scrollIntoView({ block: 'nearest', inline: 'center' });
    }
  }

  function syncShellSection() {
    var root = document.querySelector('.portal-shell') as HTMLElement | null;
    var activeSection = deps.store.getShellState().activeSection;
    var activeLink: HTMLElement | null = null;
    if (root) {
      root.setAttribute('data-shell-section', activeSection);
    }
    var links = document.querySelectorAll('[data-shell-action="activate-section"]');
    links.forEach(function(node) {
      var button = node as HTMLElement;
      var isActive = button.getAttribute('data-shell-section') === activeSection;
      button.classList.toggle('active', isActive);
      if (button.classList.contains('portal-tab')) {
        if (isActive) {
          button.setAttribute('aria-current', 'page');
          activeLink = button;
        } else {
          button.removeAttribute('aria-current');
        }
      }
    });
    revealActiveNavLink(activeLink);
  }

  function renderHeader() {
    var userInfo = document.getElementById('portal-user-info');
    if (!userInfo) return;
    var portalBootstrap = deps.store.getBootstrap();
    userInfo.innerHTML = renderHeaderHTML({
      bootstrap: portalBootstrap,
      billingState: deps.store.getBillingState(),
      loginState: deps.store.getLoginState(),
      signupPath: portalBootstrap.signup_path,
      accountAPIBasePath: portalBootstrap.account_api_base_path,
    });
  }

  function renderPortalApp() {
    renderHeader();
    var root = document.getElementById('portal-app-root');
    if (!root) return;
    var portalBootstrap = deps.store.getBootstrap();
    var principal = portalBootstrap.authenticated ? portalBootstrap.email.trim().toLowerCase() : '';
    var drafts: Record<string, string> = {};
    var active = document.activeElement as HTMLInputElement | HTMLSelectElement | null;
    var retainedFocus = principal && principal === renderedPrincipal && active && root.contains(active) && /^(ws-name-|invite-|workspace-management-close-)/.test(active.id) ? active : null;
    var focusID = retainedFocus?.id || '';
    var selection = retainedFocus instanceof HTMLInputElement && retainedFocus.type === 'text'
      ? [retainedFocus.selectionStart, retainedFocus.selectionEnd] : null;
    if (principal && principal === renderedPrincipal) {
      // Only account form drafts, never passwords, verification codes or billing data.
      root.querySelectorAll<HTMLInputElement | HTMLSelectElement>('[id^="ws-name-"], [id^="invite-email-"], [id^="invite-role-"]').forEach(function(input) {
        drafts[input.id] = input.value;
      });
    }
    var context = {
      bootstrap: portalBootstrap,
      billingState: deps.store.getBillingState(),
      loginState: deps.store.getLoginState(),
      signupPath: portalBootstrap.signup_path,
      accountAPIBasePath: portalBootstrap.account_api_base_path,
      activeSection: deps.store.getShellState().activeSection,
    };
    root.innerHTML = portalBootstrap.authenticated
      ? renderAuthenticatedPortalHTML(context)
      : renderSignedOutPortalHTML(context);
    renderedPrincipal = principal;
    Object.keys(drafts).forEach(function(id) {
      var input = document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null;
      if (input) input.value = drafts[id];
    });
    // Bootstrap replaces the shell. Apply retained account state to the new DOM,
    // not just to the old nodes that existed before this subscriber ran.
    renderAccountUI(deps.store.getAccountState(), portalBootstrap.accounts, portalBootstrap.account_api_base_path);
    syncShellSection();
    var replacement = focusID ? document.getElementById(focusID) as HTMLInputElement | HTMLButtonElement | null : null;
    if (replacement && !replacement.disabled) {
      replacement.focus({ preventScroll: true });
      if (selection && replacement instanceof HTMLInputElement) replacement.setSelectionRange(selection[0], selection[1]);
    }
  }

  deps.store.subscribeBootstrap(function() {
    renderPortalApp();
  });

  deps.store.subscribeLogin(function() {
    renderPortalApp();
  });

  deps.store.subscribeShell(function() {
    syncShellSection();
  });

  // Re-evaluate workspace health staleness and recency ages when a live
  // control-plane response reveals browser clock skew.
  subscribePortalServerClock(function() {
    if (deps.store.getBootstrap().authenticated) {
      renderPortalApp();
    }
  });

  document.addEventListener('click', function(event) {
    var target = event.target instanceof HTMLElement ? event.target.closest('[data-shell-action="activate-section"]') as HTMLElement | null : null;
    if (!target) return;
    event.preventDefault();
    var section = (target.getAttribute('data-shell-section') || deps.store.getShellState().activeSection || 'billing') as PortalShellSection;
    deps.store.setActiveShellSection(section);
    if (deps.onSectionChange) {
      deps.onSectionChange(section);
    }
  });

  renderPortalApp();
}
