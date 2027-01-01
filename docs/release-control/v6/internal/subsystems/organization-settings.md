# Organization Settings Contract

## Contract Metadata

```json
{
  "subsystem_id": "organization-settings",
  "lane": "L14",
  "contract_file": "docs/release-control/v6/internal/subsystems/organization-settings.md",
  "status_file": "docs/release-control/v6/internal/status.json",
  "registry_file": "docs/release-control/v6/internal/subsystems/registry.json",
  "dependency_subsystem_ids": ["frontend-primitives"]
}
```

## Purpose

### Settings panel registry context adds Cloud Companion capability props (1 December 2026)

`frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx` exposes `getCloudCompanionPanelProps` using existing `relayWrite` capability checks without altering organization access, sharing, or RBAC panel props. Covered by `settingsArchitecture.test.ts` and `CloudCompanionPanel.test.tsx`.

### RBAC Settings previews follow commercial-surface visibility (1 December 2026)

`frontend-modern/src/components/Settings/useRBACFeatureGateState.ts` gates the locked **Roles** and **Users** preview card on `!presentationPolicyHidesCommercialSurfaces()`, matching Settings navigation while preserving session capability checks (`requiredCapability`) and backend RBAC enforcement. Covered by `RBACPaywallPanels.test.tsx`, `SettingsDiscoveryPreview.test.tsx`, `scripts/tests/test_admin_docs.py`, and Playwright desktop/mobile verification.

### Optional hosted lifecycle bodies are complete decisions

Hosted organization suspension and soft deletion accept an omitted or JSON-
whitespace-only body as their existing default options. A supplied body must
instead be one complete JSON object within the existing 64 KiB limit. A valid
prefix followed by another value, junk, truncated input, excess bytes or a read
failure cannot authorize a lifecycle change. JSON null and other non-object
roots are not omission. Competing recognized controls, including escaped keys
and case-folded aliases, are rejected rather than choosing a reason or retention
period. Singleton aliases, unknown fields, field-level null defaults and valid
positive retention settings retain their previous behavior.

The shared admin-object decoder owns this admission. Only its exact empty-input
EOF sentinel permits defaults; a wrapped read error is not absence. Rejection
returns the existing generic 400 invalid_request without persisting selected or
peer organization changes or echoing supplied values. Method/hosted/persistence,
default-organization and lookup checks retain their ordering. Unsuspend has no
parameter body and is unchanged, as are authentication, conflict checks and the
30-day deletion default. Suspend and unsuspend are for the platform admin:
`requireOrgSuspensionAuthority` in `internal/api/cloud_org_admin_auth.go` refuses
organization owners and every API token with a message naming who can help, so an
owner can neither lift a suspension nor start one they could not undo. While
an organization is suspended, `DELETE /api/orgs/{id}` refuses everyone and soft
deletion refuses all but the platform admin, because deleting and recreating it would
drop the suspension. That holds through a deletion the admin schedules. The admin
deletes one with their password or proxy sign-in, not a browser session. Otherwise soft deletion stays with the owner. The billing-state routes and the control plane's own
workspace state are separate and unchanged. `billing_state_authz_test.go` proves
owners, tokens and the admin on these routes, and
`org_suspension_escape_test.go` proves deletion through the full router.

Registered org_lifecycle_handlers_test.go exercises real selected/peer saved
metadata, damaged/duplicate/oversized/read-failed bodies, supported defaults and
options, gate ordering, and native HTTP rejection followed by deliberate valid
changes to the same organization. This is input-safety proof, not live hosted
client recovery or release availability; no public frontend consumer calls these
parameter-bearing lifecycle routes.

Hosted lifecycle actions are not invitation reads. The suspend, unsuspend and
soft-delete success replies omit pending invitations for every caller while
retaining the workspace identity, enrolled members and resulting lifecycle
state. Authorized managers still use the dedicated invitation read, and
invitees still use their inbox. The native lifecycle test checks that the
selected workspace retains its saved invitations and that peer state does not
change.

### Sharing drafts support native form submission

The existing Create Share section is a named native form. Enter from a manual
resource field and activation of its submit button follow the same state-owner
creation path without navigating away. The manual-entry toggle remains a
non-submit button. The existing disabled fieldset and current-draft checks still
prevent incomplete drafts or repeat submissions during CSRF preparation and a
pending write from creating another grant.

Recipient/resource choices, role, exact payload, reader and capability lifetime,
saved readback, uncertainty recovery and no-write-retry rules are unchanged.
Registered sharing-panel and real-client creation tests cover form semantics,
manual/quick-pick submission and pending/invalid drafts. Comparable desktop and
phone light/dark browser fixtures exercise native Enter, pointer creation and
read-only recovery through the production panel/state/API client. This is a
keyboard usability repair, not live authorization, original-client recovery or
release availability.

### Pending User Access controls reflect the submitted draft

While the existing role update is pending, each role checkbox, Close, Cancel
and the saved-permissions Retry and Restart controls are natively disabled, as
Save Changes already is.
The visible selections must remain the exact submitted draft: a native checkbox
click cannot show an unsent change while the state owner refuses edits. Role
names, exact IDs, descriptions, saved permissions and retained unlisted IDs stay
readable; no whole-card opacity or replacement summary conceals that context.

Definite refusal re-enables the same correctable draft and read-only permission
retry. Success still reloads saved access; an uncertain result still withdraws
the editor and requires Check saved access, without replay. This presentation
does not change grants, requests, authorization, reader retirement or the shared
dialog's background isolation. `UserAccessPending.transport.test.tsx` exercises
all three outcomes through rendered controls and the real state/API/client,
including native clicks, Escape, exact user/org/CSRF binding and retained IDs.
Comparable desktop and narrow light/dark browser proof checks pending choices
and the permission-read failure with actual pixels and ordinary pointer input.

### User Access saves only changed role membership

The existing User Access editor compares its draft with the admitted account's
saved role IDs as exact, unordered lists. Opening an unchanged editor,
leaving an empty assignment unchanged, or toggling roles away and back does not
send a role update or start CSRF preparation. Save Changes is disabled for those
states, and the state handler enforces the same boundary. Both use the shared
`sameRoleIDs` comparison, rather than passing a separate derived flag through
the panel or duplicating equality logic. This is not an
access-review attestation or a backend concurrency guarantee.

The comparison includes saved IDs absent from the role catalogue. It sorts
local copies and compares their JSON, preserving literal separators inside IDs
and conservatively treating changed duplicate counts as a change. It does not
trim, case-fold, normalize, reorder or deduplicate the actual submitted array.
A deliberate removal of the last selected role still sends `roleIds: []`.
Definite rejections keep the admitted baseline and the correctable changed
draft. Pending writes remain disabled; uncertain writes still require fresh
saved-access readback rather than replay. Reader, tenant, capability, CSRF,
accepted-row and backend authorization rules are unchanged.

`RBACPaywallPanels.test.tsx` and the User Access selection/transport suites cover
unchanged, reverted/reordered, empty, repeated and exact-key selections, changed
duplicate counts, opaque separators, a
changed write with retained unlisted IDs, and deliberate clear. Reader-lifetime
regressions begin with actual changes wherever a dispatched or refused write is
their subject. Comparable native Settings-shell/panel browser fixtures verify
saved-permission context, role choices and unchanged/changed/reverted actions
at desktop and phone sizes. This is source protection, not original-client,
IdP, installed or published recovery.

### Saved sharing decisions keep exact parties and whole-page context

Incoming and outgoing sharing rows retain the saved organization's full key
beside its display name (or once for an unnamed, unlisted or ID-named party).
Resource names and type/keys, each saved role, pending/active state, acceptance
context and text-labelled actions remain individually available. Names and
opaque keys are isolated literal text. This does not infer a grant from a label.

The existing shared grid retains its stable-key row state, accepted-row proxies,
callbacks and native table/row/cell structure. Only sharing uses this scoped
layout; no shared primitive changes.

Below the existing 34rem table-container threshold the two identity cells
share a line, followed by separate status/action areas and full-width acceptance
context. Managers keep 44px touch controls. Readers without sharing actions
keep a compact metadata rhythm instead of an empty action line. Status and
Actions retain accessible header labels. Empty inventories keep their existing
meaning, wide tables retain Requested and Access, and no record is aggregated,
truncated or moved behind hover or disclosure. Whole-page review includes the
natural first view and incoming names/roles at the same outgoing anchor, not
just each table in isolation.

Only sharing presentation changes. The state owner's accepted-row identity,
reader invalidation, confirmations, exact encoded mutation target, CSRF/org
binding, no automatic write replay and saved readback remain unchanged.
Registered sharing-panel and row-transport tests cover the visible keys across
renamed/reordered inventories, key-only fallbacks, long/crafted literal text,
read-only sessions and existing mutation/recovery flows. Actual-App fixtures
and comparable desktop/phone captures are required for the consuming UI;
these do not establish original-client, live authorization or release recovery.

### Sharing choices expose the selected saved identities

Create Share distinguishes namesake recipients by organization ID and namesake
resources by complete type and ID in the native option text. Each current
selection also has a wrapping, associated description containing its name and
separate bidi-isolated ID, so clipping in a closed native select cannot hide the
chosen identity. ID-only names are not repeated. Descriptions follow current
option membership, not leftover draft fields: withdrawn choices and explicit
manual resource entry do not retain a misleading selected-resource description.
Names and keys are presented at render time only; governed resource names in
the grant payload and all existing selection, authority, CSRF and no-write-retry
fences are unchanged. No recipient is inferred or preselected.

The share form labels the requested role as a minimum membership role, not a
new role assignment. Viewer includes all target members, Editor includes
editors and higher roles, and Admin includes admins and owners. Before a share
is requested, an associated description explains that the target organization
must accept it through an admin or owner. The default Viewer, submitted
`accessRole` values, pending/active states, and authority to approve are unchanged.

Phone spacing keeps the role, resource guidance, manual-entry control and
Create Share action available alongside the additional identity text; desktop
retains its existing layout. Registered sharing panel/transport tests exercise
visible-name selection, namesake/type-distinct keys, name/ID fallbacks, crafted
names, rename/reorder/withdrawal, disabled writes and uncertain-result reloads.
Comparable actual-App desktop/phone light/dark browser fixtures bind the display
and exact one-write/saved-readback behavior. This is selection clarity, not live
authorization, original-client recovery or release availability.

### Readable organization access during an invitation outage

After verification of the selected organization and its enrolled members,
Organization Access can still show those saved rows when either invitation
read returns HTTP 429, 500, 502, 503 or 504. Any other successfully read
invitation list keeps its exact targets, roles and dates. The warning names
the unread list without treating it as empty or exposing upstream error text.
The existing Reload access action is available even if a sibling read is
still pending; it retires that attempt and reads only in the current session
and selection.

The accepted Organization Access summary describes invitation lists that were
read successfully and found empty. An unavailable list is not empty; the
other list can still show its saved rows or its own empty result. The
manager-only result has the same visibility as Pending Invitations. After the
last invitation is revoked or declined, the saved reread, not the mutation
reply or the disappearance of a row, supplies the result. The compact
summary uses the gap below the selected identity, leaving saved access
controls in view. Reads, mutation gates and focus targets are unchanged.

If a saved-access check has not returned a response or a warning yet,
Organization Access shows the selected organization and offers Restart access
check. This includes stalls during the explicit check after an unconfirmed
change. Restarting retires the waiting read and repeats only the same scoped
GETs. Pending reads do not publish members, invitations or an empty state.
Only the accepted snapshot can restore ordinary actions; it does not confirm
the earlier write.

