import { apiFetchJSON } from '@/utils/apiClient';

export type OrganizationRole = 'owner' | 'admin' | 'editor' | 'viewer';
export type OrganizationShareStatus = 'pending' | 'accepted';

export interface OrganizationMember {
  userId: string;
  email?: string;
  role: OrganizationRole;
  addedAt: string;
  addedBy?: string;
}

export interface OrganizationInvitation {
  userId: string;
  role: Exclude<OrganizationRole, 'owner'>;
  invitedAt: string;
  invitedBy: string;
}

type OrganizationAccessMutationResult =
  | {
      kind: 'member';
      member: OrganizationMember;
      invitation?: never;
    }
  | {
      kind: 'invitation';
      invitation: OrganizationInvitation;
      member?: never;
    };

export interface UserOrganizationInvitation extends OrganizationInvitation {
  orgId: string;
  orgDisplayName: string;
}

export interface Organization {
  id: string;
  displayName: string;
  createdAt?: string;
  ownerUserId?: string;
  members?: OrganizationMember[];
  /** Absent for an organization that is open. */
  status?: string;
  /** Set on the default organization when the caller may change its members. */
  canManageMembers?: boolean;
}

export interface OrganizationShare {
  id: string;
  targetOrgId: string;
  resourceType: string;
  resourceId: string;
  resourceName?: string;
  accessRole: Exclude<OrganizationRole, 'owner'> | 'viewer';
  status: OrganizationShareStatus;
  createdAt: string;
  createdBy: string;
  acceptedAt?: string;
  acceptedBy?: string;
}

export interface IncomingOrganizationShare extends OrganizationShare {
  sourceOrgId: string;
  sourceOrgName: string;
}

// Organization panels can bind an explicit read or change to the selection
// that produced it, including the pre-dispatch CSRF wait. Other callers keep
// their existing transport behaviour unless they opt in.
export interface OrganizationAccessRequestOptions {
  expectedOrgID: string;
  signal: AbortSignal;
  retry: false;
}

export const OrgsAPI = {
  list: (options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<Organization[]>('/api/orgs', {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  create: (
    payload: { id: string; displayName: string },
    options?: OrganizationAccessRequestOptions,
  ) =>
    apiFetchJSON<Organization>('/api/orgs', {
      method: 'POST',
      body: JSON.stringify(payload),
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  get: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<Organization>(`/api/orgs/${encodeURIComponent(id)}`, {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  update: (
    id: string,
    payload: { displayName: string },
    options?: OrganizationAccessRequestOptions,
  ) =>
    apiFetchJSON<Organization>(`/api/orgs/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  remove: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(`/api/orgs/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  listMembers: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<OrganizationMember[]>(`/api/orgs/${encodeURIComponent(id)}/members`, {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  listPendingInvitations: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<OrganizationInvitation[]>(`/api/orgs/${encodeURIComponent(id)}/invitations`, {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  listMyInvitations: (
    options?: Pick<OrganizationAccessRequestOptions, 'signal' | 'retry'> & {
      expectedOrgID?: string;
    },
  ) =>
    apiFetchJSON<UserOrganizationInvitation[]>('/api/org-invitations', {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  inviteMember: (
    id: string,
    payload: { userId: string; role: OrganizationRole },
    options?: OrganizationAccessRequestOptions,
  ) =>
    apiFetchJSON<OrganizationAccessMutationResult>(`/api/orgs/${encodeURIComponent(id)}/members`, {
      method: 'POST',
      body: JSON.stringify(payload),
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  acceptMyInvitation: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<OrganizationAccessMutationResult>(
      `/api/org-invitations/${encodeURIComponent(id)}/accept`,
      {
        method: 'POST',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  declineMyInvitation: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(`/api/org-invitations/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  updateMemberRole: (
    id: string,
    payload: { userId: string; role: OrganizationRole },
    options?: OrganizationAccessRequestOptions,
  ) =>
    apiFetchJSON<OrganizationAccessMutationResult>(`/api/orgs/${encodeURIComponent(id)}/members`, {
      method: 'POST',
      body: JSON.stringify(payload),
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  revokeInvitation: (id: string, userId: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(
      `/api/orgs/${encodeURIComponent(id)}/invitations/${encodeURIComponent(userId)}`,
      {
        method: 'DELETE',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  removeMember: (id: string, userId: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(
      `/api/orgs/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
      {
        method: 'DELETE',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  listShares: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<OrganizationShare[]>(`/api/orgs/${encodeURIComponent(id)}/shares`, {
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  listIncomingShares: (id: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<IncomingOrganizationShare[]>(
      `/api/orgs/${encodeURIComponent(id)}/shares/incoming`,
      {
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  acceptIncomingShare: (id: string, shareId: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<OrganizationShare>(
      `/api/orgs/${encodeURIComponent(id)}/shares/incoming/${encodeURIComponent(shareId)}/accept`,
      {
        method: 'POST',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  declineIncomingShare: (id: string, shareId: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(
      `/api/orgs/${encodeURIComponent(id)}/shares/incoming/${encodeURIComponent(shareId)}`,
      {
        method: 'DELETE',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),

  createShare: (
    id: string,
    payload: {
      targetOrgId: string;
      resourceType: string;
      resourceId: string;
      resourceName?: string;
      accessRole: Exclude<OrganizationRole, 'owner'> | 'viewer';
    },
    options?: OrganizationAccessRequestOptions,
  ) =>
    apiFetchJSON<OrganizationShare>(`/api/orgs/${encodeURIComponent(id)}/shares`, {
      method: 'POST',
      body: JSON.stringify(payload),
      preferSessionAuth: true,
      skipOrgContext: true,
      ...options,
    }),

  deleteShare: (id: string, shareId: string, options?: OrganizationAccessRequestOptions) =>
    apiFetchJSON<void>(
      `/api/orgs/${encodeURIComponent(id)}/shares/${encodeURIComponent(shareId)}`,
      {
        method: 'DELETE',
        preferSessionAuth: true,
        skipOrgContext: true,
        ...options,
      },
    ),
};
