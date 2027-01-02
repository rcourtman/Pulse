import type {
  PortalAccessJob,
  PortalAccountState,
  PortalAccountSummary,
  PortalAccountUIEntry,
  PortalAccessMember,
  PortalWorkspaceSummary,
} from './types';
import { normalizePortalRole, portalRoleCapabilityCopy, portalRoleLabel } from './account_roles';
import {
  isWorkspaceSuspended,
  workspaceActiveAlertLabel,
  workspaceActiveAlertState,
  workspaceActiveAlertsUpdatedLabel,
  workspaceGuidanceCopy,
  workspaceHealthCheckAge,
  workspaceHealthLabel,
  workspaceHealthState,
  workspaceIdentityCopy,
  workspaceLastAgentAge,
  workspaceOutputsTargetPath,
  workspaceSetupGuide,
  workspaceSetupLabel,
  workspaceSetupSteps,
  workspaceStatusCopy,
  workspaceStateLabel,
} from './workspace_presentation';

type FormValueElement = HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement;

export function getElement<T extends HTMLElement = HTMLElement>(id: string): T | null {
  return document.getElementById(id) as T | null;
}

export function asHTMLElement(target: EventTarget | null): HTMLElement | null {
  return target instanceof HTMLElement ? target : null;
}

export function focusElement(id: string): void {
  var input = getElement<FormValueElement>(id);
  if (input) input.focus();
}

function workspaceActionLabel(workspace: PortalWorkspaceSummary, clientLanguage = false): string {
  var entity = clientLanguage ? 'client' : 'workspace';
  if (workspace.state === 'active') return 'Pause ' + entity;
  if (workspace.state === 'suspended' || workspace.state === 'failed') return 'Delete ' + entity;
  return 'Review current state';
}

function renderWorkspaceRecovery(account: PortalAccountSummary, entry: PortalAccountUIEntry, accountAPIBasePath: string): void {
  var request = entry.manageWorkspace;
  var banner = getElement<HTMLElement>('workspace-recovery-' + account.id);
  var title = getElement<HTMLElement>('workspace-recovery-title-' + account.id);
  var message = getElement<HTMLElement>('workspace-recovery-message-' + account.id);
  var refresh = getElement<HTMLButtonElement>('workspace-recovery-refresh-' + account.id);
  if (banner && title && message && refresh) {
    banner.hidden = !request.recoveryRequired && !request.notice;
    banner.classList.toggle('workspace-recovery-unconfirmed', !!request.recoveryRequired);
    title.textContent = request.recoveryRequired
      ? (request.outcome === 'accepted' ? 'Request accepted; current state not confirmed' : request.outcome === 'rejected' ? 'Change rejected; current state not confirmed' : 'Change result not confirmed') + ' — ' + request.workspaceName
      : 'Current state refreshed';
    message.textContent = request.recoveryRequired
      ? request.error + ' Last loaded facts may be out of date. Refresh checks the current state without repeating the change.'
      : request.notice || '';
    refresh.hidden = !request.recoveryRequired;
    refresh.disabled = !!request.refreshing;
    refresh.textContent = request.refreshing ? 'Refreshing…' : 'Refresh current state';
    banner.setAttribute('aria-busy', String(!!request.refreshing));
  }
  // Keep existing controls/facts discoverable, but do not act on stale state.
  if (request.pending || request.recoveryRequired) {
    var target = accountAPIBasePath + '/' + encodeURIComponent(account.id) + '/tenants/' + encodeURIComponent(request.workspaceID || '') + '/handoff';
    document.querySelectorAll<HTMLFormElement>('form[action]').forEach(function(form) {
      if ((form.getAttribute('action') || '').split('?')[0] === target) {
        form.querySelectorAll<HTMLButtonElement>('button').forEach(function(button) { button.disabled = true; });
      }
    });
  }
}

function workspaceCreatedLabel(workspace: PortalWorkspaceSummary): string {
  if (!workspace.created_at) return 'Unknown';
  var date = new Date(workspace.created_at);
  if (Number.isNaN(date.getTime())) return 'Unknown';
  return date.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
}

function hasKnownCount(value: unknown): boolean {
  return typeof value === 'number' && Number.isFinite(value);
}