Unfinished or incomplete reads cannot authorize any access change. Existing
mutation controls remain visible but disabled for otherwise eligible readers,
and state handlers require a complete read before starting a write. Retrying
does not prepare or send a mutation. Failed organization or member reads,
malformed list payloads and other invitation errors, including authority or
entitlement loss, still do not publish a partial snapshot. Manager-only
invitation reads and visibility, viewer access, read-only policy and
in-flight write recovery keep their existing boundaries.

`OrganizationAccessPanel.test.tsx` and
`OrganizationAccessSelections.transport.test.tsx` exercise the same-selection
read recovery, obsolete reads, withheld actions, status handling and the real
session-preferred API transport. The existing Access route is exercised at
desktop and phone widths with comparable isolated fixtures. This is not live
authorization, installed recovery or release availability.

### Keyboard continuation through saved access rereads

Organization Access and Sharing restore lost panel focus only within the same
admitted organization, user, surface and read-only context. When a saved reread replaces
controls, it restores the same exact action and identity. If that item was
removed, it continues at the next, then previous same-kind control in the prior
order, never the new row index or another action family. If none remains, it
focuses the accepted organization summary. An untouched initial read never takes
focus. A deliberate focus move elsewhere wins over a pending write or reread.

An uncertain change still focuses the existing unavailable warning when the
focused control disappears. The next Tab reaches the explicit read-only Reload
access/sharing action. An explicit Access reload offers focus on the Restart
access check control while waiting, and on the accepted summary or warning
when done, without moving focus back from elsewhere. The summary and warning
are programmatically focusable, not additional Tab stops. Organization/user
round trips, read-only withdrawal, hidden surfaces and disposal retire stale
focus intent.

An explicit Sharing reload focuses its stable **Organization sharing** region
before the button is replaced. The region exposes loading through `aria-busy`,
retains a visible inset outline through success or failure and adds no Tab stop.
Tab reaches the returned controls without a post-response focus jump. Leaving
the panel, including a later outside blur, prevents delayed focus theft. Initial
reads do not take focus. This does not change saved-action recovery below or
repeat a sharing write. `OrganizationSharingKeyboard.transport.test.tsx` binds
the interaction to the actual panel, state, capability owner, API and client.

Sharing identifies each saved control by its exact opaque share ID and action
family, independently of names or current row order. Accepting an incoming
share continues at the next available Accept control, never the newly exposed
Remove action. Removing the last same-kind share falls back to the saved
organization summary. Create Share can regain its own submit control after
readback. The warning and summary show a visible focus ring without becoming
ordinary Tab stops; no fields, row details or controls move behind disclosure.

Visible information, mutation/authority fences, saved readback and no-write-retry
behavior are unchanged. Registered panel and transport tests cover the saved
controls, reordered/removed identities, native submission, uncertainty, reload,
no-steal, context and cleanup paths. Actual consuming-panel/state/client browser
fixtures and comparable desktop/phone light/dark captures verify the interactions;
full App/IdP, original-client recovery and screen-reader speech are unmeasured.

### Saved role IDs distinguish namesake access decisions

Roles and User Access display the complete saved role ID separately from its
mutable name. Role actions, permission-list labels, edit/delete dialogs and
save/deletion outcome messages identify that same key, including when only the
ID distinguishes two roles. IDs are neither normalized nor inferred from names;
long values wrap, and visible IDs use bidi isolation. The existing role editor
still keeps its saved ID field disabled. Individual permissions, descriptions,
built-in read-only status and all existing controls remain available.

User Access shows each assigned role's ID in its inventory and role choices.
An assigned ID absent from the current catalogue is labelled as not in the role
list and is shown read-only in the editor as a saved ID kept on save. It gains
no new toggle or grant authority. Saved permissions remain explicitly distinct
from unsaved selections. Compact phone editor spacing preserves the existing
choice/context/control visibility alongside the additional identity text.

The normal frontend suite covers namesake/empty/ID-looking names, unique exact
accessible labels, unchanged keys, both namesakes assigned, preserved unlisted
IDs, and cancelled/confirmed decisions. Real-client transport regressions check
the exact encoded mutation targets, saved payload/readback, sibling isolation
and uncertain-result recovery without replaying writes. Comparable native
Settings-shell/panel desktop and phone light/dark browser fixtures establish
presentation and consuming-client behavior, not full App/IdP, original-client
recovery, installed acceptance or release availability. Auth, CSRF, tenant and
accepted-row lifetime fences and backend mutation policies are unchanged.

The additional identity information has a declared, bounded UserAssignmentsPanel
reference allowance of 320 gzip bytes (5,924 to 6,244), not a reset to the measured
7,125-byte final chunk. Its resulting 7,181-byte cap retains the existing 15% tolerance;
all other chunk references, total JS/CSS limits and preload/integrity checks stay
unchanged. Shared inventory/editor identity rendering keeps the label definition
in one place. Source build/size checks and the consuming browser proof verify
this intentional access-clarity cost; they do not establish a speed improvement.

### Organization members keep identity and access controls together on phones

The existing Organization Access member table wraps complete saved user IDs,
including long same-prefix SSO identifiers, instead of widening the phone table
and leaving Role and Remove offscreen. Local phone column sizing and compact
cell padding retain native table semantics, each saved role, every role choice
and the text-labelled removal control. Member role selectors are at least 44px
tall on phones. Desktop keeps its Added dates and existing layout; the
pre-existing phone date visibility is unchanged. Read-only sessions retain full
identities and individual role badges without exposing mutation controls.

Only presentation changes: accepted-row identity, owner restrictions, deliberate
ownership confirmation, session/CSRF/organization fences, saved readback and
no-automatic-retry requests remain unchanged. The registered
`OrganizationAccessSelections.transport.test.tsx` uses long suffix-distinct
principals through real rendered controls/client transport, exact-key role
updates, cancelled/confirmed removal and ownership decisions without changing
siblings. Comparable native Settings-shell/panel browser fixtures exercise the
same data at desktop and phone light/dark, plus read-only policy withdrawal.
This establishes source/presentation protection, not original-client, IdP or
installed recovery.

### User Access identifies the exact saved principal at every decision

User Access keeps the full saved username readable alongside display name,
email and provider in its inventory, manage dialog and access-removal
confirmation. Mutable claims are not unique: two accounts may have identical
names, email and provider labels. Action and dialog accessible names, uncertain
mutation feedback and removal completion therefore also identify the saved
username. A username already serving as the display name is not repeated.
This presents only the existing admin inventory fields; it adds no read or
write authority, metadata source or outbound disclosure.

Long identity values wrap instead of truncating or widening the phone table.
Every assigned role and available touch-sized action remains visible with the
user, not behind a tooltip, horizontal scroll or role count. If the saved user
ID exactly matches the authenticated `currentUsername` in security status, the
row explains that the signed-in account cannot be removed instead of offering
Remove. Role editing remains available. Names, email, configured authentication
usernames and other reader fallbacks do not identify this row. If that exact
identity is learned while its removal confirmation is open, the UI withdraws
the confirmation without a write or inventory reload. The server's
self-removal rejection remains authoritative, including when no exact match is
known. The editor retains its saved-permissions qualifier, selected roles,
Close, Cancel and Save; removal retains session-revocation effects and the
identity-provider re-creation warning.
The state model still admits exact accepted row objects and sends only the
selected username with its existing reader/org fence and no automatic retry.

`RBACPaywallPanels.test.tsx` exercises two namesakes through the real panel's
selection, permission read, destructive confirmation, exact-key removal and
uncertain role update. `rbacPresentation.test.ts` covers exact identifier labels
and local/email fallback. `UserAccessSelections.transport.test.tsx` verifies the
signed-in account distinction without guessing from a fallback and without
changing its saved-permissions read. Browser proof pairs the native Settings shell and
User Access with the same HTTP fixtures on desktop and phone light/dark,
including exact encoded PUT/DELETE targets and capability withdrawal.

### Single-role reads distinguish failed storage from absence

The existing `GET /api/admin/roles/{id}` uses the selected tenant manager's
optional error-aware role reader. A failed role-row or permission read returns
the fixed `503 rbac_store_unavailable` response, never `404 not_found` or a
successful role with incomplete permissions. The response discloses no stored
role data or storage error details. A successfully queried missing role still
returns 404; complete roles and deliberate empty permissions retain their JSON.
Legacy manager implementations without the optional reader remain supported.

`TestRBACRoleDetailRead*` in the normal API suite covers closed-store and invalid
permission-JSON failures in the default and a named organization, same-ID roles
in three tenants, empty/missing roles, error-aware partial results and legacy
compatibility. This changes no route, gate, grant, mutation, UI or inheritance
evaluation. It is source protection for a role read, not original-client recovery.

### Reading organization metadata cannot provision storage

The organization list and tenant middleware can select an ID just before its
owner deletes it. Their metadata reads use read-only persistence. An existing
directory without metadata retains its legacy display name. A deleted directory
stays missing, and a list omits an entry that disappeared during enumeration.
Malformed metadata still fails the list.

Organization deletion stops tenant services while their storage is available
for final writes. A reported shutdown failure retains the directory. The
configuration tests under `TestOrganizationRead` and the API test
`TestOrgDeleteStopsServicesBeforeRemovingStorage` exercise these boundaries.

### Overlapping organization edits preserve current access

The saved-organization boundary refuses a complete snapshot superseded by
another member, invitation, share, owner, name or lifecycle change. Existing
mutations report `409 organization_changed`, without merging grants, changing
credentials or replaying the request. Creation cannot overwrite saved metadata,
and a loaded snapshot cannot recreate a deleted organization. The snapshot is
internal, JSON-excluded bookkeeping, not a new client permission or API field.

Overview, Access and Sharing consume that refusal through their existing
unconfirmed-change states and explicit saved-data Reload controls. Reload reads
current metadata; it never repeats the refused mutation. A fresh intentional
action remains available under the existing authority rules. Normal-suite
`TestOrgMutationSnapshot*` and `TestOrganizationSnapshot*` cover this server-side
boundary, including real registered session/CSRF/tenant routes. Comparable
actual-panel desktop/narrow proof consumes the native before/after response
bytes. This is saved-state protection, not original-client/IdP recovery,
historical impact measurement or a cross-process storage-coordination claim.

### Equal security-status values keep the User Access reader

User Access compares effective runtime readiness, RBAC/user-management admission
and principal values before replacing its reader. A new security-status object
with identical values preserves search, role selections, saved-permission reads,
removal confirmation and any pending assignment or removal request. Controls
remain disabled until that request's real outcome; a refresh neither rolls back
a server-applied change nor permits another write. Confirmed success obtains one
fresh inventory. An uncertain outcome retains its warning across equal refreshes
and requires **Check saved access**, a read-only recovery. Definite rejections
retain their correctable draft and local error.

Actual principal, runtime readiness, entitlement or management-capability changes,
organization rebinds (including the same ID) and disposal still withdraw and abort
immediately and suppress obsolete completions. Existing organization binding,
CSRF, no-retry transport, endpoints, JSON payloads and backend authorization are
unchanged. `UserAccessReaderLifetime.test.tsx` pins equal-value refreshes during
drafts, saved-permission reads, both mutations and their success/uncertain/refused
outcomes, plus true withdrawal. `RBACPaywallPanels.test.tsx` exercises the rendered
pending dialog, local uncertainty/focus and read-only recovery. Comparable
production-panel/client browser proof covers desktop/narrow and both themes.
`UserAccessTransport.test.tsx` keeps the real RBAC client and CSRF preparation,
preserving one save or removal across equal refreshes before and after dispatch;
it checks both confirmed outcomes and explicit read-only uncertainty recovery.
This safeguard is not original saved-account, SSO or installed recovery.

