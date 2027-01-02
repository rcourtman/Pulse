import type { Organization, OrganizationRole } from '@/api/orgs';

const defaultBadgeClass = 'bg-slate-100 text-slate-700';

const roleBadgeClasses: Record<OrganizationRole, string> = {
  owner: 'bg-amber-100 text-amber-800 dark:bg-amber-900/25 dark:text-amber-200',
  admin: 'bg-blue-100 text-blue-800 dark:bg-blue-900/25 dark:text-blue-200',
  editor: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/25 dark:text-emerald-200',
  viewer: defaultBadgeClass,
};

export const normalizeRole = (role: OrganizationRole): OrganizationRole => role;

// The server refuses every read of these, so selecting one leads nowhere.
export const isOrgSuspended = (org: Organization): boolean =>
  org.status === 'suspended' || org.status === 'pending_deletion';

export const canManageOrg = (org: Organization | null, currentUser?: string): boolean => {
  if (!org || !currentUser) return false;
  if (org.ownerUserId === currentUser) return true;
  const role = normalizeRole(
    org.members?.find((member) => member.userId === currentUser)?.role ?? 'viewer',
  );
  return role === 'admin' || role === 'owner';
};

// Only the endpoint's explicit failure to read this part of the aggregate is
// an incomplete snapshot. Denied requests and malformed responses still fail.
export function readOrganizationAggregate<T>(
  request: Promise<T>,
  unavailableCode: 'list_failed' | 'org_load_failed' = 'list_failed',
): Promise<T | undefined> {
  return request.catch((error: unknown) => {
    if (
      error instanceof Error &&
      'status' in error &&
      error.status === 500 &&
      'code' in error &&
      error.code === unavailableCode
    ) {
      return undefined;
    }
    throw error;
  });
}

export const roleBadgeClass = (role: string): string => {
  return roleBadgeClasses[role as OrganizationRole] ?? defaultBadgeClass;
};

export const formatOrgDate = (value?: string): string => {
  if (!value) return 'Unknown';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString();
};

/** Portal accounts have opaque user IDs, so name a member by email when the server sends one. */
export const memberLabel = (member: { userId: string; email?: string }): string =>
  member.email?.trim() || member.userId;
