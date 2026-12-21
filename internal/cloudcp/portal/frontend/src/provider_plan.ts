import { escapeAttribute, escapeText } from './billing_view';
import { getPortalServerNow, subscribePortalServerClock } from './server_clock';
import type { PortalStore } from './store';
import type { PortalAccountSummary } from './types';

// Plan and purchase for a provider-hosted MSP platform. The control plane
// relays to the licence server; nothing here talks to Pulse or Stripe
// directly, and the plan list is whatever the licence server sells now.

export interface ProviderPlanOption {
  plan_version: string;
  billing_cycle: 'monthly' | 'annual' | string;
  unit_amount: number;
  currency: string;
  workspace_limit: number;
}

export interface ProviderPlanState {
  plan_version: string;
  plan_source: string;
  evaluation: boolean;
  license_id?: string;
  expires_at?: string;
  // Past expiry and grace: client workspaces have lost MSP features and no
  // new clients can be added until the provider buys or renews.
  lapsed?: boolean;
  workspace_limit: number;
  purchase_available: boolean;
  plans: ProviderPlanOption[];
  plans_error?: string;
  // Missing on an older server means unknown, never a confirmed full list.
  plans_complete?: boolean;
  plans_retry_after_seconds?: number;
}

export interface ProviderPlanView {
  loading: boolean;
  error: string;
  plan: ProviderPlanState | null;
  cycle: 'monthly' | 'annual';
  busy: string;
  notice: string;
  reloadReadyAt?: number;
}

export const PROVIDER_PLAN_ROOT_ID = 'provider-plan-root';

const PLAN_NAMES: Record<string, string> = {
  msp_eval: 'Free evaluation',
  msp_solo: 'Solo',
  msp_starter: 'Starter',
  msp_growth: 'Growth',
  msp_scale: 'Scale',
};

export function providerPlanName(planVersion: string): string {
  return PLAN_NAMES[planVersion] || planVersion;
}

export function formatProviderPlanPrice(option: ProviderPlanOption): string {
  var amount = Math.round(Number(option.unit_amount || 0)) / 100;
  var whole = amount % 1 === 0;
  var currency = String(option.currency || 'usd').toUpperCase();
  var symbol = currency === 'USD' ? '$' : currency + ' ';
  var formatted = symbol + (whole ? amount.toFixed(0) : amount.toFixed(2)).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  return formatted + (option.billing_cycle === 'annual' ? '/yr' : '/mo');
}

function formatDate(value: string | undefined): string {
  if (!value) return '';
  var date = new Date(value);
  if (isNaN(date.getTime())) return '';
  return date.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
}

function clientWorkspaces(count: number): string {
  return count === 1 ? '1 client workspace' : String(count) + ' client workspaces';
}

// A paid licence is signed to the paid period end plus 14 days of grace and
// re-signed as the subscription renews, so one that ends inside that window
// means the subscription has stopped renewing.
const PAID_GRACE_MS = 14 * 24 * 60 * 60 * 1000;

function paidLicenceInGrace(plan: ProviderPlanState, now: number): boolean {
  if (!plan.expires_at) return false;
  var expiresAt = new Date(plan.expires_at).getTime();
  return !isNaN(expiresAt) && expiresAt - now <= PAID_GRACE_MS;
}

// The licence has run out: the evaluation or paid period is over. The control
// plane keeps serving this portal so the provider can buy or renew here.
function planEnded(plan: ProviderPlanState, now: number): boolean {
  if (plan.lapsed) return true;
  if (!plan.expires_at) return false;
  var expiresAt = new Date(plan.expires_at).getTime();
  return !isNaN(expiresAt) && now >= expiresAt;
}