### Overview explains the current session's write restriction

When organization details are visible but session presentation policy is
read-only, Overview explains that organization details are read-only for this
session, including for the displayed owner. Only a writable session without
organization-management membership receives the existing admin-or-owner hint.
Both states keep the name input and Save disabled. Policy and principal changes
update the explanation through the existing reader lifecycle; equal refreshes
do not imply new authority. No management predicate, request, role or server
authorization changes. Registered presentation-helper and production-panel/
store/client tests cover these distinctions and restored writable-owner use;
comparable desktop/narrow browser proof retains the summary cards, controls and
membership distinctions. This is not original SSO or installed-client recovery.

### Overview keeps native keyboard name changes usable

The existing Display Name control and Save button belong to a named native
form. Enter and pointer/keyboard Save submit the same guarded state-owner
operation without navigation. Blank or unchanged names, nonmanagers,
read-only sessions and repeated pending submission still produce no write;
trimming, exact org/CSRF binding and no-write-retry semantics are unchanged.

When a focused Overview control is removed by a saved read or uncertain
completion, focus continues to the named inline warning or the refreshed name
input (the existing saved-name summary for a nonmanager). An explicit Reload
instead focuses the stable, named Organization details region before its button
is replaced. The region stays out of the Tab order and retains focus through
either saved details or another read failure. While reading, only the saved
results group is `aria-busy`; Tab can reach **Restart details check** outside
that group. After the result arrives, Tab reaches the returned name input or
Reload action. Focus on the restart control continues to the current warning,
editable name or saved-name summary when the control disappears. Pointer
activation does not have to focus the button first. Leaving the region retires
manual continuation: a late result never schedules a focus jump, even if the outside
control subsequently blurs. Initial/background failures do not take focus from
elsewhere. A principal, organization, surface, capability or read-only round trip
retires
old focus intent, and deliberate external focus wins. The visible organization,
ID, date, member count, editable name and membership distinctions remain.

`OrganizationOverviewKeyboard.transport.test.tsx` runs in the normal frontend
suite with the production panel, state, stores, OrgsAPI and HTTP client. It
covers native form semantics, exact single writes, saved/uncertain/reload
continuation, pending manual reads, failed recovery, nonmanager/read-only refusal,
external focus (including a subsequent blur), passive initial reads and reader
withdrawal. Comparable desktop and narrow light/dark browser fixtures
exercise actual Enter, Tab/Shift+Tab, pointer fallback, single-write uncertainty
and saved readback. These are usability/source safeguards, not original-client, full-App,
IdP, cross-tab or installed authorization acceptance.

### Equal-reader refreshes preserve pending organization changes

Organization Overview, Access and Sharing hold same-reader events, repeated
effective presentation-policy updates and direct reloads behind a pending mutation.
The accepted snapshot remains visible with Saving and disabled mutation controls;
a refresh cannot undo server work or establish that it is safe to submit again.
Success emits the existing organizations-changed event, obtaining one fresh
snapshot. An uncertain or mismatched mutation response keeps the existing
unavailable state and explicit Reload recovery, not an automatic write retry.
Overview retains its submitted display-name draft and Saving state across equal
security-status presentation-policy updates; after success a saved read supplies
the name. Uncertainty withdraws the editor until a saved read succeeds; Reload
checks saved details without repeating the rename. Later directory or policy
refreshes may also perform saved reads, never repeat the write. A pending
mutation may still be preparing CSRF and need not have reached the server. A
never-settled write remains pending until completion or reader withdrawal, rather
than being presented as rolled back.

Observed organization switches, reactive principal/entitlement or surface
withdrawal, read-only posture and disposal still invalidate and cancel immediately.
A silent organization-field change fails the live reader check at the next load
or completion; this repair adds no observer for that pre-existing path. Old-reader
feedback is suppressed; local cancellation does not undo a server-applied write.
Expected organization, session/CSRF binding, no-retry requests, server authority
and deliberate ownership confirmation remain unchanged. A production
`org_switched` event clears runtime capabilities even for the same ID: that
unknown-authority interval is withdrawal, not an equal-reader directory refresh.
The runtime capability reset remains intact. A failed forced capability refresh
also cancels through the existing fail-closed Community fallback.

The registered Access and Sharing panel tests exercise all ten plain mutation
paths plus ownership confirmation, successful and uncertain completion, explicit
recovery, blocked repeats, direct reloads and true authority/lifetime withdrawal.
Browser fixtures consume the production panels, state and HTTP client with
delayed safe responses at desktop/narrow viewports. These are source safeguards,
not original SSO, secret, tenant or installed-client recovery.
`OrganizationOverviewMutation.client.test.tsx` isolates equal directory, policy
and capability refreshes with the production Overview panel, stores and HTTP
client, plus mismatched responses, failed saved reads, read-only recovery and
late completion after actual principal, organization, policy, entitlement or
component withdrawal. `OrganizationOverviewPanel.test.tsx` also pins normalized
request scopes through the pending rename and resulting saved read.

### Sharing preserves verified selected data when a list is unread

The organization directory and the incoming-sharing scan can return the
server's explicit HTTP 500 `list_failed` even when the selected organization
is readable. The outgoing list loads the selected organization independently
and can return HTTP 500 `org_load_failed` even when the sibling reads succeed.
When current-organization detail and membership are verified for the same
selection, these specific list failures leave the selected identity and the
other verified lists visible. Each unread list is marked unavailable, not
empty. Only data from the current request is shown; previously read rows do
not stand in for an unread result.

A verified owner or administrator continues to see saved row controls, but
all sharing writes still require the complete snapshot, including remove,
accept and decline. When outgoing shares cannot be read, the unavailable
creation form does not push incoming decisions further down the page. Its
same-reader draft remains, and the form returns with a complete outgoing read
(disabled if another list remains unread). Reload sharing makes only read-only
requests for the same selection and explicitly says it does not repeat a
change. A draft recipient is not replaced by another target and must still
be present in the verified directory before the form can submit. Other
errors, stale readers, malformed bodies, different organization or incoming
target, and failed detail or member reads do not publish a partial snapshot.
Policy and authority withdrawal keep their existing behavior. Server
authorization is unchanged.

The Sharing panel includes the create form in its own route asset, rather than
requiring a separate browser module after the selected workspace loads. Only an
eligible current owner or administrator sees the form. It appears with the
verified rows and uses the same complete-read write gate. Unread directory
names do not replace the outgoing row's verified target ID, including in its
action's accessible name; the name rejoins the same ID after a complete read.

The OrganizationSharingPanel, OrganizationSharingTransport and
OrganizationSharingRows transport tests cover individual and concurrent list
failures, fresh scoped data versus a failed selected read, native controls, no
mutation or CSRF preparation, and explicit recovery. Desktop and narrow
Settings browser proof uses safe response fixtures, not live client recovery.

### Sharing readers can restart a stalled saved-state check

While the selected organization's sharing read is pending, **Restart sharing
check** names that organization outside the busy saved-results group. It
cancels the previous read and starts the same five scoped GETs. Only the
replacement can publish data or end loading. The pending view uses a compact
loading indicator. It does not show an apparent Create Share form before the read
establishes what the user can do. Restart is also available during the read-only
check after an unconfirmed change. Neither Restart nor Reload replays a sharing
write. Same-reader drafts and the existing complete-read requirement for writes
are unchanged. A stale control cannot restart against a different selection.

Explicit activation keeps focus in the named sharing region without removing
the restart button from the Tab order while the read is pending. After a
result, Tab reaches the existing controls. Initial checks and late responses
do not take outside focus. The registered Sharing panel and keyboard transport
tests verify scoped cancellation, late completion, unchanged write count and
focus. Matched desktop and narrow Settings browser proof uses the production
consumer and synthetic reads, not installed or original-account recovery.

### Invitation decisions identify the exact organization

Your Invitations shows each organization's display name **and** ID beside its
existing role, inviter, date and Accept/Decline controls. A missing name or one
equal to the ID shows the ID once. Same-named organizations therefore remain
distinguishable without a tooltip or disclosure. Each invitation is an accessible
group, and both actions name its organization and ID. Long names, IDs and inviter
identities wrap instead of escaping the card at narrow or desktop widths.
`getOrganizationInvitationPresentation` owns that visible and accessible copy
in the existing organization presentation helper, with its registered unit proof.

The existing current-reader, session/CSRF and no-automatic-retry transport is
unchanged: the action uses the invitation ID, not the display name or active
organization. Read-only sessions keep those decisions disabled. No membership
or permission is added by presentation alone. `OrganizationAccessPanel.test.tsx`
covers same-named decisions, exact dispatch/readback, ID fallbacks and read-only
controls. Comparable actual-panel desktop/narrow browser fixtures exercise the
real state, API and HTTP client with synthetic invitations, including keyboard
acceptance/decline, long identities and dark theme. This does not establish
original-account recovery or installed service acceptance.

A page load whose organization cookie names a deleted or suspended
organization, or one the user has left, is redirected once to `/` with that
cookie cleared. The first security-status read may then drop a stored selection
that gets the same refusal. Data requests and established readers keep the
refusal and never change organization by themselves.

On the bootstrap screen for a signed-in user without a usable organization,
the first Decline action opens a confirmation naming the exact organization
and invited role. It does not send a decision. Keeping the invitation or
dismissing the dialog returns focus to the originating action. Confirming
sends the same single decline and returns focus to the invitation region,
since the button can disappear after a fresh read. Accept is unchanged.
Pending and unconfirmed writes still use their existing readback and never
retry the decision automatically. `NoOrganizationAccess.test.tsx` covers
cancel, exact targeting and the existing pending and recovery paths.

### Sharing requests require an explicitly chosen recipient

A fresh Organization Sharing draft starts at **Select organization**. Neither
directory order nor a sole peer selects a recipient on the operator's behalf.
Choosing a discovered resource or completing manual resource fields cannot
enable Create Share until a current destination is chosen. Direct submission
with no destination sends nothing and reports the existing required-field error.
The untouched initial field is not presented as an error.

An explicit recipient remains selected by ID across same-reader reloads,
directory reordering and failed-read recovery. Clearing the choice or losing
the destination keeps it invalid until a current recipient is chosen again;
a returning destination is not renewed consent. Organization/principal changes
clear the recipient with the existing resource draft. Current-reader admission,
session/CSRF binding, cancellation and disabled automatic retries are unchanged.

`OrganizationSharingPanel.test.tsx` exercises zero/one/multiple peers, quick-pick
and manual paths, untouched/cleared/removed drafts, explicit payloads and reader
changes. Comparable desktop/narrow actual-panel browser fixtures exercise the
state, resource discovery, OrgsAPI and HTTP client through pending-share readback.
This is prevention of an unintended **pending request**, not a change to the
target organization's existing acceptance requirement or server authority.
It does not establish original-account or installed tenant recovery.

### Ownership changes require current, deliberate confirmation

Both existing ownership paths (the member-role selector and Invite Member form)
open the same confirmation before sending any change. It names the organization
and ID, accepted existing member and current owner, and explains that the old
owner becomes an Admin. Cancel, Escape and backdrop dismissal send nothing;
the row selector continues to display its saved role while review is pending.
No additional role choices, membership or server authority are granted.

The confirmation is bound to one exact intent, read generation, organization,
principal and accepted member. Refresh, organization/principal/presentation or
entitlement withdrawal and disposal discard it; stale callbacks cannot confirm
or cancel a newer intent. The form path also rechecks its original draft. A
confirmed transfer uses the existing session/CSRF/expected-organization transport
with cancellation and no automatic retries. Only a member result naming the
confirmed target with the Owner role is accepted as a confirmed write. A failed,
unreadable, malformed or mismatched response requires the
existing explicit saved-access read, never a repeated write.