function setupCountLabel(value: unknown, singular: string, plural: string): string {
  if (!hasKnownCount(value)) return 'Unknown';
  var count = Number(value);
  return String(count) + ' ' + (count === 1 ? singular : plural);
}

function workspaceMeta(workspace: PortalWorkspaceSummary): string {
  var parts = [workspaceStateLabel(workspace)];
  if (workspace.state !== 'suspended') parts.push(workspaceHealthState(workspace));
  if (workspace.created_at) {
    var date = new Date(workspace.created_at);
    if (!Number.isNaN(date.getTime())) {
      parts.push('Created ' + date.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' }));
    }
  }
  return parts.join(' · ');
}

function setChecklistStatus(element: HTMLElement | null, tone: string, label: string): void {
  if (!element) return;
  element.textContent = label;
  element.className = 'workspace-setup-status workspace-setup-status-' + tone;
}

function findWorkspace(account: PortalAccountSummary, workspaceID: string): PortalWorkspaceSummary | null {
  for (var i = 0; i < account.workspaces.length; i += 1) {
    if (account.workspaces[i].id === workspaceID) return account.workspaces[i];
  }
  return null;
}

const WORKSPACE_INSTALL_TARGET_PATH = '/settings/infrastructure?add=linux-host';
const WORKSPACE_ALERTS_OVERVIEW_TARGET_PATH = '/alerts';
const WORKSPACE_ALERTS_NOTIFICATIONS_TARGET_PATH = '/alerts/notifications';
const WORKSPACE_REPORTING_TARGET_PATH = '/settings/support/reporting';

function workspaceHandoffActionPath(accountAPIBasePath: string, accountID: string, workspaceID: string, targetPath = ''): string {
  var path = accountAPIBasePath + '/' + encodeURIComponent(accountID) + '/tenants/' + encodeURIComponent(workspaceID) + '/handoff';
  if (!targetPath) return path;
  return path + '?target_path=' + encodeURIComponent(targetPath);
}

function setWorkspaceHandoffForm(
  form: HTMLFormElement | null,
  button: HTMLButtonElement | null,
  accountAPIBasePath: string,
  accountID: string,
  workspace: PortalWorkspaceSummary,
  targetPath = '',
  pending = false
): void {
  if (!form || !button) return;
  var canOpen = workspace.state === 'active' && !isWorkspaceSuspended(workspace) && !!accountAPIBasePath;
  if (canOpen) {
    form.action = workspaceHandoffActionPath(accountAPIBasePath, accountID, workspace.id, targetPath);
  } else {
    form.removeAttribute('action');
  }
  button.disabled = pending || !canOpen;
}

export function renderWorkspaceManagement(account: PortalAccountSummary, entry: PortalAccountUIEntry, accountAPIBasePath = ''): void {
  var panel = getElement<HTMLElement>('workspace-management-' + account.id);
  var shell = getElement<HTMLElement>('workspace-operations-shell-' + account.id);
  var detail = getElement<HTMLElement>('workspace-operations-detail-' + account.id);
  if (!panel) return;
  var empty = getElement<HTMLElement>('workspace-management-empty-' + account.id);
  var content = getElement<HTMLElement>('workspace-management-content-' + account.id);
  var title = getElement<HTMLElement>('workspace-management-title-' + account.id);
  var meta = getElement<HTMLElement>('workspace-management-meta-' + account.id);
  var summary = getElement<HTMLElement>('workspace-management-summary-' + account.id);
  var health = getElement<HTMLElement>('workspace-management-health-' + account.id);
  var activeAlertsFact = getElement<HTMLElement>('workspace-management-active-alerts-fact-' + account.id);
  var activeAlerts = getElement<HTMLElement>('workspace-management-active-alerts-' + account.id);
  var setup = getElement<HTMLElement>('workspace-management-setup-' + account.id);
  var agents = getElement<HTMLElement>('workspace-management-agents-' + account.id);
  var alerts = getElement<HTMLElement>('workspace-management-alerts-' + account.id);
  var reports = getElement<HTMLElement>('workspace-management-reports-' + account.id);
  var created = getElement<HTMLElement>('workspace-management-created-' + account.id);
  var guidance = getElement<HTMLElement>('workspace-management-guidance-' + account.id);
  var identity = getElement<HTMLElement>('workspace-management-identity-' + account.id);
  var guideTitle = getElement<HTMLElement>('workspace-management-guide-title-' + account.id);
  var guideDescription = getElement<HTMLElement>('workspace-management-guide-description-' + account.id);
  var guideDiagnostics = getElement<HTMLElement>('workspace-management-guide-diagnostics-' + account.id);
  var guidePrimaryForm = getElement<HTMLFormElement>('workspace-management-primary-form-' + account.id);
  var guidePrimaryButton = getElement<HTMLButtonElement>('workspace-management-primary-' + account.id);
  var checkCreated = getElement<HTMLElement>('workspace-management-check-created-' + account.id);
  var checkInstall = getElement<HTMLElement>('workspace-management-check-install-' + account.id);
  var checkAlerts = getElement<HTMLElement>('workspace-management-check-alerts-' + account.id);
  var checkReports = getElement<HTMLElement>('workspace-management-check-reports-' + account.id);
  var checkAccess = getElement<HTMLElement>('workspace-management-check-access-' + account.id);
  var actionButton = getElement<HTMLButtonElement>('workspace-management-action-' + account.id);
  var closeButton = getElement<HTMLButtonElement>('workspace-management-close-' + account.id);
  var openForm = getElement<HTMLFormElement>('workspace-management-open-form-' + account.id);
  var openButton = getElement<HTMLButtonElement>('workspace-management-open-' + account.id);
  var installForm = getElement<HTMLFormElement>('workspace-management-install-form-' + account.id);
  var installButton = getElement<HTMLButtonElement>('workspace-management-install-' + account.id);
  var alertsForm = getElement<HTMLFormElement>('workspace-management-alerts-form-' + account.id);
  var alertsButton = getElement<HTMLButtonElement>('workspace-management-alerts-btn-' + account.id);
  var reportingForm = getElement<HTMLFormElement>('workspace-management-reporting-form-' + account.id);
  var reportingButton = getElement<HTMLButtonElement>('workspace-management-reporting-' + account.id);
  if (!empty || !content || !title || !meta || !summary || !health || !setup || !created || !guidance || !actionButton || !closeButton) return;

  var workspace = entry.selectedWorkspaceID ? findWorkspace(account, entry.selectedWorkspaceID) : null;
  var hasSelection = !!workspace;
  var showDetail = hasSelection || entry.addWorkspaceOpen;
  var rows = document.querySelectorAll<HTMLElement>('[data-workspace-row]');
  for (var i = 0; i < rows.length; i += 1) {
    rows[i].classList.toggle('selected', !!workspace && rows[i].getAttribute('data-workspace-row') === workspace.id);
  }
  if (shell) {
    shell.classList.toggle('workspace-operations-shell-selected', hasSelection);
    shell.classList.toggle('workspace-operations-shell-idle', !showDetail);
    shell.classList.toggle('workspace-operations-shell-form-open', entry.addWorkspaceOpen);
  }
  if (detail) {
    detail.classList.toggle('workspace-operations-detail-selected', hasSelection);
    detail.classList.toggle('workspace-operations-detail-idle', !showDetail);
    detail.hidden = !showDetail;
  }
  panel.classList.toggle('workspace-management-panel-selected', hasSelection);
  panel.classList.toggle('workspace-management-panel-idle', !hasSelection);
  panel.classList.toggle('visible', showDetail);
  panel.hidden = !showDetail;
  empty.hidden = hasSelection || !showDetail;
  content.hidden = !hasSelection;

  if (!workspace) {
    actionButton.disabled = false;
    actionButton.removeAttribute('data-workspace-id');
    actionButton.removeAttribute('data-workspace-name');
    actionButton.removeAttribute('data-workspace-action');
    openForm?.removeAttribute('action');
    installForm?.removeAttribute('action');
    alertsForm?.removeAttribute('action');
    reportingForm?.removeAttribute('action');
    guidePrimaryForm?.removeAttribute('action');
    if (openButton) openButton.disabled = true;
    if (installButton) installButton.disabled = true;
    if (alertsButton) alertsButton.disabled = true;
    if (reportingButton) reportingButton.disabled = true;
    if (guidePrimaryButton) guidePrimaryButton.disabled = true;
    return;
  }

  var healthStatus = workspaceHealthState(workspace);
  var checkAge = workspaceHealthCheckAge(workspace);
  var lastAgentAge = workspaceLastAgentAge(workspace);
  var activeAlertState = workspaceActiveAlertState(workspace);
  var activeAlertLabel = workspaceActiveAlertLabel(workspace);
  title.textContent = workspace.display_name;
  meta.textContent = (entry.manageWorkspace.recoveryRequired ? 'Last loaded: ' : '') + workspaceMeta(workspace);
  summary.textContent = workspaceStatusCopy(workspace);
  health.textContent = healthStatus === 'paused' ? workspaceHealthLabel(workspace) : healthStatus === 'stale'
    ? workspaceHealthLabel(workspace) + (checkAge ? ' ago' : '')
    : checkAge
      ? workspaceHealthLabel(workspace) + ' · ' + checkAge + ' ago'
      : workspaceHealthLabel(workspace);
  if (activeAlerts) {
    if (activeAlertState === 'unknown') {
      activeAlerts.textContent = activeAlertLabel;
    } else {
      var alertsUpdated = workspaceActiveAlertsUpdatedLabel(workspace);
      activeAlerts.textContent = alertsUpdated && alertsUpdated !== 'no alert data yet'
        ? activeAlertLabel + ' · ' + alertsUpdated
        : activeAlertLabel;
    }
  }
  if (activeAlertsFact) {
    activeAlertsFact.className = 'workspace-management-fact workspace-management-fact-alert-' + activeAlertState;
  }
  setup.textContent = workspaceSetupLabel(workspace);
  if (agents) {
    var agentBase = setupCountLabel(workspace.agent_count, 'agent', 'agents');
    agents.textContent = lastAgentAge ? agentBase + ' · ' + lastAgentAge + ' ago' : agentBase;
  }
  if (alerts) alerts.textContent = setupCountLabel(workspace.alert_route_count, 'route', 'routes');
  if (reports) reports.textContent = setupCountLabel(workspace.report_schedule_count, 'schedule', 'schedules');
  created.textContent = workspaceCreatedLabel(workspace);
  guidance.textContent = workspaceGuidanceCopy(workspace);
  if (identity) identity.textContent = workspaceIdentityCopy(workspace);
  var guide = workspaceSetupGuide(workspace);
  if (guideTitle) guideTitle.textContent = guide.title;
  if (guideDescription) guideDescription.textContent = guide.description;
  if (guideDiagnostics) {
    guideDiagnostics.textContent = '';
    for (var d = 0; d < guide.diagnostics.length; d += 1) {
      var item = document.createElement('li');
      item.textContent = guide.diagnostics[d];
      guideDiagnostics.appendChild(item);
    }
  }
  var primaryTargetPath = '';
  if (guide.primaryAction === 'install') {
    primaryTargetPath = WORKSPACE_INSTALL_TARGET_PATH;
  } else if (guide.primaryAction === 'outputs') {
    primaryTargetPath = workspaceOutputsTargetPath(workspace);
  }
  if (guidePrimaryButton) guidePrimaryButton.textContent = guide.primaryLabel;
  setWorkspaceHandoffForm(guidePrimaryForm, guidePrimaryButton, accountAPIBasePath, account.id, workspace, primaryTargetPath, entry.manageWorkspace.pending || !!entry.manageWorkspace.recoveryRequired);
  var steps = workspaceSetupSteps(workspace);
  var stepByID = {
    workspace: checkCreated,
    agent: checkInstall,
    alerts: checkAlerts,
    reports: checkReports,
    access: checkAccess,
  };
  for (var s = 0; s < steps.length; s += 1) {
    setChecklistStatus(stepByID[steps[s].id], steps[s].tone, steps[s].label);
  }
  actionButton.textContent = workspaceActionLabel(workspace, account.kind === 'msp');
  var canAct = account.can_manage && (workspace.state === 'active' || workspace.state === 'suspended' || workspace.state === 'failed');
  var blocked = entry.manageWorkspace.pending || !!entry.manageWorkspace.recoveryRequired;
  actionButton.disabled = blocked || !canAct;
  actionButton.setAttribute('data-workspace-id', workspace.id);
  actionButton.setAttribute('data-workspace-name', workspace.display_name);
  if (canAct) actionButton.setAttribute('data-workspace-action', workspace.state === 'active' ? 'suspend' : 'delete');
  else actionButton.removeAttribute('data-workspace-action');
  var resumeButton = getElement<HTMLButtonElement>('workspace-management-resume-' + account.id);
  if (resumeButton) {
    resumeButton.hidden = !account.can_manage || workspace.state !== 'suspended';
    resumeButton.disabled = blocked;
    resumeButton.setAttribute('data-workspace-id', workspace.id);
    resumeButton.setAttribute('data-workspace-name', workspace.display_name);
  }
  closeButton.disabled = false;
  setWorkspaceHandoffForm(openForm, openButton, accountAPIBasePath, account.id, workspace, '', blocked);
  setWorkspaceHandoffForm(installForm, installButton, accountAPIBasePath, account.id, workspace, WORKSPACE_INSTALL_TARGET_PATH, blocked);
  var hasActiveAlerts = activeAlertState === 'critical' || activeAlertState === 'warning';
  var needsAlertRoutes = hasKnownCount(workspace.alert_route_count) && Number(workspace.alert_route_count) <= 0;
  var alertsTargetPath = !hasActiveAlerts && needsAlertRoutes
    ? WORKSPACE_ALERTS_NOTIFICATIONS_TARGET_PATH
    : WORKSPACE_ALERTS_OVERVIEW_TARGET_PATH;
  if (alertsButton) {
    alertsButton.textContent = !hasActiveAlerts && needsAlertRoutes ? 'Set up alerts' : 'Open alerts';
  }
  setWorkspaceHandoffForm(alertsForm, alertsButton, accountAPIBasePath, account.id, workspace, alertsTargetPath, blocked);
  setWorkspaceHandoffForm(reportingForm, reportingButton, accountAPIBasePath, account.id, workspace, WORKSPACE_REPORTING_TARGET_PATH, blocked);
}

function setContainerMessage(container: HTMLElement, title: string, msg: string, isError: boolean): void {
  container.textContent = '';
  container.classList.add('state-only');
  var message = document.createElement('div');
  message.className = 'access-list-message' + (isError ? ' error' : '');
  var heading = document.createElement('strong');
  heading.className = 'access-list-message-title';
  heading.textContent = title;
  var copy = document.createElement('span');
  copy.className = 'access-list-message-copy';
  copy.textContent = msg;
  message.appendChild(heading);
  message.appendChild(copy);
  container.appendChild(message);
}

function countMembersByRole(members: PortalAccessMember[], role: string): number {
  var count = 0;
  for (var i = 0; i < members.length; i += 1) {
    if ((members[i].state || 'active') !== 'active') continue;
    if (normalizePortalRole(members[i].role) === role) count += 1;
  }
  return count;
}

function countPendingMembers(members: PortalAccessMember[]): number {
  var count = 0;
  for (var i = 0; i < members.length; i += 1) {
    if ((members[i].state || 'active') === 'pending') count += 1;
  }
  return count;
}

function renderAccessStatsSummary(summary: string, isError: boolean): string {
  return '<div class="access-stat-summary' + (isError ? ' access-stat-summary-error' : '') + '">' + summary + '</div>';
}

function accessJobTitle(job: PortalAccessJob): string {
  switch (job) {
    case 'invite':
      return 'Invite people';
    case 'change_role':
      return 'Change roles';
    case 'remove':
      return 'Remove access';
    default:
      return '';
  }
}

function accessJobCopy(job: PortalAccessJob, clientLanguage = false): string {
  switch (job) {
    case 'invite':
      return clientLanguage
        ? 'Add one of your staff with the minimum role they need. Everyone here can see every client.'
        : 'Add one person with the minimum role they need on this account.';
    case 'change_role':
      return 'Use the roster to change one person at a time and keep each person on the smallest role they need.';
    case 'remove':
      return 'Use removal only when this person should no longer be on this hosted account.';
    default:
      return '';
  }
}

function renderAccessStats(accountID: string, entry: PortalAccountUIEntry, canManage: boolean): void {
  var stats = getElement<HTMLElement>('access-stats-' + accountID);
  if (!stats) return;
  if (!entry.accessVisible) {
    stats.innerHTML = '';
    return;
  }
  if (entry.accessQuery.status === 'loading') {
    stats.innerHTML = renderAccessStatsSummary('Access • ' + (canManage ? 'Manage access' : 'View roster') + ' • Loading roster', false);
    return;
  }
  if (entry.accessQuery.status === 'error') {
    stats.innerHTML = renderAccessStatsSummary('Access • ' + (canManage ? 'Manage access' : 'View roster') + ' • Load failed', true);
    return;
  }

  var members = entry.accessQuery.data;
  stats.innerHTML = renderAccessStatsSummary(
    'Members ' + String(members.length - countPendingMembers(members)) + ' • ' +
      'Pending ' + String(countPendingMembers(members)) + ' • ' +
      'Owners ' + String(countMembersByRole(members, 'owner')) + ' • ' +
      'Admins ' + String(countMembersByRole(members, 'admin')) + ' • ' +
      'Operators ' + String(countMembersByRole(members, 'tech') + countMembersByRole(members, 'read_only')),
    false
  );
}

function createAccessControlCell(className: string): HTMLDivElement {
  var cell = document.createElement('div');
  cell.className = 'access-control-cell ' + className;
  return cell;
}

function renderAccessRoleControl(accountID: string, member: PortalAccessMember, isOwner: boolean, canManage: boolean, activeJob: PortalAccessJob): HTMLElement {
  var currentRole = normalizePortalRole(member.role);
  var subjectID = member.subject_id || member.user_id || '';
  var group = createAccessControlCell('access-control-cell-role');
  group.setAttribute('data-label', 'Role');
  if (!canManage || activeJob !== 'change_role') {
    var badge = document.createElement('span');
    badge.className = 'access-role-badge';
    badge.textContent = portalRoleLabel(currentRole);
    group.appendChild(badge);
    return group;
  }
  if (currentRole === 'owner' && !isOwner) {
    var locked = document.createElement('span');
    locked.className = 'access-role-badge';
    locked.textContent = portalRoleLabel(currentRole);
    group.appendChild(locked);
    return group;
  }

  var sel = document.createElement('select');
  sel.className = 'access-role-select';
  sel.setAttribute('aria-label', 'Role for ' + member.email);
  var roles = isOwner ? ['owner', 'admin', 'tech', 'read_only'] : ['admin', 'tech', 'read_only'];
  for (var j = 0; j < roles.length; j += 1) {
    var opt = document.createElement('option');
    opt.value = roles[j];
    opt.textContent = portalRoleLabel(roles[j]);
    if (currentRole === roles[j]) opt.selected = true;
    sel.appendChild(opt);
  }
  sel.setAttribute('data-action', 'change-role');
  sel.setAttribute('data-account-id', accountID);
  sel.setAttribute('data-user-id', subjectID);
  group.appendChild(sel);
  return group;
}

function renderAccessMemberAction(accountID: string, member: PortalAccessMember, isOwner: boolean, canManage: boolean, activeJob: PortalAccessJob): HTMLElement | null {
  var subjectID = member.subject_id || member.user_id || '';
  if (!canManage || activeJob !== 'remove') {
    return null;
  }
  var group = createAccessControlCell('access-control-cell-access');
  group.setAttribute('data-label', 'Remove');
  if (normalizePortalRole(member.role) === 'owner' && !isOwner) {
    var lockedText = document.createElement('span');
    lockedText.className = 'access-control-locked';
    lockedText.textContent = 'Locked';
    group.appendChild(lockedText);
    return group;
  }

  var btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'btn-remove';
  btn.textContent = 'Remove access';
  btn.setAttribute('aria-label', 'Remove access for ' + member.email);
  btn.setAttribute('data-action', 'remove-member');
  btn.setAttribute('data-account-id', accountID);
  btn.setAttribute('data-user-id', subjectID);
  btn.setAttribute('data-member-email', member.email);
  group.appendChild(btn);
  return group;
}

function renderAccessMemberRow(accountID: string, member: PortalAccessMember, isOwner: boolean, canManage: boolean, activeJob: PortalAccessJob, clientLanguage: boolean, hasBilling: boolean): HTMLElement {
  var showActionColumn = canManage && activeJob === 'remove';
  var row = document.createElement('div');
  row.className = 'access-member-row' + (showActionColumn ? '' : ' access-member-row-readonly');

  var identity = document.createElement('div');
  identity.className = 'access-member-identity';

  var topline = document.createElement('div');
  topline.className = 'access-member-topline';

  var email = document.createElement('div');
  email.className = 'access-member-email';
  email.textContent = member.email;
  topline.appendChild(email);

  var roleBadge = document.createElement('span');
  roleBadge.className = 'access-inline-role-badge';
  roleBadge.textContent = portalRoleLabel(member.role);
  topline.appendChild(roleBadge);

  if ((member.state || 'active') === 'pending') {
    var pendingBadge = document.createElement('span');
    pendingBadge.className = 'badge badge-checking access-pending-badge';
    pendingBadge.textContent = 'Pending';
    topline.appendChild(pendingBadge);
  }

  identity.appendChild(topline);

  var caption = document.createElement('div');
  caption.className = 'access-member-caption';
  caption.textContent = (member.state || 'active') === 'pending'
    ? 'Invitation pending acceptance.'
    : portalRoleCapabilityCopy(member.role, clientLanguage, hasBilling);
  identity.appendChild(caption);

  row.appendChild(identity);
  row.appendChild(renderAccessRoleControl(accountID, member, isOwner, canManage, activeJob));
  var actionCell = renderAccessMemberAction(accountID, member, isOwner, canManage, activeJob);
  if (actionCell) {
    row.appendChild(actionCell);
  }
  return row;
}

function renderAccessRosterHead(container: HTMLElement, activeJob: PortalAccessJob, canManage: boolean): void {
  var showActionColumn = canManage && activeJob === 'remove';
  var head = document.createElement('div');
  head.className = 'access-roster-head' + (showActionColumn ? '' : ' access-roster-head-readonly');
  head.innerHTML = showActionColumn
    ? (
      '<span>Operator</span>' +
      '<span>Role</span>' +
      '<span>Remove</span>'
    )
    : (
      '<span>Operator</span>' +
      '<span>Role</span>'
    );
  container.appendChild(head);
}

export function renderAddWorkspaceSection(accountID: string, entry: PortalAccountUIEntry): void {
  var form = getElement<HTMLElement>('add-ws-form-' + accountID);
  var spinner = getElement<HTMLElement>('ws-spinner-' + accountID);
  if (!form) return;
  var error = getElement<HTMLElement>('workspace-create-error-' + accountID);
  if (error) { error.hidden = !entry.createWorkspace.error; error.textContent = entry.createWorkspace.error; }
  form.classList.toggle('visible', entry.addWorkspaceOpen);
  form.setAttribute('aria-busy', String(entry.createWorkspace.pending));
  form.querySelectorAll<HTMLInputElement | HTMLButtonElement>('input, button').forEach(function(control) {
    control.disabled = entry.createWorkspace.pending || entry.manageWorkspace.pending || !!entry.manageWorkspace.recoveryRequired;
  });
  if (spinner) {
    spinner.hidden = !entry.createWorkspace.pending;
  }
}

export function renderAccessSection(accountID: string, entry: PortalAccountUIEntry, hasBilling = true): void {
  var section = getElement<HTMLElement>('access-section-' + accountID);
  var roster = getElement<HTMLElement>('access-list-' + accountID);
  if (!section || !roster) return;
  var rosterPanel = roster.closest('.access-roster') as HTMLElement | null;
  var shell = getElement<HTMLElement>('access-shell-' + accountID);
  var detail = getElement<HTMLElement>('access-detail-' + accountID);
  var taskPanel = getElement<HTMLElement>('access-task-panel-' + accountID);
  var taskTitle = getElement<HTMLElement>('access-task-title-' + accountID);
  var taskCopy = getElement<HTMLElement>('access-task-copy-' + accountID);
  var taskButtons = {
    invite: getElement<HTMLElement>('access-task-invite-' + accountID),
    change_role: getElement<HTMLElement>('access-task-change_role-' + accountID),
    remove: getElement<HTMLElement>('access-task-remove-' + accountID),
  };
  var taskBodies = {
    invite: getElement<HTMLElement>('access-task-body-invite-' + accountID),
    change_role: getElement<HTMLElement>('access-task-body-change_role-' + accountID),
    remove: getElement<HTMLElement>('access-task-body-remove-' + accountID),
  };

  var actorRole = section.getAttribute('data-actor-role') || '';
  var isOwner = actorRole === 'owner';
  var canManage = section.getAttribute('data-can-manage') === 'true';
  var clientLanguage = section.getAttribute('data-client-language') === 'true';
  var activeJob = canManage ? entry.activeAccessJob : '';
  section.classList.toggle('visible', entry.accessVisible);
  renderAccessStats(accountID, entry, canManage);
  if (shell) {
    shell.classList.toggle('access-shell-job-open', !!activeJob);
    shell.classList.toggle('access-shell-idle', !activeJob);
  }
  if (detail) detail.hidden = !activeJob;
  if (taskPanel) taskPanel.hidden = !activeJob;
  if (taskTitle) taskTitle.textContent = accessJobTitle(activeJob);
  if (taskCopy) taskCopy.textContent = accessJobCopy(activeJob, clientLanguage);
  taskButtons.invite?.classList.toggle('is-active', activeJob === 'invite');
  taskButtons.invite?.setAttribute('aria-pressed', String(activeJob === 'invite'));
  taskButtons.change_role?.classList.toggle('is-active', activeJob === 'change_role');
  taskButtons.change_role?.setAttribute('aria-pressed', String(activeJob === 'change_role'));
  taskButtons.remove?.classList.toggle('is-active', activeJob === 'remove');
  taskButtons.remove?.setAttribute('aria-pressed', String(activeJob === 'remove'));
  if (taskBodies.invite) taskBodies.invite.hidden = activeJob !== 'invite';
  if (taskBodies.change_role) taskBodies.change_role.hidden = activeJob !== 'change_role';
  if (taskBodies.remove) taskBodies.remove.hidden = activeJob !== 'remove';

  if (!entry.accessVisible) {
    return;
  }
  if (entry.accessQuery.status === 'loading') {
    if (rosterPanel) rosterPanel.classList.add('state-only');
    setContainerMessage(roster, 'Loading roster', 'Checking who currently has access to this account.', false);
    return;
  }
  if (entry.accessQuery.status === 'error') {
    if (rosterPanel) rosterPanel.classList.add('state-only');
    setContainerMessage(roster, 'Failed to load roster', entry.accessQuery.error, true);
    return;
  }
  if (!entry.accessQuery.data.length) {
    if (rosterPanel) rosterPanel.classList.add('state-only');
    setContainerMessage(
      roster,
      'No one added yet',
      canManage
        ? 'Invite someone when this hosted account needs shared access.'
        : 'There is no hosted roster to review yet on this account.',
      false
    );
    return;
  }

  roster.textContent = '';
  roster.classList.remove('state-only');
  if (rosterPanel) rosterPanel.classList.remove('state-only');
  renderAccessRosterHead(roster, activeJob, canManage);
  for (var i = 0; i < entry.accessQuery.data.length; i += 1) {
    var member = entry.accessQuery.data[i];
    roster.appendChild(renderAccessMemberRow(accountID, member, isOwner, canManage, activeJob, clientLanguage, hasBilling));
  }
}

export function renderAccountUI(accountState: PortalAccountState, accounts: PortalAccountSummary[], accountAPIBasePath = ''): void {
  var unavailable = getElement<HTMLElement>('workspace-account-unavailable');
  if (unavailable) unavailable.hidden = !Object.keys(accountState.byAccountID).some(function(id) {
    return accountState.byAccountID[id].manageWorkspace.recoveryRequired && !accounts.some(function(account) { return account.id === id; });
  });
  var accountIDs = Object.keys(accountState.byAccountID);
  for (var i = 0; i < accountIDs.length; i += 1) {
    var accountID = accountIDs[i];
    var entry = accountState.byAccountID[accountID];
    var account = null as PortalAccountSummary | null;
    for (var j = 0; j < accounts.length; j += 1) {
      if (accounts[j].id === accountID) {
        account = accounts[j];
        break;
      }
    }
    renderAddWorkspaceSection(accountID, entry);
    document.querySelectorAll<HTMLButtonElement>('[data-action="toggle-add-workspace"]').forEach(function(button) {
      if (button.getAttribute('data-account-id') === accountID) button.disabled = entry.manageWorkspace.pending || !!entry.manageWorkspace.recoveryRequired || entry.createWorkspace.pending;
    });
    if (account) {
      renderWorkspaceManagement(account, entry, accountAPIBasePath);
      renderWorkspaceRecovery(account, entry, accountAPIBasePath);
    }
    renderAccessSection(accountID, entry, account ? account.has_billing === true : true);
  }
}