function renderCurrentPlan(plan: ProviderPlanState, canManage: boolean, busy: string, inUse: number, now: number): string {
  var expires = formatDate(plan.expires_at);
  var title = providerPlanName(plan.plan_version);
  var description: string;
  var meta: string[] = [inUse >= 0 ? String(inUse) + ' of ' + clientWorkspaces(plan.workspace_limit) + ' in use' : clientWorkspaces(plan.workspace_limit)];
  var cta = '';
  var ended = planEnded(plan, now);
  var lostFeatures = plan.lapsed
    ? ' Client workspaces keep running with core monitoring but have lost their MSP features, and no new clients can be added.'
    : '';
  if (plan.evaluation && ended) {
    description = 'Your evaluation ended' + (expires ? ' on ' + expires : '') + '.' + lostFeatures + ' Buy a plan to keep your clients monitored and to add more.';
  } else if (plan.evaluation) {
    description = expires
      ? 'Your evaluation covers ' + clientWorkspaces(plan.workspace_limit) + ' until ' + expires + '. Buy a plan to keep your clients monitored after that and to add more.'
      : 'Your evaluation covers ' + clientWorkspaces(plan.workspace_limit) + '. Buy a plan to add more.';
    if (expires) meta.push('Expires ' + expires);
  } else if (ended) {
    description = 'Your ' + title + ' plan ended' + (expires ? ' on ' + expires : '') + '.' + lostFeatures + ' Renew from Manage billing or buy a plan below.';
    if (canManage) {
      cta = '<button class="btn-secondary billing-action-button" type="button" data-provider-plan-action="manage-billing"' +
        (busy ? ' disabled' : '') + '>' + (busy === 'manage-billing' ? 'Opening…' : 'Manage billing') + '</button>';
    }
  } else {
    // The renewal date lives in Manage billing; the licence date only
    // matters, and only shows, once the subscription has stopped renewing.
    // The licence does not say whether renewal was cancelled for the period
    // end, so this copy must not promise that it renews.
    description = paidLicenceInGrace(plan, now)
      ? 'Your subscription has not renewed. Your clients keep this plan until ' + expires + '. Open Manage billing to renew or update your payment method.'
      : 'Up to ' + clientWorkspaces(plan.workspace_limit) + '. Open Manage billing to see when your subscription will renew or end.';
    if (canManage) {
      cta = '<button class="btn-secondary billing-action-button" type="button" data-provider-plan-action="manage-billing"' +
        (busy ? ' disabled' : '') + '>' + (busy === 'manage-billing' ? 'Opening…' : 'Manage billing') + '</button>';
    }
  }
  return (
    '<article class="billing-action-row" data-provider-plan-current="' + escapeAttribute(plan.plan_version) + '">' +
      '<div class="billing-action-main">' +
        '<div class="billing-action-copy">' +
          '<h3>' + escapeText(title) + '</h3>' +
          '<p>' + escapeText(description) + '</p>' +
        '</div>' +
        '<div class="billing-action-meta">' + escapeText(meta.join(' • ')) + '</div>' +
      '</div>' +
      (cta ? '<div class="billing-action-cta">' + cta + '</div>' : '') +
    '</article>'
  );
}

function renderCycleToggle(cycle: 'monthly' | 'annual', hasMonthly: boolean, hasAnnual: boolean, incomplete: boolean): string {
  if (!hasAnnual && !incomplete) return '';
  function button(value: 'monthly' | 'annual', label: string, available: boolean) {
    var active = value === cycle;
    return '<button class="' + (active ? 'btn-primary' : 'btn-secondary') + ' btn-compact" type="button" data-provider-plan-action="select-cycle" data-provider-plan-cycle="' + value + '" aria-pressed="' + (active ? 'true' : 'false') + '"' + (available ? '' : ' disabled') + '>' + label + '</button>';
  }
  return '<div class="billing-action-meta" role="group" aria-label="Billing period">' +
    button('monthly', hasMonthly ? 'Monthly' : 'Monthly (not listed)', hasMonthly) + ' ' +
    button('annual', hasAnnual ? 'Annual, 2 months free' : 'Annual (not listed)', hasAnnual) + '</div>';
}

function renderCatalogueRecovery(view: ProviderPlanView, message: string, localNow = Date.now()): string {
  var waiting = (view.reloadReadyAt || 0) > localNow;
  return '<div class="provider-plan-catalogue-notice" data-provider-plan-catalogue-warning>' +
    '<p>' + escapeText(message) + '</p>' +
    '<button class="btn-secondary btn-compact" type="button" data-provider-plan-action="reload-plans"' +
      (view.loading || view.busy || waiting ? ' disabled' : '') + '>' + (view.loading ? 'Loading plans…' : 'Reload plans') + '</button>' +
    ' <span class="billing-action-meta" data-provider-plan-reload-wait>' + (waiting ? 'Reload is available in about a minute.' : '') + '</span></div>';
}