In a named organization, the current owner's row shows its saved role as a
badge, not a role selector: the current owner can only change role through a
transfer. The member form explains the same restriction when its trimmed user
ID matches the accepted current owner, keeps the draft editable and cannot
submit a direct role update. Review transfer is available only to the current
owner for another accepted member. Ordinary member updates, invitations and
the default organization's Viewer-only Add Member flow are unchanged.
An already-entered Owner draft remains visible but disabled, labelled
**Owner (current owner only)**, after a saved-access read establishes ownership
was transferred; it is not silently changed to a lesser role or replayed.

`OrganizationAccessPanel.test.tsx` and the real-client
`OrganizationOwnershipTransfer.client.test.tsx` cover both entry paths,
confirmation, truthful saved-role readback, context withdrawal and uncertain
committed writes. The real-client suite also checks that a direct owner edit
sends no request and that correcting a blocked draft restores review.
Comparable desktop/narrow browser fixtures exercise the actual panel, API and
client. These establish frontend safeguards, not original-account, installed
service or server-authorization acceptance.

### Pending invitation roles are distinct from new invites and member roles

In a named organization, an exact trimmed, case-sensitive user ID in the
member draft matches a known pending invitation after saved owner and member
checks. The form shows **Update Invitation**, the last read role and the
pending acceptance status without changing the draft's selected role. It
explains that a recipient who already accepted will instead have their member
role changed immediately. The user ID, role selection and submit button all
expose this distinction to assistive technology.

Submitting still uses the existing session-bound, single-attempt member
write and saved access reread. An invitation result means the invitation is
saved and pending, not that access was granted or that a notice was sent.
An existing member result keeps its distinct role-update message. The
default organization's direct grant, ownership review, pending-row revoke
actions and read-failure pauses are unchanged.
`OrganizationAccessPanel.test.tsx` and
`OrganizationAccessSelections.transport.test.tsx` exercise the saved/draft
distinction and exact write/readback with unchanged sibling access.

### Audit events and signature checks withdraw with the reader

The existing Settings Audit Log passes its current principal, explicit audit
read capability and non-secret token/scope identity into the viewer. Accepted
events, counts, signature results, pending checks and batch feedback belong to
that reader, organisation and entitlement. Switching, withdrawal and disposal
clear them and cancel pending work, including work that ignores cancellation.
Returning to the same identifiers does not readmit an old result. An unchanged
status response does not invalidate a live request. Every read/check uses the
expected organisation and disabled automatic retries. Refresh replaces the page
and its verification generation; stale row objects are not actionable. Read or
verification refusal stays explicitly unavailable until an admitted refresh,
never a false empty inventory or an inherited Verified badge. Normal audit
reader/request and registry tests plus desktop/narrow actual-App browser proof
cover these boundaries. Backend audit authorization/redaction and original
administrator/IdP recovery remain separate, unchanged responsibilities.

### Audit destinations belong to their current reader

The existing Audit Webhooks panel receives the live principal and explicit
read/write capabilities from Settings. Accepted endpoint URLs, unsaved entries,
removal confirmation and inline feedback belong to that reader, selected
organisation and audit-logging entitlement. A principal, read/write authority
or entitlement change, organisation switch or disposal aborts outstanding work
and erases that state. Returning to the same principal or organisation does not
readmit an old response. Equal-reader status refreshes retain the current draft.

A new admitted reader loads configuration before any replacement. Failed and
malformed reads remain unknown, not an empty destination list. A failed refresh
within the same reader retains their last accepted destinations and draft, but
blocks edits until an explicit read-only Retry succeeds. Read-only readers can
recover without acquiring write access. Storage drift noticed at an action or
completion withdraws old state rather than dispatching that action in another
organisation. Reads and writes keep the existing expected-organisation, abort
signal and no-automatic-retry client contract; backend enforcement is unchanged.

Only accepted current inventory enables add/removal. Mutations are serialised,
and removal requires the current in-page confirmation. Refused additions retain
the draft; refused removals retain the confirmation with fixed inline feedback.
Only explicit retry repeats a write. An obsolete success/refusal/completion
cannot finish a newer read or write, restore old URLs, clear a later draft,
close another confirmation or publish global feedback. Client cancellation
cannot undo a server-applied change; recovery reads its actual configuration.

Registered `AuditWebhookPanel` and registry-context tests cover reader changes,
authority loss/recovery, malformed/refused reads, storage drift, disposal and
late read/write results. Actual App browser proof at desktop and narrow widths
exercises the producer through Settings, its registry, API client and dialogs.
Synthetic proof is not native receiver delivery, IdP or original tenant recovery.

### Failed Settings access checks withdraw the previous grant

A same-reader security-status refresh keeps the mounted panel and its draft
while checking. Once a refresh fails (including HTTP refusal, unavailable
transport or invalid JSON/status shape), Settings discards the previous status,
unmounts capability-gated panels and withdraws shared Settings capability links.
It keeps the existing safe General fallback and explains that access is unknown,
not that permission was denied or authentication disabled. Explicit Retry only
checks status again; it does not change permissions or repeat a mutation.
Pending Retry keeps withdrawn navigation hidden until the new check succeeds.

Status reads are deduplicated, cancellable and not automatically retried. Panel
disposal cancels the read and prevents late status from restoring local or shared
capabilities. A failed check does not reset the separate read-only/demo policy to
permissive defaults. Successful checks still use the served capabilities and
existing navigation rules, with no backend or authentication-policy change.
Normal `useSettingsAccess.refresh` and existing access/navigation tests exercise
failure, recovery, pending same-reader preservation and disposal. Actual-App
browser proof covers the password-dialog close producer, failed check, safe
fallback and read-only retry at desktop and narrow widths; it is not original
administrator, IdP or installed recovery.

### Role administration belongs to the current reader

The existing Roles screen binds its accepted role inventory, unsaved permissions,
editor, deletion confirmation and local action feedback to the selected
organisation, authenticated principal and explicit Roles capability. Losing any
of them, losing RBAC or disposing the panel aborts outstanding requests and
withdraws that state. Returning to the same organisation or role ID does not
readmit an earlier response. Obsolete successes, refusals and completions cannot
replace current data, finish a newer loading state, refetch or announce an old
role name to the next reader.

Reads and writes use the existing API client with an expected organisation,
cancellation signal and automatic retries disabled. Only accepted, structurally
valid inventory enables actions. An unread or malformed response is unavailable,
not an empty role list, and its inline Retry performs only a read. Built-in and
obsolete row objects remain uneditable. Save and delete are serialised; deletion
requires the current in-page confirmation, which is withdrawn on context loss.
A definite request/permission/validation rejection preserves the live draft or
deletion confirmation with fixed inline feedback. A missing response, timeout,
server error or unreadable success leaves the result unconfirmed: the old
inventory, editor and confirmation withdraw, further writes remain disabled,
and a focused notice offers an explicit read-only saved-role check. Failed or
malformed reads keep that uncertainty; only a current, valid inventory restores
actions, without replaying a write or claiming that it was rolled back. The
notice and its role name withdraw with their reader. Closing an editor erases
its draft. Saved permission strings outside the editor's shortcut
list remain visible and unchanged unless explicitly edited. Success feedback
belongs to this panel rather than a global identity-bearing notification. The
containing Settings renderer reads optional current entry props rather than
retaining a conditional accessor after a panel is withdrawn. Revocation keeps
the existing safe navigation fallback usable instead of raising the route error
boundary; a same-reader status refresh does not remount the panel or lose its
draft. Backend authorisation, endpoints and permission semantics remain unchanged.

The role list keeps every saved `action:resource` permission visible without an
editor, hover, expansion or horizontal scrolling at phone widths, including
built-in roles that cannot be edited. Phones place the complete list beneath
its role identity; desktop keeps the Permissions column. Wildcards and saved
strings beyond the editor shortcuts remain exact, long identities and grants
wrap, and an accepted empty permission list says "No permissions" for that
role, not that its users have no access. Identity, description, built-in
read-only distinction and edit/delete controls remain available alongside the
grants. The existing inventory-withdrawal boundary covers both projections.
Registered RBAC panel tests cover the complete saved list and empty state;
comparable desktop/narrow browser proof checks actual visibility, wrapping,
all row controls and unchanged saved values through the editor.

Normal `RolesReaderLifetime`, RBAC API, paywall and registry tests cover
read/write races, revoked authority, licence loss, disposal, stale row IDs,
malformed reads, exact request binding, definite rejections and unconfirmed
create/update/delete recovery. Browser proof
exercises actual App/Settings/Role consumers at desktop and narrow widths using
safe synthetic HTTP producers; it is not installed administrator or IdP recovery.

While the Roles inventory GET is pending, **Restart role check** is available
to the admitted reader. It replaces only that read in the same context.
The old request is cancelled and cannot publish data, clear an unconfirmed
change or settle the replacement. Only a complete current read enables
edits; the restart never resubmits a save or deletion. The loading row
keeps a visible status, and restart keeps focus at the Roles inventory.
A settling read moves focus there only if its disappearing restart button
still has focus. `RolesRecoveryFocus.transport.test.tsx` checks replacement,
failed and obsolete responses, write counts and keyboard recovery.

New Role checks the normalized draft ID against the exact IDs in this reader's
accepted inventory, including built-in roles. A collision keeps the inventory and
draft intact, names the normalized Role ID and focuses the existing inline editor
error. No request or CSRF preparation starts; changing the draft
ID clears that local error. Distinct saved IDs are not case-folded together.
Editing remains a separate action for the selected saved role. This check does
not establish server-side uniqueness or cover another writer after the read.
`RolesSubmission.transport.test.tsx` verifies custom and built-in collisions,
exact-case identity, correction and unchanged explicit update through the real
request client. `RBACPaywallPanels.test.tsx` verifies that the error and draft
retire on reader change. Matched desktop and phone browser proof covers the
form and its transport using a synthetic inventory; no permission evaluation
changes.

The server refuses the same collision for a writer that got there after the
read. When it answers `role_exists` or `invalid_role_id`, the editor keeps the
draft and `getRolesSaveErrorMessage` in
`frontend-modern/src/utils/rbacPresentation.ts` names what to change, in Pulse's
own words, never the server's text. Any other rejection keeps the general save
message. `rbacPresentation.test.ts` covers the three messages.


### Overview creates and deletes self-hosted organizations

`OrganizationOverviewLifecycleSection.tsx` offers Create organization to
instance administrators signed in as a person. `POST /api/orgs` still admits any
signed-in person within the ownership limit. It offers Delete organization to an owner or admin of a non-default organization. It
offers neither in hosted workspaces, read-only sessions or API-token sessions.
Requests carry the selected organization and are never retried. The section sits
outside the saved-details read, because a successful create refreshes that read
and must not close its own result. Delete needs the typed display name and says
what is lost. Both emit `organizations_changed`. The shell owns selection: it
selects a listed organization after a delete, and handles
`organization_selection_requested` after a create. Overview names a suspension
instead of reporting a generic read failure.

Selecting another organization asks first when a mounted unsaved-changes guard
would lose edits. System settings drafts are not organization-scoped and do not
ask. Availability checks and Actions discard the previous organization's rows on
`org_switched`. Because all tabs share one organization cookie, WebSocket and
EventSource connections claim it immediately before connecting, and a WebSocket
whose welcome names another organization is closed before its data is shown. A
selected organization that no longer exists makes the shell read the list again.

### Overview reads and name changes belong to the selected organization

