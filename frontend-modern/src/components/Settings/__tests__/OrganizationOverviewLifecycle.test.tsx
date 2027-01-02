import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { OrganizationOverviewPanel } from '../OrganizationOverviewPanel';
import { clearApiToken, setOrgID } from '@/utils/apiClient';
import { eventBus } from '@/stores/events';
import { loadRuntimeCapabilities } from '@/stores/license';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { suggestOrganizationID } from '@/utils/organizationSettingsPresentation';

const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));
vi.mock('@/stores/notifications', () => ({ notificationStore: feedback }));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn(), debug: vi.fn(), warn: vi.fn() } }));

const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status });
const requests: { url: string; method: string; options: RequestInit }[] = [];
const writes = () => requests.filter((request) => request.method !== 'GET');
let reply: () => Response;
let detail: () => Response;
let hosted = false;
const changed = vi.fn();
const selected = vi.fn();
let unsubscribe: (() => void)[] = [];

const organization = (id: string) => ({
  id,
  displayName: id === 'default' ? 'default' : 'Acme Dental',
  ownerUserId: 'owner',
  members: [
    { userId: 'owner', role: 'owner', addedAt: '' },
    { userId: 'viewer', role: 'viewer', addedAt: '' },
  ],
});

const open = async (
  user = 'owner',
  org = 'acme-dental',
  readOnly = false,
  tokenScopes?: string[],
  administrator = true,
) => {
  setOrgID(org);
  detail = () => json(organization(org));
  syncSessionPresentationPolicy({
    tokenScopes,
    presentationPolicy: { demoMode: false, readOnly, hideCommercial: false, hideUpgrade: true },
  });
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    tokenScopes,
    settingsCapabilities: { patrolRun: administrator },
  } as Parameters<typeof syncSessionSettingsCapabilities>[0]);
  await loadRuntimeCapabilities(true);
  render(() => <OrganizationOverviewPanel currentUser={user} />);
  await screen.findByText('Membership');
};
const createButton = () => screen.queryByRole('button', { name: 'Create organization' });
const deleteButton = () => screen.queryByRole('button', { name: 'Delete organization' });
const openCreate = () => {
  fireEvent.click(createButton()!);
  return within(screen.getByRole('dialog', { name: 'Create organization' }));
};
const type = (field: HTMLElement, value: string) => fireEvent.input(field, { target: { value } });

beforeEach(() => {
  requests.length = 0;
  hosted = false;
  changed.mockReset();
  selected.mockReset();
  feedback.success.mockReset();
  clearApiToken();
  document.cookie = 'pulse_csrf=synthetic-csrf; Path=/';
  unsubscribe = [
    eventBus.on('organizations_changed', changed),
    eventBus.on('organization_selection_requested', selected),
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, options: RequestInit = {}) => {
      const method = options.method || 'GET';
      requests.push({ url, method, options });
      if (url === '/api/license/runtime-capabilities')
        return json({ capabilities: ['multi_tenant'], limits: [], hosted_mode: hosted });
      if (method !== 'GET') return reply();
      if (url === '/api/orgs') return json([organization('birch')]);
      return detail();
    }),
  );
});

afterEach(() => {
  cleanup();
  unsubscribe.forEach((stop) => stop());
  setOrgID(null);
  vi.unstubAllGlobals();
});