function renderOffer(option: ProviderPlanOption, canManage: boolean, busy: string): string {
  var name = providerPlanName(option.plan_version);
  var action = canManage
    ? '<button class="btn-primary billing-action-button" type="button" data-provider-plan-action="buy" data-provider-plan-version="' + escapeAttribute(option.plan_version) + '" data-provider-plan-cycle="' + escapeAttribute(option.billing_cycle) + '"' + (busy ? ' disabled' : '') + '>' +
      (busy === 'buy:' + option.plan_version ? 'Opening checkout…' : 'Buy ' + escapeText(name)) + '</button>'
    : '';
  return (
    '<article class="billing-action-row" data-provider-plan-offer="' + escapeAttribute(option.plan_version) + '">' +
      '<div class="billing-action-main">' +
        '<div class="billing-action-copy">' +
          '<h3>' + escapeText(name) + '</h3>' +
          '<p>Up to ' + escapeText(clientWorkspaces(option.workspace_limit)) + '.</p>' +
        '</div>' +
        '<div class="billing-action-meta">' + escapeText(formatProviderPlanPrice(option)) + '</div>' +
      '</div>' +
      (action ? '<div class="billing-action-cta">' + action + '</div>' : '') +
    '</article>'
  );
}

export function renderProviderPlanHTML(view: ProviderPlanView, canManage: boolean, inUse = -1, now = getPortalServerNow()): string {
  var plan = view.plan;
  var choosing = !!plan && (plan.evaluation || planEnded(plan, now));
  var problem = view.error || (choosing && plan!.plans_error) || '';
  var incomplete = choosing && !!plan!.license_id && plan!.plans_complete !== true;
  var label = view.error ? 'Plan could not be refreshed' : problem && !plan?.purchase_available ? 'Plan offers unavailable' : incomplete
    ? (plan!.plans_complete === false ? 'Some plans or periods unavailable' : 'Full plan list not confirmed') : '';
  var parts: string[] = ['<div class="billing-section-intro"><h2>Plan' +
    (label ? '<span class="provider-plan-catalogue-label" role="' + (problem ? 'alert' : 'status') + '">' + escapeText(label) + '</span>' : '') + '</h2></div>'];
  if (view.notice) {
    parts.push('<p class="billing-action-meta" role="status">' + escapeText(view.notice) + '</p>');
  }
  if (view.loading && !view.plan) {
    parts.push('<p class="billing-action-meta">Loading your plan…</p>');
    return parts.join('');
  }
  if (view.error && !view.plan) {
    parts.push(renderCatalogueRecovery(view, view.error));
    return parts.join('');
  }
  if (!plan) return parts.join('');
  parts.push(renderCurrentPlan(plan, canManage, view.busy, inUse, now));

  var ended = planEnded(plan, now);
  if (plan.evaluation || ended) {
    if (!view.error && plan.purchase_available) {
      // After a paid plan ends, buying the same plan again is a valid choice.
      var eligible = plan.plans.filter(function(option) {
        return ended && !plan!.evaluation ? option.workspace_limit >= plan!.workspace_limit : option.workspace_limit > plan!.workspace_limit;
      });
      var hasMonthly = eligible.some(function(option) { return option.billing_cycle === 'monthly'; });
      var hasAnnual = eligible.some(function(option) { return option.billing_cycle === 'annual'; });
      var cycle: 'monthly' | 'annual' = view.cycle === 'annual' ? (hasAnnual ? 'annual' : 'monthly') : (hasMonthly ? 'monthly' : 'annual');
      var offers = eligible.filter(function(option) { return option.billing_cycle === cycle; });
      parts.push('<div class="billing-section-intro"><h3>Choose a plan</h3><p>You pay per client workspace, never per monitored system. Every client workspace is full Pulse.</p></div>');
      parts.push(renderCycleToggle(cycle, hasMonthly, hasAnnual, !!incomplete));
      parts.push(offers.map(function(option) { return renderOffer(option, canManage, view.busy); }).join(''));
      if (!canManage) {
        parts.push('<p class="billing-action-meta">Only an owner or admin of this account can buy a plan.</p>');
      }
    }
  } else if (canManage) {
    parts.push('<p class="billing-action-meta">Change plan, update your payment method or cancel renewal from Manage billing.</p>');
  }

  if (canManage && plan.license_id) {
    parts.push(
      '<p class="billing-action-meta">' + (plan.evaluation ? 'Just paid? ' : 'Changed your plan? ') +
        '<button class="btn-secondary btn-compact" type="button" data-provider-plan-action="refresh"' + (view.busy ? ' disabled' : '') + '>' +
          (view.busy === 'refresh' ? 'Checking…' : (plan.evaluation ? 'Apply my purchase now' : 'Apply it now')) +
        '</button>' +
      '</p>'
    );
  }
  // Keep the existing licence, prices and purchase/apply controls in place.
  // The compact heading flag provides the at-a-glance warning; its fuller
  // explanation and read-only reload follow the existing controls.
  if (problem || incomplete) {
    parts.push(renderCatalogueRecovery(view, problem || (plan.plans_complete === false
      ? 'Some plans or billing periods could not be loaded. You can still choose an offer shown above.'
      : 'The full plan list is not confirmed by this server. Some plans or billing periods may be missing; offers shown above remain usable.')));
  }
  return parts.join('');
}