Overview clears its accepted metadata, member list and unsaved name when a
selection, current user, presentation gate or lifetime changes. All reads carry
one cancellation signal and the expected organization through the existing
session-preferred API client, with automatic retries disabled. Only the current
read generation may publish a matching organization and a complete member list;
a late success, failure or completion cannot replace a newer selection or end
its loading state. Overview uses the normalized member array already returned
in the authorized organization detail, so the name, member count, roles and
existing rename gate ordinarily describe the same saved read. There is no
parallel request for the same members. If detail omits the member field (the
server omits an empty array), Overview requests the dedicated member list with
the same org binding and cancellation signal before showing the panel. A
malformed field or row is not an omitted list. A required read that fails is an
inline unavailable state, never an empty member list, and offers an explicit
read-only reload. If either read stalls, **Restart details check** names the
selected organization and replaces the entire current read with fresh GETs
under the same scope. The prior request is canceled; a late success or failure
cannot finish the replacement or show stale details. A switch, hidden surface
or pending name change cannot be turned into a restart by clicking an old
control. The server routes and their authorization are unchanged.

Renaming requires the current accepted snapshot, owner/admin authority and a
non-read-only session. Dispatch binds the exact organization even across a CSRF
wait and permits only one current write, without automatic write retries. A
withdrawn or disposed completion cannot change data or notify a later selection.
An unconfirmed write clears the editable snapshot and requires a saved read;
reload does not repeat the rename. Successful writes notify the existing
organization-change bus and refresh the saved snapshot. Normal-suite Overview,
OrganizationReadLifetimes and organization-client tests cover those boundaries.
`OrganizationOverviewKeyboard.transport.test.tsx` also covers the single
authorized request, malformed member rows, distinguishing omitted/unread from
verified empty, and rejecting a fallback completion after a workspace switch.
It also exercises restarting either read, obsolete completions and controls,
and readback after an unconfirmed rename without sending another write.
Desktop/narrow browser proof exercises the actual panels and API client with
safe HTTP fixtures, not an installed tenant or SSO recovery claim.


### Saved permissions belong to one open user-access dialog

User Access displays only an admitted saved-permissions read for the principal
currently being managed. Opening or closing a dialog invalidates earlier reads,
including earlier reads for the same principal; an obsolete success, failure or
completion cannot replace data or finish loading in a newer dialog. Disposal
and loss of the existing RBAC capability invalidate the pending read too.
Pending or failed reads never retain another user's permission badges or
claim that the selected user has no access. A persistent, fixed-text failure
notice offers an explicit read-only retry that preserves unsaved role selections
and permits at most one current read. A stalled read can be restarted for the
same open principal and organization: the replacement retires and aborts its
predecessor, and a late success or failure cannot change the replacement's
result or loading state. Restart stays outside the busy result region; both
controls move focus to that region on activation without moving it again on
completion. Neither reloads the role choices or retries a role update or removal.

The saved-permissions section is not a simulation of unsaved role choices.
Only an accepted empty response describes empty saved permissions; it does not
predict access after save. Normal-suite `RBACPaywallPanels.test.tsx` covers
cross-user and same-user reopen races, loading and failure, explicit retry,
draft preservation, accepted empty results and unchanged exact-principal writes.
`UserAccessPermissionRecovery.transport.test.tsx` covers the stalled read and
its restart, including late results, organization withdrawal and save interlocks.
Desktop and narrow browser proof exercises the real User Access route and API
client with safe HTTP fixtures. Backend authorization and the existing RBAC
gate remain the authority; a successful read grants no write capability.

A member test announces and reveals its result beside that exact member rather
than leaving feedback in the off-screen global footer. The normal primary
Test connection result stays in the footer; both remain endpoint-qualified
and do not update background or agent health. The member-section test and
browser interaction proof check the locally scoped live result.

### Proxmox endpoint trust in the existing connection editor

The primary SSL fingerprint edits only its authority/base path. Each peer shows
the server-projected `tlsEndpoint`, its own effective pin and, when applicable,
unknown first-use state. A deliberate peer edit or CA-validation action submits
only that endpoint; unchanged members are not cleared or assigned the primary
pin. Explicit CA validation keeps Verify SSL enabled. Unknown first-use policy
is not described as saved CA validation.

Single-endpoint tests use stored credentials and optional draft TLS choices,
not unsaved addresses or credentials. They do not save trust, mark background
or agent health recovered, or claim other endpoints were tested. Draft edits
invalidate earlier results, including a pending result from an older draft.
After a successful trust save the configured-node owner reads back the actual
server policy before reopening; write-only trust payloads are not cached as
configuration. Disabled collection scope and secrets remain unchanged.

Normal `nodeModalModel`, `useNodeModalState.connectionTest` and
`NodeModalClusterMembersSection` tests cover partial trust submission, explicit
empty choices, unknown members, saved-credential probes and stale-result
invalidation. Desktop/narrow browser proof consumes actual source-produced
node and probe responses through `NodeCredentialSlot` and the configured-node
state owner. These fixtures do not establish native IdP, agent or appliance
recovery.

Own organization role/share semantics and the canonical settings surfaces that
let users review organization metadata, manage membership, assign roles, and
create, review, and approve cross-organization shares.

## Canonical Files

1a. `docs/RBAC.md`
1b. `frontend-modern/public/docs/RBAC.md`
1. `frontend-modern/src/api/orgs.ts`
2. `frontend-modern/src/api/rbac.ts`
3. `frontend-modern/src/components/Settings/OrganizationAccessLoadingState.tsx`
4. `frontend-modern/src/components/Settings/OrganizationAccessManagementSection.tsx`
5. `frontend-modern/src/components/Settings/OrganizationAccessInvitationsSection.tsx`
6. `frontend-modern/src/components/Settings/OrganizationAccessMembersSection.tsx`
7. `frontend-modern/src/components/Settings/OrganizationAccessPanel.tsx`
8. `frontend-modern/src/components/Settings/OrganizationIncomingSharesSection.tsx`
9. `frontend-modern/src/components/Settings/OrganizationOutgoingSharesSection.tsx`
10. `frontend-modern/src/components/Settings/OrganizationOverviewDetailsSection.tsx`
11. `frontend-modern/src/components/Settings/OrganizationOverviewLoadingState.tsx`
12. `frontend-modern/src/components/Settings/OrganizationOverviewLifecycleSection.tsx` and `frontend-modern/src/components/Settings/OrganizationOverviewMembersSection.tsx`
13. `frontend-modern/src/components/Settings/OrganizationOverviewPanel.tsx`
14. `frontend-modern/src/components/Settings/OrganizationSharingCreateSection.tsx`
15. `frontend-modern/src/components/Settings/OrganizationSharingLoadingState.tsx`
16. `frontend-modern/src/components/Settings/OrganizationSharingPanel.tsx`
17. `frontend-modern/src/components/Settings/RBACFeatureGateSection.tsx`
18. `frontend-modern/src/components/Settings/RolesEditorDialog.tsx`
19. `frontend-modern/src/components/Settings/RolesPanel.tsx`
20. `frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx`
21. `frontend-modern/src/components/Settings/useOrganizationAccessPanelState.ts`
22. `frontend-modern/src/components/Settings/useOrganizationOverviewPanelState.ts`
23. `frontend-modern/src/components/Settings/useOrganizationSharingPanelState.ts`
24. `frontend-modern/src/components/Settings/UserAssignmentsDialog.tsx`
25. `frontend-modern/src/components/Settings/UserAssignmentsPanel.tsx`
26. `frontend-modern/src/components/Settings/useRBACFeatureGateState.ts`
27. `frontend-modern/src/components/Settings/useRolesPanelState.ts`
28. `frontend-modern/src/components/Settings/useUserAssignmentsPanelState.ts`
29. `frontend-modern/src/utils/organizationRolePresentation.ts`
30. `frontend-modern/src/utils/organizationSettingsPresentation.ts`
31. `frontend-modern/src/utils/orgUtils.ts`
32. `frontend-modern/src/types/rbac.ts`
33. `frontend-modern/src/utils/rbacPresentation.ts`
34. `internal/api/access_control_handlers.go`
35. `internal/api/enterprise_extension_rbac_admin.go`
36. `internal/api/org_handlers.go`
37. `internal/api/org_lifecycle_handlers.go`
38. `internal/models/organization.go`

## Shared Boundaries

Organisation overview, access and sharing use the authenticated currentUsername for owner/member comparisons, including local sessions scoped to a non-default organisation. They must not infer the current principal from the privileged configured-administrator field when currentUsername is present. Existing owner/admin membership checks and server-side enforcement remain authoritative.

The User Access editor owns the selected principal's saved-permissions read
independently of the role draft and the directory. An explicit restart replaces
only that read within the current organization and editor. Its response is
descriptive, not admission for a role update.

1. `frontend-modern/src/api/orgs.ts` shared with `api-contracts`: the organization frontend client is both an organization settings control surface and a canonical API payload contract boundary.
2. `frontend-modern/src/api/rbac.ts` shared with `api-contracts`: the RBAC frontend client is both an organization settings control surface and a canonical API payload contract boundary.
3. `internal/api/access_control_handlers.go` shared with `api-contracts`: RBAC role and user-assignment handlers are both an organization settings control surface and a canonical API payload contract boundary.
4. `internal/api/enterprise_extension_rbac_admin.go` shared with `api-contracts`: RBAC admin extension endpoints are both an organization settings control surface and a canonical API payload contract boundary.
5. `internal/api/org_handlers.go` shared with `api-contracts`: organization management handlers are both an organization settings control surface and a canonical API payload contract boundary.
6. `internal/api/org_lifecycle_handlers.go` shared with `api-contracts`: organization lifecycle handlers are both an organization settings control surface and a canonical API payload contract boundary.

## Extension Points

1. Add or change organization role and share semantics through `internal/models/organization.go`
2. Add or change organization access, overview, sharing, RBAC feature-gating, role-management, or user-assignment presentation through `frontend-modern/src/components/Settings/OrganizationAccessPanel.tsx`, `frontend-modern/src/components/Settings/OrganizationAccessLoadingState.tsx`, `frontend-modern/src/components/Settings/OrganizationAccessManagementSection.tsx`, `frontend-modern/src/components/Settings/OrganizationAccessInvitationsSection.tsx`, `frontend-modern/src/components/Settings/OrganizationAccessMembersSection.tsx`, `frontend-modern/src/components/Settings/OrganizationOverviewPanel.tsx`, `frontend-modern/src/components/Settings/OrganizationOverviewLoadingState.tsx`, `frontend-modern/src/components/Settings/OrganizationOverviewDetailsSection.tsx`, `frontend-modern/src/components/Settings/OrganizationOverviewMembersSection.tsx`, `frontend-modern/src/components/Settings/OrganizationSharingPanel.tsx`, `frontend-modern/src/components/Settings/OrganizationSharingCreateSection.tsx`, `frontend-modern/src/components/Settings/OrganizationSharingLoadingState.tsx`, `frontend-modern/src/components/Settings/OrganizationOutgoingSharesSection.tsx`, `frontend-modern/src/components/Settings/OrganizationIncomingSharesSection.tsx`, `frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx`, `frontend-modern/src/components/Settings/useOrganizationAccessPanelState.ts`, `frontend-modern/src/components/Settings/useOrganizationOverviewPanelState.ts`, `frontend-modern/src/components/Settings/useOrganizationSharingPanelState.ts`, `frontend-modern/src/components/Settings/RBACFeatureGateSection.tsx`, `frontend-modern/src/components/Settings/RolesPanel.tsx`, `frontend-modern/src/components/Settings/RolesEditorDialog.tsx`, `frontend-modern/src/components/Settings/useRBACFeatureGateState.ts`, `frontend-modern/src/components/Settings/useRolesPanelState.ts`, `frontend-modern/src/components/Settings/UserAssignmentsPanel.tsx`, `frontend-modern/src/components/Settings/UserAssignmentsDialog.tsx`, and `frontend-modern/src/components/Settings/useUserAssignmentsPanelState.ts`
   Organization and RBAC tables may own their rows, columns, action cells, and
   domain copy, but their table scroll shell and embedded-frame treatment must
   come from `frontend-primitives` through `PulseDataGrid`/`Table`; do not add
   organization-local `overflow-x-auto`, negative-margin, or side-border
   compensation around grids.
   Their phone projection must keep the identity, current access/state, and
   available row action needed for an immediate decision. Added/requested
   timestamps and other secondary review metadata are desktop detail columns;
   actual role grants are decision information and remain visible on phones. Do
   not squeeze these decision fields into an unreadable six-column phone grid.
   Organization role and share-status badges follow the same primitive
   boundary: role/status semantics remain organization-owned, but visible badge
   shell, tone vocabulary, and label rendering must compose
   `OrganizationRoleBadge` / `OrganizationShareStatusBadge` over the shared
   `MetadataBadge` primitive instead of using `roleBadgeClass`,
   `statusBadgeClass`, or local pill span classes in each section.