describe('creating an organization', () => {
  it('suggests an ID, creates it, refreshes the list and offers the switch', async () => {
    await open('viewer');
    const dialog = openCreate();
    type(dialog.getByLabelText('Name'), 'Birch & Co Café');
    expect(dialog.getByLabelText('ID')).toHaveValue('birch-co-cafe');
    type(dialog.getByLabelText('ID'), 'birch');
    type(dialog.getByLabelText('Name'), 'Birch & Co');
    expect(dialog.getByLabelText('ID')).toHaveValue('birch');
    reply = () => json({ id: 'birch', displayName: 'Birch & Co' }, 201);
    fireEvent.click(dialog.getByRole('button', { name: 'Create organization' }));

    fireEvent.click(await screen.findByRole('button', { name: 'Switch to it' }));
    expect(JSON.parse(String(writes()[0].options.body))).toEqual({
      id: 'birch',
      displayName: 'Birch & Co',
    });
    // Sent for the selected organization: many users cannot use the default one.
    expect(writes()[0].options.headers).toMatchObject({ 'X-Pulse-Org-ID': 'acme-dental' });
    expect(changed).toHaveBeenCalledOnce();
    expect(selected).toHaveBeenCalledWith('birch');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each([
    ['already_exists', 409, /already used by another organization/],
    ['organization_limit_reached', 409, /already own as many organizations/],
    ['invalid_id', 400, /letters, digits, periods/],
    [undefined, 502, /could not confirm/],
  ])('explains %s and keeps what was typed', async (code, status, message) => {
    await open();
    const dialog = openCreate();
    type(dialog.getByLabelText('Name'), 'Birch');
    reply = () => json({ error: 'refused', code }, status);
    fireEvent.click(dialog.getByRole('button', { name: 'Create organization' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(message);
    expect(dialog.getByLabelText('Name')).toHaveValue('Birch');
    expect(changed).not.toHaveBeenCalled();
  });

  it('checks the name and ID before asking the server', async () => {
    await open();
    const dialog = openCreate();
    const submit = () =>
      fireEvent.click(dialog.getByRole('button', { name: 'Create organization' }));
    submit();
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a name.');
    type(dialog.getByLabelText('Name'), 'Birch');
    type(dialog.getByLabelText('ID'), 'birch and co');
    submit();
    expect(screen.getByRole('alert')).toHaveTextContent(/letters, digits/);
    expect(writes()).toHaveLength(0);
  });

  it('is offered to nobody the server would refuse, and never in a hosted workspace', async () => {
    await open('owner', 'acme-dental', false, ['settings:write']);
    expect(createButton()).toBeNull();
    expect(deleteButton()).toBeNull();
    cleanup();
    await open('owner', 'acme-dental', false, undefined, false);
    expect(createButton()).toBeNull();
    expect(deleteButton()).not.toBeNull();
    cleanup();
    await open('owner', 'acme-dental', true);
    expect(createButton()).toBeNull();
    expect(deleteButton()).toBeNull();
    cleanup();
    hosted = true;
    await open();
    expect(createButton()).toBeNull();
    expect(deleteButton()).toBeNull();
  });

  it('suggests only IDs the server accepts', () => {
    expect(suggestOrganizationID('  Ünder & Söhne!  ')).toBe('under-sohne');
    expect(suggestOrganizationID(`${'a'.repeat(63)} b`)).toBe('a'.repeat(63));
    expect(suggestOrganizationID('日本')).toBe('');
  });
});

describe('deleting an organization', () => {
  const openDelete = () => {
    fireEvent.click(deleteButton()!);
    return within(screen.getByRole('dialog', { name: 'Delete organization' }));
  };

  it('needs the typed name, then leaves the shell to select another organization', async () => {
    await open();
    const dialog = openDelete();
    const submit = dialog.getByRole('button', { name: 'Delete organization' });
    expect(submit).toBeDisabled();
    type(dialog.getByLabelText(/to confirm/), 'acme-dental');
    expect(submit).toBeDisabled();
    type(dialog.getByLabelText(/to confirm/), 'Acme Dental');
    reply = () => new Response(null, { status: 204 });
    fireEvent.click(submit);
    await waitFor(() => expect(changed).toHaveBeenCalledOnce());
    expect(writes()).toHaveLength(1);
    expect(writes()[0]).toMatchObject({ url: '/api/orgs/acme-dental', method: 'DELETE' });
    expect(feedback.success).toHaveBeenCalledWith('Acme Dental was deleted.');
  });

  it('explains a suspension and deletes nothing', async () => {
    await open();
    const dialog = openDelete();
    type(dialog.getByLabelText(/to confirm/), 'Acme Dental');
    reply = () => json({ error: 'org_suspended', message: 'Organization is suspended' }, 403);
    fireEvent.click(dialog.getByRole('button', { name: 'Delete organization' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/is suspended/);
    expect(changed).not.toHaveBeenCalled();
  });

  it('is not offered to viewers or for the default organization', async () => {
    await open('viewer');
    expect(deleteButton()).toBeNull();
    cleanup();
    await open('owner', 'default');
    expect(deleteButton()).toBeNull();
    expect(createButton()).toBeInTheDocument();
  });
});