export interface ProviderPlanAPI {
  fetchPlan(accountID: string): Promise<ProviderPlanState>;
  startCheckout(accountID: string, planVersion: string, billingCycle: string): Promise<{ url?: string }>;
  openBillingPortal(accountID: string): Promise<{ url?: string }>;
  refreshLicense(accountID: string): Promise<ProviderPlanRefreshResult>;
}

export interface ProviderPlanRefreshResult {
  status?: string;
  changed?: boolean;
  restart_scheduled?: boolean;
  plan_version?: string;
  license_id?: string;
  expires_at?: string;
}

export interface ProviderPlanDeps {
  api: ProviderPlanAPI;
  store: PortalStore;
  showToast: (message: string, isError?: boolean) => void;
  navigate?: (url: string) => void;
  locationSearch?: () => string;
  replaceSearch?: (search: string) => void;
  setTimeoutFn?: (fn: () => void, ms: number) => unknown;
}

export interface ProviderPlanController {
  load(): Promise<void>;
  render(): void;
  view(): ProviderPlanView;
}

function providerAccount(accounts: PortalAccountSummary[] | undefined): PortalAccountSummary | null {
  var list = Array.isArray(accounts) ? accounts : [];
  for (var i = 0; i < list.length; i += 1) {
    if (list[i] && list[i].can_manage) return list[i];
  }
  return list[0] || null;
}

const CHECKOUT_RETURN_PARAM = 'provider_msp_checkout';
const APPLY_POLL_MS = 5000;
const APPLY_POLL_ATTEMPTS = 12;
// Most visits to Manage billing change nothing, so a return checks twice (the
// plan-change webhook can trail the redirect) rather than polling.
const BILLING_RETURN_ATTEMPTS = 2;
// The control plane restarts to apply a changed licence; give it a moment,
// then poll the plan until it answers with the new one.
const RESTART_SETTLE_MS = 8000;
const RESTART_POLL_MS = 3000;
const RESTART_POLL_ATTEMPTS = 20;

