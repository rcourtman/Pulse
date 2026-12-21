import { batch, createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';
import { unwrap } from 'solid-js/store';
import { RBACAPI } from '@/api/rbac';
import { getOrgID } from '@/utils/apiClient';
import { eventBus } from '@/stores/events';
import type { Permission, Role, UserRoleAssignment } from '@/types/rbac';
import {
  getUserAssignmentsDeleteErrorMessage,
  getUserAssignmentsLoadErrorMessage,
  getUserAssignmentsUpdateErrorMessage,
  getUserIdentityLabel,
  isCompleteUserAccessInventory,
  sameRoleIDs,
  USER_ACCESS_SEAT_LIMIT_COPY,
} from '@/utils/rbacPresentation';
import { useRBACFeatureGateState } from './useRBACFeatureGateState';

export interface UserAssignmentsPanelProps {
  currentUser?: string;
  canManage?: boolean;
  signedInUsername?: string;
}

export function useUserAssignmentsPanelState(props: UserAssignmentsPanelProps = {}) {
  const [assignments, setAssignments] = createSignal<UserRoleAssignment[]>([]);
  const [roles, setRoles] = createSignal<Role[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [searchQuery, setSearchQuery] = createSignal('');
  const [showModal, setShowModal] = createSignal(false);
  const [editingUser, setEditingUser] = createSignal<UserRoleAssignment | null>(null);
  const [saving, setSaving] = createSignal(false);
  const [userPermissions, setUserPermissions] = createSignal<Permission[] | null>(null);
  const [loadingPermissions, setLoadingPermissions] = createSignal(false);
  const [permissionsError, setPermissionsError] = createSignal<string | null>(null);
  const [formRoleIds, setFormRoleIds] = createSignal<string[]>([]);
  const [loadError, setLoadError] = createSignal<string | null>(null);
  const [actionError, setActionError] = createSignal<string | null>(null);
  const [successNotice, setSuccessNotice] = createSignal<string | null>(null);
  const [deletingUser, setDeletingUser] = createSignal(false);
  const [userPendingDeletion, setUserPendingDeletion] = createSignal<UserRoleAssignment | null>(
    null,
  );
  const [inventoryLoaded, setInventoryLoaded] = createSignal(false);
  const [unconfirmedChange, setUnconfirmedChange] = createSignal<string | null>(null);

  const featureGate = useRBACFeatureGateState({
    kind: 'user-assignments',
    loading,
    paywallLocation: 'settings_user_assignments_panel',
  });
  const accessAllowed = () => featureGate.rbacEnabled() && props.canManage !== false;
  const currentOrg = () => getOrgID() || 'default';
  // Replacing this snapshot invalidates every operation, even on return to the same reader.
  let context = { org: currentOrg(), user: props.currentUser, allowed: accessAllowed() };
  let disposed = false;
  let readController: AbortController | undefined;
  let permissionsController: AbortController | undefined;
  let mutationController: AbortController | undefined;
  const contextIsCurrent = () =>
    !disposed &&
    context.org === currentOrg() &&
    context.user === props.currentUser &&
    context.allowed === accessAllowed();
  const canEdit = () =>
    contextIsCurrent() &&
    accessAllowed() &&
    inventoryLoaded() &&
    !loading() &&
    !loadError() &&
    !unconfirmedChange() &&
    !saving() &&
    !deletingUser();
  const isCurrentUser = (user: UserRoleAssignment) =>
    assignments().some((current) => unwrap(current) === unwrap(user));
  // A reader fallback is not an observed sign-in. Match only the authoritative
  // principal and leave all other spellings and aliases to the server.
  const isOwnAccount = (user: UserRoleAssignment | null) =>
    !!user && user.username === props.signedInUsername;
  createEffect(() => {
    if (isOwnAccount(userPendingDeletion())) setUserPendingDeletion(null);
  });
  const requestOptions = (controller: AbortController) => ({
    signal: controller.signal,
    expectedOrgID: context.org,
    retry: false,
  });

  const clearEditor = () => {
    permissionsController?.abort();
    permissionsController = undefined;
    batch(() => {
      setUserPermissions(null);
      setPermissionsError(null);
      setLoadingPermissions(false);
      setShowModal(false);
      setEditingUser(null);
      setFormRoleIds([]);
      setActionError(null);
    });
  };
  const closeModal = () => {
    if (!saving()) clearEditor();
  };

  const loadData = async (restart = false) => {
    if (!contextIsCurrent() || !accessAllowed() || mutationController) return;
    const previousRead = readController;
    if (restart ? !previousRead : previousRead) return;
    const reader = context;
    const controller = new AbortController();
    const isCurrentRead = () =>
      contextIsCurrent() && reader === context && readController === controller;
    readController = controller;
    previousRead?.abort();
    batch(() => {
      clearEditor();
      setUserPendingDeletion(null);
      setAssignments([]);
      setRoles([]);
      setInventoryLoaded(false);
      setLoading(true);
      setLoadError(null);
    });
    try {
      const [usersData, rolesData] = await Promise.all([
        RBACAPI.getUsers(requestOptions(controller)),
        RBACAPI.getRoles(requestOptions(controller)),
      ]);
      if (!isCurrentRead()) return;
      // A failed or malformed read is unknown, not an empty account directory.
      if (!isCompleteUserAccessInventory(usersData, rolesData))
        throw new Error('Invalid user access inventory');
      batch(() => {
        setAssignments(usersData);
        setRoles(rolesData);
        setInventoryLoaded(true);
        setUnconfirmedChange(null);
      });
    } catch {
      if (!isCurrentRead()) return;
      setLoadError(getUserAssignmentsLoadErrorMessage());
    } finally {
      if (isCurrentRead()) {
        controller.abort();
        readController = undefined;
        setLoading(false);
      }
    }
  };

  const resetContext = () => {
    readController?.abort();
    mutationController?.abort();
    readController = mutationController = undefined;
    context = { org: currentOrg(), user: props.currentUser, allowed: accessAllowed() };
    batch(() => {
      clearEditor();
      setAssignments([]);
      setRoles([]);
      setInventoryLoaded(false);
      setSearchQuery('');
      setSuccessNotice(null);
      setUnconfirmedChange(null);
      setLoadError(null);
      setUserPendingDeletion(null);
      setSaving(false);
      setDeletingUser(false);
      setLoading(!featureGate.licenseReady() || accessAllowed());
    });
    if (!disposed) void loadData();
  };
  createEffect(
    on([featureGate.licenseReady, accessAllowed, () => props.currentUser], (current, previous) => {
      // A fresh status object need not replace the admitted reader or its pending work.
      if (!previous || current.some((value, index) => value !== previous[index])) resetContext();
    }),
  );
  const unsubscribeOrg = eventBus.on('org_switched', resetContext);
  onCleanup(() => {
    disposed = true;
    unsubscribeOrg();
    resetContext();
  });

  const filteredAssignments = createMemo(() => {
    const query = searchQuery().trim().toLowerCase();
    if (!query) return assignments();
    return assignments().filter((assignment) =>
      [
        assignment.username,
        assignment.displayName,
        assignment.email,
        assignment.providerType,
        assignment.providerId,
      ].some((value) => value?.toLowerCase().includes(query)),
    );
  });

  const loadUserPermissions = async (restart = false) => {
    const user = editingUser();
    const previousRead = permissionsController;
    if (
      !user ||
      !showModal() ||
      !canEdit() ||
      !isCurrentUser(user) ||
      (restart ? !previousRead : previousRead)
    )
      return;
    const reader = context;
    const controller = new AbortController();
    permissionsController = controller;
    previousRead?.abort();
    const isCurrentRead = () =>
      contextIsCurrent() &&
      reader === context &&
      permissionsController === controller &&
      showModal() &&
      editingUser() === user;
    batch(() => {
      setUserPermissions(null);
      setPermissionsError(null);
      setLoadingPermissions(true);
    });
    try {
      const permissions = await RBACAPI.getUserPermissions(
        user.username,
        requestOptions(controller),
      );
      if (isCurrentRead()) setUserPermissions(permissions);
    } catch {
      if (!isCurrentRead()) return;
      setPermissionsError('Saved permissions could not be loaded. Access is unknown.');
    } finally {
      if (isCurrentRead()) {
        permissionsController = undefined;
        setLoadingPermissions(false);
      }
    }
  };

  const openManageAccess = async (assignment: UserRoleAssignment) => {
    if (!canEdit() || !isCurrentUser(assignment)) return;
    clearEditor();
    setSuccessNotice(null);
    setUserPendingDeletion(null);
    setEditingUser(assignment);
    setFormRoleIds([...assignment.roleIds]);
    setShowModal(true);
    await loadUserPermissions();
  };
  const openDeleteUser = (assignment: UserRoleAssignment) => {
    if (!canEdit() || !isCurrentUser(assignment) || isOwnAccount(assignment)) return;
    clearEditor();
    setSuccessNotice(null);
    setUserPendingDeletion(assignment);
  };
  const closeDeleteUser = () => {
    if (!deletingUser()) setUserPendingDeletion(null);
  };

  const mutateUser = async (user: UserRoleAssignment, kind: 'save' | 'delete') => {
    if (!canEdit() || !isCurrentUser(user) || mutationController) return;
    const reader = context;
    const controller = new AbortController();
    const isCurrentMutation = () =>
      contextIsCurrent() && reader === context && mutationController === controller;
    mutationController = controller;
    setActionError(null);
    setSuccessNotice(null);
    if (kind === 'save') setSaving(true);
    else setDeletingUser(true);
    let saved = false;
    try {
      if (kind === 'save') {
        await RBACAPI.updateUserRoles(
          user.username,
          [...formRoleIds()],
          requestOptions(controller),
        );
      } else {
        await RBACAPI.deleteUser(user.username, requestOptions(controller));
      }
      if (!isCurrentMutation()) return;
      saved = true;
    } catch (err) {
      if (!isCurrentMutation()) return;
      const status = (err as { status?: number } | null)?.status;
      // A definite rejection leaves a correctable draft. A lost response,
      // server error or unreadable success does not establish rollback.
      if (status && [400, 401, 402, 403, 404, 409, 422, 429].includes(status)) {
        setActionError(
          kind === 'save'
            ? getUserAssignmentsUpdateErrorMessage(err)
            : getUserAssignmentsDeleteErrorMessage(err),
        );
      } else {
        batch(() => {
          clearEditor();
          setUserPendingDeletion(null);
          setAssignments([]);
          setRoles([]);
          setInventoryLoaded(false);
          setUnconfirmedChange(
            `The ${kind === 'save' ? 'role update' : 'access removal'} for ${getUserIdentityLabel(user)} could not be confirmed. It may already have been applied. Check saved access and review the user's roles before making another change.`,
          );
        });
      }
    } finally {
      if (isCurrentMutation()) {
        mutationController = undefined;
        setSaving(false);
        setDeletingUser(false);
        if (saved) {
          await loadData();
          if (contextIsCurrent() && reader === context) {
            setSuccessNotice(
              kind === 'save'
                ? `Roles updated for ${user.username}`
                : `User access removed for ${getUserIdentityLabel(user)}`,
            );
          }
        }
      }
    }
  };
  const handleDeleteUser = async () => {
    const user = userPendingDeletion();
    if (user && !isOwnAccount(user)) await mutateUser(user, 'delete');
  };
  const handleSaveAssignments = async () => {
    const user = editingUser();
    if (showModal() && user && !sameRoleIDs(formRoleIds(), user.roleIds))
      await mutateUser(user, 'save');
  };
  const toggleRole = (roleId: string) => {
    if (!showModal() || !canEdit() || !roles().some((role) => role.id === roleId)) return;
    const currentRoleIds = formRoleIds();
    setFormRoleIds(
      currentRoleIds.includes(roleId)
        ? currentRoleIds.filter((id) => id !== roleId)
        : [...currentRoleIds, roleId],
    );
  };
  const seatLimit = createMemo(() => featureGate.seatLimit?.() ?? null);
  const seatedUserCount = createMemo(
    () => assignments().filter((assignment) => assignment.roleIds.length > 0).length,
  );
  const seatLimitReached = createMemo(() => {
    const limit = seatLimit();
    return limit !== null && seatedUserCount() >= limit;
  });
  const upgradePlanHref = createMemo(() => featureGate.upgradePlanHref?.());
  const actionErrorUpgradeHref = createMemo(() =>
    actionError() === USER_ACCESS_SEAT_LIMIT_COPY ? upgradePlanHref() : undefined,
  );
  return {
    actionError,
    actionErrorUpgradeHref,
    assignmentCount: () => assignments().length,
    successNotice,
    accessAllowed,
    canEdit,
    readerKey: () => context as object,
    closeDeleteUser,
    closeModal,
    deletingUser,
    editingUser,
    featureGate,
    filteredAssignments,
    formRoleIds,
    handleSaveAssignments,
    handleDeleteUser,
    isOwnAccount,
    loading,
    loadData,
    loadError,
    loadingPermissions,
    loadUserPermissions,
    openManageAccess,
    openDeleteUser,
    permissionsError,
    restartRead: () => loadData(true),
    roles,
    saving,
    searchQuery,
    seatLimit,
    seatLimitReached,
    seatedUserCount,
    setSearchQuery,
    showModal,
    toggleRole,
    upgradePlanHref,
    userPendingDeletion,
    userPermissions,
    unconfirmedChange,
  };
}