3. Route organization and RBAC frontend transport changes through `frontend-modern/src/api/orgs.ts`, `frontend-modern/src/api/rbac.ts`, `frontend-modern/src/types/rbac.ts`, and `frontend-modern/src/utils/rbacPresentation.ts`
4. Keep backend organization management and lifecycle handlers aligned through `internal/api/org_handlers.go` and `internal/api/org_lifecycle_handlers.go`
   Organization resource shares may reference the canonical Docker / Podman
   and Kubernetes inventory resource types exposed by `/api/resources`, but the
   organization layer only validates the bounded resource-type vocabulary. It
   must not reinterpret a Docker image/volume/network/task/Swarm-node/Swarm
   secret/Swarm config row or Kubernetes
   Service/controller/storage/networking/config/event row, including
   ReplicaSets, EndpointSlices, NetworkPolicies, StorageClasses, ConfigMaps,
   Secrets, ServiceAccounts, Roles, ClusterRoles, RoleBindings,
   ClusterRoleBindings, ResourceQuotas, LimitRanges, PodDisruptionBudgets, or
   HorizontalPodAutoscalers, as a broader organization role, agent enrollment
   authority, secret-sharing channel, config-sharing channel, or command
   capability.
5. Keep RBAC role, assignment, and admin recovery transport aligned through `internal/api/access_control_handlers.go` and `internal/api/enterprise_extension_rbac_admin.go`

### Actions sits in Alerts (23 December 2026)

`docs/RBAC.md` and its shipped copy name the page **Alerts → Actions**
(`/actions`), because Actions no longer has a main tab. Who may open it is
unchanged: the section is listed only for sessions with action-approval access,
and other sessions that open the address still get the access-restricted notice.

## Forbidden Paths

1. Duplicating organization role normalization or badge styling outside the canonical organization presentation helpers and shared organization badge wrappers
2. Reintroducing organization settings copy, validation, or empty-state strings directly inside feature panels instead of the shared organization presentation helpers
3. Letting share-role, RBAC role-assignment, or membership semantics drift between `internal/models/organization.go` and the governed organization settings surfaces

## Completion Obligations

1. Update the organization model, settings surfaces, and proof files together when role/share semantics move
2. Keep organization settings copy and validation inside the canonical organization presentation helpers
3. Keep organization role and share-status badge rendering on `OrganizationRoleBadge` / `OrganizationShareStatusBadge` and the shared metadata-badge registry rules
4. Keep the shared organization and RBAC transport proof routes explicit in `registry.json`; default fallback proof routing is not allowed for this subsystem
5. Update this contract whenever a new organization settings, role-management, or organization-domain helper entry point becomes canonical runtime surface area
6. Keep RBAC feature-gate copy on the organization presentation owner. RBAC
   may describe capability availability on paid self-hosted and hosted plans,
   but must not use Pro-badge titles or local browser upgrade telemetry in
   `RBACFeatureGateSection.tsx` or `useRBACFeatureGateState.ts`.
7. Keep organization overview, access, and sharing loading placeholders on the
   shared `SettingsLoadingSkeleton` primitive. Organization settings owns the
   membership, role, and sharing meaning of those loading surfaces, while
   frontend-primitives owns the skeleton animation, fill tokens, and table/card
   placeholder shells.
8. Keep RBAC role and user-assignment loading indicators on the shared
   `LoadingSpinner` primitive. Organization settings owns RBAC loading
   semantics; frontend-primitives owns spinner size, tone, and accessible
   status behavior.
9. Keep organization overview, invitation, member, share, RBAC role creation,
   role edit/delete row actions, and user-access management actions on the
   shared `Button` / `ActionIconButton` primitives. Organization settings owns
   role, membership, sharing, feature-gate availability, and row-action
   behavior; frontend-primitives owns primary, danger-outline, success-ghost,
   danger-ghost, ghost, accent, danger, focus, disabled, and settings-action
   chrome.
10. Keep role and assignment panels fail closed on store errors: clear stale
    rows, disable mutations, retain a visible retry notice, and do not render
    the normal empty state until a healthy response has been received.

11. Keep the canonical and shipped RBAC guides explicit that SSO
    authentication is identity, not instance-administrator authority. An
    SSO-only deployment must map a trusted IdP group to the built-in `admin`
    role (or retain a configured local administrator); `operator`, `viewer`,
    and unassigned sessions remain non-administrative even when no local
    administrator exists. Preserve this boundary in
    `frontend-modern/src/utils/__tests__/docsLinks.test.ts` together with exact
    canonical/public guide parity.

12. A rejected legacy RBAC import must not destroy the store. The import is
    transactional and leaves the legacy files in place, so a failure leaves the
    database un-migrated rather than half-migrated, which denies access rather
    than granting it. Failing manager construction instead takes the whole org's
    RBAC surface offline including `ResetAdminRole`, the operator's only way
    back, on a conflict an ordinary v5 upgrade can produce. The store therefore
    stays live and records the failure on `SQLiteManager.MigrationError`.
    Management routes still fail closed with `rbac_store_unavailable` through
    the handler manager accessors; recovery reaches the provider directly and is
    deliberately exempt. Regression coverage:
    `TestAdminRecoverySurvivesFailedLegacyRBACMigration` in
    `internal/api/contract_test.go`,
    `TestRBACHandlersReportLegacyMigrationFailure` in
    `internal/api/rbac_handlers_test.go`, and the rejection cases in
    `pkg/auth/sqlite_manager_test.go`.

## Current State

Roles and Users distinguish a missing plan from an existing grant blocked
by `paid_runtime_required`. `useRBACFeatureGateState.ts` reads runtime
capabilities, shows the switch in Plans for a licensed Community install and
keeps the editor disabled until RBAC is available. Hidden commercial sessions
receive neither action. `RBACPaywallPanels.test.tsx` covers both screens.

### External agents holds AI setup (27 December 2026)

`settingsPanelRegistryContext.tsx` renders `AISetupPanel` in the External agents
panel while the `aiSetup` feature is available. Organization panels and their
capability checks are unchanged. A setup key keeps its organization binding, and
instance-wide routes refuse a key bound to another organization.

### AI Service Context settings panel removed (2026-10-11)

`settingsPanelRegistryContext.tsx` and the settings registry no longer carry
the `system-ai-discovery` panel: the AI Service Context page left with AI
Discovery. The `/settings/pulse-intelligence/discovery` path and the legacy
`?tab=system-ai-discovery` value still resolve to Assistant settings, so old
links land on a live page. Organization-scoped settings are unaffected.

This subsystem now sits under the dedicated security, identity, and privacy
lane so role boundaries, organization membership semantics, and cross-org
sharing behavior stay governed as a first-class trust surface.

Organization overview, access, sharing, roles, and user-assignment surfaces had
been sitting outside the governed subsystem map even though they define real
runtime expectations around membership management, least-privilege role
assignment, and cross-organization resource sharing. This contract now makes
that boundary explicit across both the settings surfaces and the shared
organization/RBAC transport files, instead of leaving those runtime paths as
`api-contracts`-only ownership.
Canonical organization role ordering is now part of that owned model as well:
`owner` outranks `admin`, which outranks `editor`, which outranks `viewer`, and
runtime checks must resolve that ordering through shared organization-role
comparison helpers rather than ad hoc equality checks scattered across model
and handler code.
That same hierarchy governs inbound share visibility and organization
management gates: a user may only see or accept a share when their effective
membership role satisfies the share's requested access role, and admin-capable
operations must continue to derive from the canonical role comparator instead
of duplicating owner/admin special cases.
The comparator itself is now part of the owned runtime boundary: helpers such
as `CanUserManage` and any share-filtering logic must route through the shared
organization-role ordering function so viewer/editor/admin/owner semantics stay
identical across model checks, handler authorization, and settings-surface
presentation.
That same canonical comparator now governs live membership transitions too:
promoting or demoting a member must immediately change whether that user can
manage organization settings, and organization listing must not leak non-member
tenants just because another org with the same user exists in the system.
That same owned membership boundary now requires explicit invitation acceptance
for new self-hosted org access. `internal/api/org_handlers.go` may update an
existing member's role immediately, but inviting a new `UserID` must persist a
pending invitation until that same authenticated user accepts it through the
canonical invitation transport. Owner transfer must fail closed unless the
target user is already an accepted member, and the access panel must surface
both the current user's inbox and manager-visible pending invitations through
the dedicated invitation section owner rather than binding membership as soon as
an admin types a username.

Organization list and detail preserve the authorized workspace and its
normalized current members independently of invitation access. The Settings
access panel uses the dedicated manager invitation read and the separate
invitee inbox. If a list entry or detail includes `pendingInvitations`, the
caller must qualify for the dedicated manager read for that same workspace:
the owner or an admin for a named workspace, or an instance administrator for
the managed default workspace. The key is absent for other readers, including
organization-bound API tokens. The default detail's `canManageMembers`
capability and the distinction between a pending invitation and a current
membership are unchanged. A provider client's workspace directory is
subscription-independent and never includes pending invitations. Eligible
managers still read them through the gated detail or invitation route,
without making workspace discovery depend on paid capability resolution.