export function installProviderPlan(deps: ProviderPlanDeps): ProviderPlanController {
  var navigate = deps.navigate || function(url: string) { window.location.assign(url); };
  var later = deps.setTimeoutFn || function(fn: () => void, ms: number) { return setTimeout(fn, ms); };
  var view: ProviderPlanView = { loading: false, error: '', plan: null, cycle: 'monthly', busy: '', notice: '' };
  var planEpoch = 0;
  var applying: ProviderPlanRefreshResult | null = null;

  function isApplied(plan: ProviderPlanState, target: ProviderPlanRefreshResult): boolean {
    return !plan.evaluation && !!target.plan_version && plan.plan_version === target.plan_version &&
      (!target.license_id || plan.license_id === target.license_id) &&
      (!target.expires_at || plan.expires_at === target.expires_at);
  }

  function sameRunningPlan(left: ProviderPlanState, right: ProviderPlanState): boolean {
    return left.evaluation === right.evaluation && left.plan_version === right.plan_version &&
      left.license_id === right.license_id && left.expires_at === right.expires_at;
  }

  function acceptRunningPlan(plan: ProviderPlanState, announce: boolean) {
    applying = null;
    planEpoch += 1; // Ignore requests started before this confirmed plan was served.
    view.plan = plan;
    view.error = '';
    if (announce) view.notice = 'Your ' + providerPlanName(plan.plan_version) + ' plan is active.';
    render();
  }

  function finishApplying(plan: ProviderPlanState) {
    acceptRunningPlan(plan, true);
  }

  function account(): PortalAccountSummary | null {
    var bootstrap = deps.store.getBootstrap();
    if (bootstrap.provider_hosted_mode !== true || !bootstrap.authenticated) return null;
    return providerAccount(bootstrap.accounts);
  }

  function render() {
    var root = document.getElementById(PROVIDER_PLAN_ROOT_ID);
    var current = account();
    if (!root || !current) return;
    var workspaces = Array.isArray(current.workspaces) ? current.workspaces : [];
    root.innerHTML = renderProviderPlanHTML(view, current.can_manage === true, workspaces.length);
  }

  function setReloadWindow(seconds: number) {
    var delay = Number.isFinite(seconds) ? Math.min(60, Math.max(0, Math.ceil(seconds))) : 0;
    var readyAt = Date.now() + delay * 1000;
    view.reloadReadyAt = readyAt;
    if (!delay) return;
    later(function() {
      if (view.reloadReadyAt !== readyAt) return;
      // Enable only the existing control. Do not replace the panel (or a
      // focused Buy button), and never fetch when this timer expires.
      var root = document.getElementById(PROVIDER_PLAN_ROOT_ID);
      var button = root?.querySelector<HTMLButtonElement>('[data-provider-plan-action="reload-plans"]');
      if (button) button.disabled = view.loading || !!view.busy;
      var hint = root?.querySelector('[data-provider-plan-reload-wait]');
      if (hint) hint.textContent = '';
    }, delay * 1000);
  }

  async function load() {
    var current = account();
    if (!current || view.loading) return;
    var epoch = planEpoch;
    view.loading = true;
    render();
    try {
      var plan = await deps.api.fetchPlan(current.id);
      if (epoch !== planEpoch) return;
      if (applying) {
        if (isApplied(plan, applying)) finishApplying(plan);
        return;
      }
      view.plan = plan;
      view.error = '';
      setReloadWindow(plan.plans_retry_after_seconds || 0);
    } catch (error) {
      if (epoch === planEpoch) {
        view.error = error instanceof Error && error.message ? error.message : 'Your plan could not be loaded.';
        setReloadWindow(60);
      }
    } finally {
      view.loading = false;
      render();
    }
  }

  function waitForAppliedPlan(target: ProviderPlanRefreshResult, attempt: number) {
    if (applying !== target) return;
    var current = account();
    if (!current) return;
    deps.api.fetchPlan(current.id).then(function(plan) {
      if (applying !== target) return;
      if (isApplied(plan, target)) {
        finishApplying(plan);
        return;
      }
      throw new Error('plan not applied yet');
    }).catch(function() {
      if (applying !== target) return;
      if (attempt + 1 >= RESTART_POLL_ATTEMPTS) {
        applying = null;
        planEpoch += 1;
        view.notice = 'The updated plan could not be confirmed yet. Open this page again or use the apply button.';
        render();
        return;
      }
      later(function() { waitForAppliedPlan(target, attempt + 1); }, RESTART_POLL_MS);
    });
  }

  function applyRestart(target: ProviderPlanRefreshResult) {
    applying = target;
    planEpoch += 1;
    view.notice = 'Your plan is being applied. This takes a few seconds.';
    render();
    later(function() { waitForAppliedPlan(target, 0); }, RESTART_SETTLE_MS);
  }

  async function refresh(manual: boolean, confirmCurrent = false, billingReturn = false): Promise<boolean> {
    var current = account();
    if (!current) return false;
    view.busy = 'refresh';
    render();
    try {
      var result = await deps.api.refreshLicense(current.id);
      if (result.restart_scheduled) {
        applyRestart(result);
        return true;
      }
      // The background refresher may have restarted the platform before the
      // browser returns from checkout. Confirm the running paid plan rather
      // than waiting for another restart that will never be scheduled.
      if (confirmCurrent && result.status === 'active' && result.plan_version) {
        var plan = await deps.api.fetchPlan(current.id);
        if (isApplied(plan, result)) {
          // A visit to Manage billing is not itself a change. If the
          // background refresher applied a new licence before this check,
          // replace the older panel; otherwise keep the visit silent.
          if (billingReturn) {
            if (!view.plan) {
              acceptRunningPlan(plan, false);
              // Without an earlier view there is no evidence of a change;
              // keep the second check for a webhook trailing the redirect.
              return false;
            }
            if (sameRunningPlan(view.plan, plan)) return false;
          }
          finishApplying(plan);
          return true;
        }
      }
      if (manual) {
        deps.showToast(result.status === 'active'
          ? 'The updated plan could not be confirmed yet. Try again shortly.'
          : 'No updated plan could be confirmed. If you just paid, it can take a minute after checkout.');
      }
      return false;
    } catch (error) {
      if (manual) deps.showToast(error instanceof Error ? error.message : 'Refresh failed.', true);
      return false;
    } finally {
      view.busy = '';
      render();
    }
  }

  function pollAfterCheckout(attempt: number) {
    void refresh(false, true).then(function(applied) {
      if (applied) return;
      if (attempt + 1 >= APPLY_POLL_ATTEMPTS) {
        view.notice = 'A paid plan could not be confirmed yet. If you completed checkout, wait a minute and use Apply my purchase now.';
        render();
        return;
      }
      later(function() { pollAfterCheckout(attempt + 1); }, APPLY_POLL_MS);
    });
  }

  function checkAfterBillingReturn(attempt: number) {
    void refresh(false, true, true).then(function(applied) {
      if (applied || attempt + 1 >= BILLING_RETURN_ATTEMPTS) return;
      later(function() { checkAfterBillingReturn(attempt + 1); }, APPLY_POLL_MS);
    });
  }

  document.addEventListener('click', function(event) {
    var target = event.target instanceof HTMLElement ? event.target.closest('[data-provider-plan-action]') as HTMLElement | null : null;
    if (!target) return;
    var current = account();
    if (!current) return;
    event.preventDefault();
    var action = target.getAttribute('data-provider-plan-action') || '';
    switch (action) {
      case 'reload-plans':
        if (view.busy || Date.now() < (view.reloadReadyAt || 0)) return;
        void load();
        return;
      case 'select-cycle':
        view.cycle = target.getAttribute('data-provider-plan-cycle') === 'annual' ? 'annual' : 'monthly';
        render();
        return;
      case 'buy': {
        var planVersion = target.getAttribute('data-provider-plan-version') || '';
        var cycle = target.getAttribute('data-provider-plan-cycle') || 'monthly';
        view.busy = 'buy:' + planVersion;
        render();
        deps.api.startCheckout(current.id, planVersion, cycle).then(function(response) {
          if (response && response.url) {
            navigate(response.url);
            return;
          }
          throw new Error('Checkout is unavailable right now.');
        }).catch(function(error) {
          view.busy = '';
          render();
          deps.showToast(error instanceof Error ? error.message : 'Checkout is unavailable right now.', true);
        });
        return;
      }
      case 'manage-billing':
        view.busy = 'manage-billing';
        render();
        deps.api.openBillingPortal(current.id).then(function(response) {
          if (response && response.url) {
            navigate(response.url);
            return;
          }
          throw new Error('Billing is unavailable right now.');
        }).catch(function(error) {
          view.busy = '';
          render();
          deps.showToast(error instanceof Error ? error.message : 'Billing is unavailable right now.', true);
        });
        return;
      case 'refresh':
        void refresh(true, true);
        return;
    }
  });

  // The shell re-renders on bootstrap changes; put the panel back.
  deps.store.subscribeBootstrap(function() {
    render();
  });

  // Re-evaluate expiry and grace copy when server-clock calibration updates.
  subscribePortalServerClock(function() {
    if (view.plan) render();
  });

  var search = deps.locationSearch ? deps.locationSearch() : window.location.search;
  var params = new URLSearchParams(search || '');
  var returned = params.get(CHECKOUT_RETURN_PARAM);
  if (returned && account()) {
    params.delete(CHECKOUT_RETURN_PARAM);
    var remaining = params.toString();
    if (deps.replaceSearch) {
      deps.replaceSearch(remaining ? '?' + remaining : '');
    } else if (window.history && typeof window.history.replaceState === 'function') {
      window.history.replaceState(null, '', window.location.pathname + (remaining ? '?' + remaining : '') + window.location.hash);
    }
    deps.store.setActiveShellSection('billing');
    if (returned === 'complete') {
      view.notice = 'Checking for your paid plan…';
      pollAfterCheckout(0);
    } else if (returned === 'billing') {
      checkAfterBillingReturn(0);
    } else if (returned === 'cancelled') {
      view.notice = 'Checkout was not completed here. Check your current plan below.';
    }
  }

  return {
    load: load,
    render: render,
    view: function() { return view; },
  };
}