Incoming share visibility is part of that same boundary as well: a recipient
must only see inbound shares whose requested `accessRole` is satisfied by the
user's effective membership role in the target organization, using the shared
role comparator instead of handler-local owner/admin shortcuts.
Cross-organization sharing itself now follows an explicit target-consent
contract instead of unilateral source-side grant semantics. Creating a share
from one organization must persist a `pending` request, not live access, until
an owner or admin in the target organization accepts it through the canonical
incoming-share transport. Pending incoming shares remain visible only to those
target-org managers, while accepted shares remain visible to members whose
effective role satisfies the share's `accessRole`.
That same contract also governs share mutations after acceptance. Changing an
accepted share's requested `accessRole` must clear the old acceptance metadata
and move the share back to `pending`, so a source org cannot silently widen a
previously approved grant without renewed target-org consent.
Hosted organization membership and billing routes now also follow this owned
semantics boundary: for hosted tenant orgs, `internal/api/org_handlers.go`
must authorize organization operations from the seeded org membership and the
hosted subscription state rather than requiring the self-hosted
`multi_tenant` feature flag. Provisioned hosted workspaces must therefore keep
`org.OwnerUserID` aligned with the authenticated creator when that actor is
known, so organization-owner checks stay consistent across runtime auth and the
settings surfaces. The organization settings panels now also normalize org
scope through `frontend-modern/src/utils/orgScope.ts` instead of carrying
their own `getOrgID() || 'default'` fallbacks, so access, overview, and
sharing views stay aligned with the shared multi-tenant org context contract.
That same membership model separates durable identity from contact metadata:
`OwnerUserID` and member `UserID` are the canonical principal keys when stable
control-plane user IDs exist, while `OwnerEmail` and member `Email` carry
delivery/display email. Email-shaped owner/member IDs remain only as legacy
fallback and migration input, and hosted handoff may canonicalize those records
to stable user IDs without changing the stored role.
Live organization authorization must use strict user-ID checks from
`internal/models/organization.go`: `internal/api/authorization.go`,
`internal/api/org_handlers.go`, `internal/api/cloud_org_admin_auth.go`, and
settings-scope admin checks may authorize only against `OwnerUserID` or member
`UserID`. The legacy email-aware organization helpers remain migration and
delivery compatibility only, so a stable-principal org cannot be entered by a
session whose user string merely matches `OwnerEmail` or member `Email`.
Email-delivery flows that need to mint sessions, including hosted magic links,
must resolve contact email back through this organization model before
authorizing. `internal/models/organization.go` owns the email-to-principal
helper so handlers do not duplicate membership lookup or accidentally bind
sessions to email. A matching owner/member contact email without a stored
`OwnerUserID` or member `UserID` is not a principal; the helper must fail
closed instead of manufacturing a session key from email.
Before that organization lookup can lead to one-time token persistence, the
public hosted magic-link route must first resolve a valid canonical hosted
external URL. Unavailable URL configuration therefore returns the same generic
response for registered and unknown contact emails without touching either
supported token store, while configured URL success still reaches this stable
principal resolver. Stripe completion applies the same ordering before its
best-effort organization-member delivery and must not let an optional URL
failure disturb billing or event idempotency.
If one contact email matches multiple distinct stored principals, the model
must also fail closed instead of selecting a principal by owner/member row
order.
Organization-principal canonicalization may use email only when the stored
owner/member principal is itself legacy email-keyed. A contact email on an
already-stable owner/member must not authorize, replace, or migrate a different
stable subject.
That same org-control surface also treats owner transfer as a re-auth-bound
operation. Existing membership remains a prerequisite for the target user, and
the acting owner must present a fresh browser session minted through the
canonical login flow before `internal/api/org_handlers.go` will promote a new
owner, instead of trusting any still-valid long-lived session cookie.
That same settings surface now also inherits the runtime-versus-commercial
licensing split. Organization settings may consume runtime capability truth
from the shared runtime-capabilities contract, but billing identity and
upgrade posture stay outside this subsystem on the dedicated commercial
surfaces, and any public-demo suppression must come from the shared resolved
`presentationPolicy` rather than settings-local demo checks or billing
entitlement probes.
That resolved policy also governs organization settings discoverability and
bootstrap. `frontend-modern/src/components/Settings/useSettingsAccess.ts`,
`frontend-modern/src/components/Settings/settingsNavCatalog.ts`, and the
owned organization overview/access/sharing panel states must fail closed until
presentation policy resolves, then stay hidden in public-demo posture even if
the hosted runtime still carries a seeded default organization for transport
scope.
The organization sharing surface now also sources resource quick-pick labels
from the shared preferred resource display helper, so governed resources do
not fall back to raw names inside share creation.
Organization share resource-type normalization is API-contract-owned but
organization-settings consumes the resulting allowlist. Native provider
resource types such as TrueNAS `network-share` may be shared only after the
unified-resource and API contracts define them as canonical resource payloads;
organization settings must not invent a local alias or a separate share-only
taxonomy for those resources.
Organization settings empty, unavailable, and load-error states are part of
that same presentation boundary: the shared organization presentation helpers
must describe server capability and settings availability directly, rather than
falling back to generic `feature not available` or transport-style `failed to
load` copy.
The same helper also owns organization action notifications and confirmations:
success and failure messages for renaming, membership changes, and sharing
operations should stay specific and customer-facing, not terse operator jargon
or bare transport wording.
The organization access surface now follows that extracted-owner pattern too:
the panel is the shell, `useOrganizationAccessPanelState.ts` owns the
membership runtime, and the loading, management, and members views each live
in dedicated section owners instead of collapsing API lifecycle, permission
gates, and table rendering into one file.
The organization overview surface now follows that same extracted-owner
pattern: the panel is the shell, `useOrganizationOverviewPanelState.ts` owns
the org/member load and display-name runtime, and the loading, details, and
membership views each live in dedicated section owners instead of mixing
summary cards, form actions, and table rendering into the shell.
The sharing surface now follows the same extracted-owner pattern: the panel is
the shell, `useOrganizationSharingPanelState.ts` owns the API-backed runtime,
and the loading, create, outgoing, and incoming views each live in dedicated
section owners instead of staying collapsed into one file.
That same shell contract now also depends on the shared settings panel registry
context. `frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx`
must pass the effective authenticated username from `SecurityStatus` into the
organization overview, access, and sharing panels so membership-derived owner
and admin actions render consistently for local auth, proxy-auth, and SSO
sessions. Non-organization settings composition, including Pulse Intelligence
panel splits, may share the same registry context only when it does not fork or
reorder that current-user projection for organization overview, access, or
sharing panels.
The RBAC settings area now follows the same extracted-owner pattern as the
other modernized settings surfaces: `RBACFeatureGateSection.tsx` owns the
shared paywall CTA rendering, `useRBACFeatureGateState.ts` owns the shared
license and free-trial runtime, `useRolesPanelState.ts` plus
`RolesEditorDialog.tsx` own the roles runtime split, and
`useUserAssignmentsPanelState.ts` plus `UserAssignmentsDialog.tsx` own the
user-assignment runtime split. `RolesPanel.tsx` and `UserAssignmentsPanel.tsx`
remain the canonical render shells for those governed RBAC surfaces.
The User Access surface must present bounded SSO display-name, email, and
provider metadata ahead of the opaque stable authorization principal while
keeping that principal available for exact operator diagnosis. Search covers
both presentation metadata and the stable principal. User removal requires an
explicit confirmation, calls the canonical deprovision endpoint, and explains
that Pulse revokes assignments and active sessions but does not disable the
upstream IdP account; a later authorized SSO login may recreate the record.
That RBAC gate now also depends on the shared commercial navigation contract:
`RBACFeatureGateSection.tsx` may request the canonical `rbac` destination from
the shared license boundary, but it must render that destination through the
`frontend-primitives` typed upgrade link owner instead of assuming
organization-settings paywalls always leave the app in a new tab.
RBAC paid handoff must stay neutral in ordinary self-hosted settings flows.
Organization settings paywalls may route to explicit plan, activation, recovery,
support, or hosted handoff surfaces where presentation policy allows, but they
must not reintroduce in-app trial-start helpers, trial-specific denial copy, or
lane-local `startProTrial()` branches.
That same RBAC paywall surface now also depends on the runtime-versus-
commercial license split: RBAC enablement must stay on the runtime capability
store, while commercial routing stays on the canonical upgrade destination
helper backed by the shared commercial boundary. Organization settings must
not collapse those concerns back into one payload just because the same
paywall shell renders both, and RBAC feature gates must not start trials
directly.
That same posture split now also fixes RBAC bootstrap ownership.
`frontend-modern/src/components/Settings/useRBACFeatureGateState.ts` may
consume the resolved commercial-posture store for trial and upgrade copy, but
it must not issue its own mount-time `loadCommercialPosture()` read.
Authenticated-shell bootstrap belongs to
`frontend-modern/src/useAppRuntimeState.ts`, with only the governed first-run
setup completion surface allowed to bootstrap posture outside that shell.
RBAC paywall state should not read raw commercial posture fields locally or
offer direct trial-start actions from non-billing feature gates.
Under the free-first self-hosted v6 policy, those RBAC gates must also honor
`presentationPolicy.hideUpgrade`: ordinary self-hosted users should not see
RBAC trial CTAs, hard-sell upgrade copy, or paid-only Roles/Users/Audit
navigation by default. Direct routes may recover to the canonical free
settings surface, and entitled or hosted-mode installs may still render the
governed RBAC surfaces.
The hidden-upgrade posture also applies to locked-card titles and bodies
themselves: RBAC gates may show neutral unavailable-capability copy, but must
not keep `(Pro)`, plan-tier labels, or paid-action wording after the CTA is
suppressed.

Community SSO owns mapping identity-provider groups to the built-in `admin`,
`operator`, and `viewer` roles. That login-time mapping must remain available
without the `rbac` capability; the paid RBAC boundary begins at custom-role
creation and manual user-assignment administration. `docs/RBAC.md` and its
shipped `frontend-modern/public/docs/RBAC.md` mirror must state this boundary
identically, and the docs-links proof must pin both the byte synchronization
and the Community-versus-Pro wording. The same references distinguish shared
health notices for outdated agents and sensor setup from local package
permissions. Reading Infrastructure settings never authorizes an organization
administrator to turn package checks on or off remotely.

Organization Settings is a browser-session administration surface even when
first-run also leaves a generated API token in browser storage. Its API client
must prefer the active session cookie for organization reads, invitations,
membership, sharing, ownership, and billing administration, while preserving
token fallback only when no session exists. Mobile proof must render Overview,
Access, Sharing, and Billing with populated multitenant fixtures at supported
phone widths; hosted Billing Admin requires a real hosted-mode capability
runtime and expanded-row proof rather than being counted through a redirect.

Governed actions now bind the authenticated actor to the request organization
and re-evaluate current membership plus granular plan/approve/execute RBAC at
the lifecycle decision and execution boundaries. No caller-supplied requester,
browser scope shortcut, or detached token can substitute for current tenant
authority. This Phase B1 slice defines the canonical per-action requirement and
supports quorum/separation semantics with durable decision CAS, but it does not
claim provider/MSP delegation, provider inheritance, tenant policy-default UI,
distributed budgets, or multi-actor UI; those remain governed L20 residuals
rather than organization-settings-local policy models.

Patrol Autopilot acknowledgement is tenant-bound backend authority, not an
organization-settings-local consent flag. The persisted actor organization,
activation organization, and evaluated request organization must match; a
self-digesting foreign revocation or activation cannot be attributed to or
activate the victim tenant. Each tenant's atomic AI config owns its history,
while provider/MSP inheritance, delegated acknowledgement, tenant-default UI,
and multi-actor administration remain explicit residual product work.

The RBAC settings transport consumes the security-owned canonical persistence
boundary rather than constructing a settings-local manager.
`internal/api/access_tenant_provider.go` isolates organization databases and
only the default organization may consume v5 file-based migration input.
Role and assignment panels must receive healthy empty collections as `[]`, but
store initialization, migration, and read failures stay visible as
`rbac_store_unavailable`; the settings layer must not reinterpret corruption
as an organization with no roles or users. Local identities and opaque stable
SSO principals are both valid assignment subjects, including principals with
an intentionally empty role set.

The Pulse Intelligence settings panel that hosts Pulse MCP setup is the
External agents panel since 2026-10-22: `settingsPanelRegistryContext.tsx`
registers `AgentIntegrationsPanel` under the `system-ai-agents` tab at
`/settings/pulse-intelligence/agents`, replacing the retired Assistant
settings page. The old `system-ai-assistant` tab id and
`/settings/pulse-intelligence/assistant` path redirect there, so saved links
keep working. Organization-scoped settings ownership, RBAC gating, and the
settings shell's organization presentation rules are unchanged.

### User Access reader lifetime

The existing User Access directory, role choices, saved-permission read, drafts
and removal confirmations belong to one mounted authenticated reader and
organisation. `useUserAssignmentsPanelState.ts` withdraws them on principal,
users-capability, RBAC-entitlement or organisation changes and disposal, aborts
pending requests and rejects obsolete completions even after leaving and
returning to the same context. The next admitted reader loads a fresh directory.
A failed or malformed directory/role list is unknown, not an empty configuration;
Retry is read-only. Only current inventory rows may open a confirmation, and
only one confirmed assignment/removal write may run. No obsolete completion may
announce success, close a new reader's editor or reload old accounts. Server
authorisation, IdP deprovisioning and existing self-modification protection remain
unchanged. Registered reader-lifetime, paywall-panel and RBAC transport tests
cover these rules; synthetic desktop/narrow browser proof is not installed
administrator or native IdP recovery.

User Access action feedback is owned by that same reader, not the global toast
queue: success notices withdraw on context change or a new confirmation, and
definite rejections stay beside the current save/removal controls without
discarding the draft. Directory failure has one persistent read-only Retry notice. Account
principals must not survive an organisation switch in an old notification.
Paired directory/role reads are aborted when their combined read settles so a
failed sibling does not leave an unowned pending request. The registered
reader-lifetime/paywall tests and actual App browser witness cover this bound.

While User Access is reading, an admitted reader can use **Restart loading**
without leaving the panel. It aborts both parts of the old inventory read and
starts one replacement pair in the same authenticated organization. Ordinary
overlapping reads still coalesce. A late result from a replaced request cannot
finish loading, publish rows or clear the warning for an unconfirmed write.
Only a complete valid current pair shows inventory or enables changes; no
role edit or removal is replayed. The existing inventory shape checks live
in the shared RBAC presentation module; a saved role ID need not be present
in the catalogue for the assignment to be readable. The control is not
available before the RBAC gate admits the reader. An explicit restart focuses
the stable User Access region before the control disappears, without moving
focus on response.

`UserAccessInventoryRestart.transport.test.tsx` covers a stalled role read,
replacement/withdrawal, failed read and an unconfirmed write.
`RBACPaywallPanels.test.tsx` verifies capability withdrawal removes the
restart and aborts the pending pair. Desktop and phone browser proof
exercises the actual User Access route, scoped API reads and the existing
recovery and edit controls with synthetic data.

### Unconfirmed user changes require a saved-access check

A lost response, server failure or unreadable success after updating a user's
roles or removing their access does not prove that the server rolled back.
User Access withdraws its accepted directory, role catalogue, saved permissions,
draft and removal confirmation. It neither replays the mutation nor presents
an empty directory. A local, focused warning says the change may already have
been applied and offers **Check saved access**, an explicit read-only refresh.
Only accepted current user and role inventories clear that warning and enable
further changes. Failed or malformed recovery keeps access unknown; concurrent
checks coalesce. Definite client rejections retain their correction path and
the existing self-removal explanation. Reader withdrawal erases the warning
and invalidates late permission, mutation and recovery responses.

`UserAccessReaderLifetime.test.tsx` and `RBACPaywallPanels.test.tsx` cover
committed-but-unconfirmed updates/removals, recovery failure and serialisation,
stale callbacks, delayed reads, definite rejection and consuming-panel focus.
Paired desktop/narrow browser captures exercise the real panel, state, RBAC API
and client with safe HTTP fixtures. This changes no grant, endpoint, entitlement,
authorization or IdP semantics and is not original saved-account recovery.

### User Access search is not directory absence

Only an accepted current directory may supply User Access result counts. An
identity search trims surrounding whitespace and matches the existing display
name, email, provider and stable principal fields case-insensitively. A populated
directory with no matching rows says **No matching users**, reports the visible
and total counts, and offers **Show all users**. Clearing that filter restores
the same accepted rows and keyboard focus to search without another API read or
write. Only a genuinely empty accepted directory shows the first-login/SSO setup
guidance. Pending, failed, unconfirmed or withdrawn readers show neither counts
nor a search-empty recovery action, and retain their existing recovery path.

`RBACPaywallPanels.test.tsx` exercises identity matching, padded/whitespace-only
queries, result counts, local clear/focus, genuine empty state and reader
withdrawal. Existing `UserAccessReaderLifetime.test.tsx` continues to cover
unknown inventories and action authority. Comparable desktop/narrow browser
captures cover the real panel, grid, API client and current-reader state using
safe HTTP fixtures. Search changes no account, role, grant or request authority;
this is not original saved-account or installed recovery.

### User Access requests retain their confirmed context

RBAC directory/role reads, saved-permission reads and user assignment/removal
operations accept client-only `RBACAdminRequestOptions`. User Access supplies an
abort signal, exact expected organisation and `retry: false` to the canonical
API client, including its CSRF preparation boundary. A withdrawn confirmation
must not dispatch into the default or a new organisation or automatically replay
a refusal. Endpoint paths, encoded principal keys, JSON payloads, authentication
and server permission checks are unchanged. `api/__tests__/rbac.test.ts` and
`UserAccessReaderLifetime.test.tsx` pin forwarding and the consuming lifecycle.


### Reporting workspaces belong to the current reader

The existing Data & Reports panel keys its whole workspace, resource-picker
searches and lazy schedule editor to the current organisation, authenticated
principal, non-secret credential hint/sorted scope set, reporting-read admission
and reporting entitlement/readiness. An equal security-status refresh preserves
the reader's drafts. A changed reader withdraws schedules, recipients, selections,
searches, titles and local feedback; restoring access requires fresh reads and
never revives the old editor.

Every reporting request retains its original `expectedOrgID`, abort signal and
`retry: false`. Disposal and current-reader checks suppress late catalog/list/
mutation results, follow-up requests, feedback and downloads, including a response
whose blob finishes after withdrawal. Aborting a client does not undo a server
write or recall an already downloaded file. Backend permission/scope checks,
report generation, scheduled delivery and retention policy are unchanged; the
client fingerprint is not a new authorisation grant or a write-capability promise.

Schedule actions require an accepted current inventory and current row identity,
are mutually excluded, and recheck admission after a confirmation. Failed or
malformed reads are unknown, not an empty schedule directory; Refresh explicitly
retries them. Refused saves retain the editor for deliberate retry, with feedback
inside this reader rather than global toasts or duplicate raw console output.
Registered `ReportingPanel.reader.test.tsx`, `useReportingPanelState.test.ts`,
`ReportingPanel.test.tsx` and `settingsPanelRegistryContext.test.ts` cover lifetime,
late body completion, same-reader refresh, refused-save retry, malformed inventory,
confirmation, route props and existing reporting/delivery behaviour. Actual App
Settings/API-client/browser proof remains required for the consuming surface.

### Default organization in shared-process multi-organization mode

With `PULSE_MULTI_TENANT_ENABLED=true` on a self-hosted (not hosted) runtime,
the default organization is open only to instance administrators and to
explicit members in its `org.json`, loaded strictly. Other signed-in users no
longer reach it by header, cookie or socket. Instance administrators manage
its members from Organization access: an add takes effect at once, members
are viewers, and membership never grants organization management. The first
start in this mode seeds RBAC-assigned users who belong to no other
organization and records `default-org-access-migration.json`. A signed-in
user with no usable organization sees their pending invitations at bootstrap.
Single-tenant and hosted runtimes keep the open default organization.
`TestOrgHandlers_DefaultOrgMembersInSharedMultiOrgMode` and the
`org_access_policy_test.go` suite cover these rules.

Organization admission applies to every verified principal, including local
HTTP Basic credentials that are verified only after tenant admission. The
configured local administrator reaches a tenant organization by header or
cookie only as a member of that organization, whether it presents a session or
Basic credentials, and minting an organization-bound token, reading tenant
configuration or live state, and configuration transfer all follow that rule.
Instance administration still grants the default organization. Configuration
import and export additionally require management of the tenant, not
membership. `basic_tenant_authorization_test.go` and
`TestConfigTransferVerifiedUsersRequireTenantManagement` cover these rules.


### Role permission controls retain their editing position

The existing role editor keeps its indexed action/resource controls mounted
when an immutable permission draft changes. The next Tab remains on the same
rule; removal names identify the current rule number and action/resource,
including duplicates and unknown values. Fixed catalogs use fresh option nodes
from one static renderer, never shared DOM nodes between selects. Unknown values
keep explicit bindings. Normal-suite RolesEditorPermissions and rendered
transport tests cover focused repeated edits, independent options, reindexing,
constraints and saved readback. Actual desktop/narrow Chromium/WebKit proof
retains the same at-a-glance fields and controls.

A controlled production-build comparison measures the original RolesPanel at
6193 gzip bytes and the repaired consumer at 6246 (+53 bytes). Its historical
5418-byte reference allows 6231 at 15%, leaving this accessibility repair 15 bytes
over that cap. The candidate declares a bounded 64-byte reference allowance
(5418 to 5482), not a measured baseline reset. The 15% rule, every other chunk,
total JS/CSS limits and preload/integrity checks remain unchanged. Exact
production validation must pass the resulting 6305-byte RolePanel ceiling. The
prior failed budget results remain evidence; no runtime/auth/API/grant contract
changes and no test timeouts are waived by the allowance.

### Deletion needs a signed-in person (27 December 2026)

Scheduling the deletion of a hosted organization answers an API token with 403 `session_required`.
Organization panels are unchanged. Proof: `TestOrgSoftDeleteRefusesAPITokens`.

### Unsaved organization name is covered by the Settings leave warning (22 December 2026)

`useOrganizationOverviewPanelState.ts` registers the name draft with the shared
Settings leave guard while it differs from the loaded name. Permissions, the
rename request and its failure handling are unchanged.

### Suspension ends open streams (27 December 2026)

`orgOpenRevalidator` in `internal/api/org_access_policy.go` ends live reads (WebSocket,
event streams and live container logs) of an organization that becomes suspended or
pending deletion, for signed-in users and API tokens, within the usual recheck interval.
New requests were already refused. The default organization and finished responses are
unchanged. Proof: `TestSuspendingAnOrganizationEndsItsStreams` in `org_access_policy_test.go`.

### Landing organization first in the list (14 November 2026)

`GET /api/orgs` puts the organization a request naming none would land in first,
so clients without a stored selection open it: a hosted runtime's own workspace,
or the first membership of a user who cannot use the default organization. The
list still filters by the same access policy. On a provider client runtime the
list is readable without a lease; creating, changing and deleting organizations
keep the subscription gate.

### Empty default organization hidden on hosted runtimes (15 November 2026)

On a hosted runtime, `GET /api/orgs` leaves out the default organization for a
user who lands in the `PULSE_TENANT_ID` workspace while the default organization
holds nothing: no configured Proxmox, PBS, PMG, VMware or TrueNAS connection, no
availability target and no infrastructure in its unified read state. Anything
added there keeps it listed, and when the check cannot tell it stays listed. The
organization itself is unchanged and an explicit selection still reaches it.
Self-hosted runtimes and users outside the workspace see the same list as before.

### Single sign-on panel learns when the local form is hidden (25 December 2026)

`frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx` passes
`localLoginHidden` to the single sign-on panel: the local form is hidden and no sign-in proxy is
configured. Only the panel's warning uses it. Organization panels, their properties and their
capabilities are unchanged.

### Organization pages inside a client workspace (1 January 2027)

Members show their email address when the organization record has one, not the account ID.
In a hosted runtime that has a portal, Access links to the portal instead of offering an
invitation form, because the portal owns membership. Security Overview is hidden in hosted
runtimes, branding is shown only to members who may save it, and the monitoring cadence
card is shown in a hosted runtime only to sessions that can read system settings. Route
checks are unchanged.

Proof: `hostedWorkspaceSettings.test.tsx`.
