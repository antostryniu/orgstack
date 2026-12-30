# orgstack — spec & design decisions

Organization and subscription library for Laravel-Go applications:
multi-tenancy (organizations, members, invites, teams, custom roles) +
subscriptions (plans, quotas, grants) + the small HTTP helpers handlers
need. Distributed via `go get` so fixes ship to every app instead of being
copy-pasted.

Status: **decisions locked.** This file is the contract the implementation
satisfies.

## 0. Goal / non-goals

- Goal: one versioned Go module that any Laravel-Go app installs via
  `Options.Packages`. Security fixes and behavior changes roll out as releases.
- Non-goals: no billing provider integration (manual grants only, provider
  fields stay NULL-able), no frontend pages, no product domains (domain
  objects such as documents or records stay in apps).

## 1. AuthN is the app's, AuthZ is the library's (Option C)

The library **never authenticates, never names a User type, never imports
`app/models`**. It only answers: "may user X do Y in org Z?" — given IDs the
app supplies from its own already-authenticated session.

Why not the alternatives:

- **A — library owns `User` concretely.** Forces byte-identical users on every
  app. The moment one app needs `AvatarURL` or `ExternalID`, you fork the
  library or write invisible columns. Rejected.
- **B — library owns an embeddable `BaseUser`.** Nice for schema reuse, but it
  does not solve the framework constraint: `auth.Session[AppUser]` and
  `auth.Session[OrgstackUser]` are different guards, and
  `auth.User[OrgstackUser](ctx)` **panics** when the app registered its own
  type. Library code still can't touch the user struct. Rejected as a logic
  dependency (may revisit purely as an opt-in schema convenience later).

Consequence: authentication method (password, OAuth provider, magic link, API
token) is irrelevant to the library. The app's guard does its job (password
check or OAuth dance), then passes `user.ID` / `user.Email` into library calls.
Another app can log in however it wants; zero library changes.

The two touchpoints where the library needs something user-shaped are injected
as tiny hooks in `Options`, implemented in ~5 lines per app against the app's
own `User` table:

```go
FindUserByEmail func(ctx context.Context, email string) (int64, bool, error)
CurrentUserID   func(r *web.Request) (int64, bool)
```

## 2. IDs

All IDs are plain `int64` (`orgID`, `userID`, `memberID`, `inviteID`, `teamID`, … — the name carries the meaning, `(ctx, orgID, userID, …)` order is conventional).

## 3. Handlers check permissions, never roles

This is the central authorization rule. What follows is the reasoning, because
it has to hold up under future pressure.

### 3.1 Roles vs permissions

- A **role** is *who someone is*: `"owner"`, `"admin"`, `"member"`, `"editor"`.
  Titles. They get renamed, split, and custom-built per org.
- A **permission** is *what someone may do*: `"member:invite"`,
  `"project:write"`, `"report:read"`. Verbs on resources. Stable.

Gating handlers on roles (`if member.Role == "admin"`) bakes today's org chart
into every endpoint. The failure modes are all ones we've already felt:

1. **Custom roles break every check.** You add `"editor"` with invite rights.
   Every `== "admin" || == "owner"` scattered across handlers, policies, and
   `.tsx` files must be found and extended. Miss one and teachers get a button
   that 403s — or worse, miss a server check and they *don't* get stopped.
2. **Meaning drifts.** "Admin can edit org" becomes "admins plus regional leads
   can edit org." With role checks, that's a rewrite of N call sites. With
   permission checks, it's one edit: add `"org:edit"` to the role definition
   in one place (`DefaultRoles` or the custom-role row). Behavior changes by
   data, not by code.
3. **Owner wildcard lives in one place.** `"*"` ⇒ all permissions is enforced
   inside `MemberHasPermission`. Role-based callers each reimplement (or
   forget) the wildcard, and custom roles silently lose staff powers.
4. **One 404 rule.** Outsiders must read as 404 so org IDs can't be probed.
   `RequirePermission` maps non-members to `auth.DenyAsNotFound()` centrally.
   Hand-rolled role checks return whatever the author remembered — 403s that
   confirm an org exists.

So: **permissions are the only gate in handlers.** Roles are resolved to
permissions inside the library and never compared at the call site.

### 3.2 The two legitimate exceptions (role checks allowed)

- **Owner-only transitions**: granting the owner role, demoting/removing the
  last owner. These are about *rank*, not capability — "only an owner may
  create another owner" can't be expressed as a permission without inventing
  `owner:grant`, which just renames the role check. The library does these
  internally (`HasRole(ctx, orgID, userID, RoleOwner)`); apps never write
  their own.
- **Display labels**: showing "Owner" next to a name in the members list.
  Cosmetic, not a gate. The moment that label starts enabling a button, it
  must become a permission check (see 3.3).

### 3.3 UI gating: explicit booleans, resolved on the server

The component never sees permission strings and never sees roles for access
purposes. The handler resolves each capability to a named boolean and passes
those — `canManageMembers`, `canInviteMembers`, `canManageTeams` — as regular
props. This is the pattern this spec blesses:

```go
// orgstack/orgs/permissions.go — the backbone vocabulary, typed:
type Permission string

const (
    PermMemberRead   Permission = "member:read"
    PermMemberInvite Permission = "member:invite"
    PermMemberManage Permission = "member:manage"
    PermTeamManage   Permission = "team:manage"
    PermOrgEdit      Permission = "org:edit"
)

// app/permissions/permissions.go — the app's own vocabulary, same type:
const PermProjectWrite orgs.Permission = "project:write"

// handler (server — enforced + resolved). One PermissionMap call; its keys
// never leave this function.
perms, err := orgs.PermissionMap(r, org.ID, user.ID)
if err != nil {
    return shared.Fail(r, err)
}
props, err := shared.Page(r, org, inertia.Props{
    "members":              members,
    "availableRoles":       available,
    "canInviteMembers":     perms[orgs.PermMemberInvite],       // constant, not a string
    "canManageMembers":     perms[orgs.PermMemberManage],       // constant, not a string
    "canManageProjects":    perms[permissions.PermProjectWrite], // app's own perm, same pattern
})
```

The mutating side stays strict — booleans are display-only, the POST re-checks:

```go
func Delete(r *web.Request) *web.Response {
    ...
    if err := orgs.RequirePermission(r, org.ID, user.ID, orgs.PermMemberManage); err != nil {
        return shared.Fail(r, err)
    }
    ...
}
```

```tsx
// component (display only — server already enforced)
{canInviteMembers && <InviteButton />}
{canManageMembers && <MemberRowActions ... />}
```

I considered the alternative — passing the whole capability map as a `can`
object keyed by permission string (`can["member:invite"]`) — and rejected it:
it couples every component to the permission-string vocabulary, so renaming a
permission or splitting one perm into two becomes a frontend-wide hunt. With
explicit booleans, the permission strings live in exactly one layer (the
handler, next to the `RequirePermission` call that enforces them) and the
component speaks UI language (`canInviteMembers`). Renaming a permission
touches handlers only; rewording UI touches components only.

Either spelling is fine — one `PermissionMap` call or per-capability
`MemberHasPermission` calls — as long as the props that
cross to the client are named booleans.

Why booleans-from-permissions, and not "pass the role, let the component
decide": a common residue is a shared page helper computing `isStaff = role
== owner || role == admin` and shipping raw `role` inside `nav`. That is
the tech debt this rule retires:

- **Custom roles break it on day one.** An `"editor"` role with
  `member:manage` gets `isStaff: false` and a UI that hides working buttons —
  or, if someone "fixes" it by widening the check, a second role-comparison
  scattered somewhere else. Permission-derived booleans handle the editor
  with zero changes.
- **Role-based UI + permission-based server is a guaranteed drift pair.**
  Buttons appear for actions that 403, or hide actions the user actually has.
  Deriving both from the same permission set makes drift structurally
  impossible.
- **Frontend is untrusted anyway.** The booleans are a rendering hint; the
  POST handler re-checks `RequirePermission`. A stale/tampered prop fails
  closed. Code-review rule: a mutation without a matching `RequirePermission`
  is a bug, no matter what the component shows.
- **Granularity is free.** Flipping one permission in one role definition
  moves the button for exactly the right users. No component edits.

Practical rules:

1. New feature ⇒ new permission constant (app-owned `Permission` values live
   in one file per app, e.g. `app/permissions/permissions.go`); handler
   enforces it and exposes one named boolean per surface that needs it.
2. New role (custom) ⇒ compose existing permissions, never add handler or
   component code.
3. Booleans are display-only; every mutating handler still calls
   `RequirePermission` (or `subs.RequireFeature` for plan gates).
4. Never serialize `member.Role` into props for gating. Labels only (§3.4).
5. `isStaff`-style role comparisons in shared page scaffolding get replaced
   by the specific booleans each page needs — or deleted where no page uses
   them.

### 3.4 Role labels: one app-level helper, and yes, that's enough

Displaying a localized role name next to a member is a pure presentation
concern: role string in, localized label out, no authorization involved.
The shape — `resources/js/lib/role-labels.ts` with a `LABELS` record, a
`roleLabel(role)` lookup with raw-name fallback, and `roleItems(roles)` for
select inputs — is exactly right, and one such helper per app is sufficient:

```ts
const LABELS: Record<string, string> = { owner: 'Owner', admin: 'Staff', member: 'Member' };
export function roleLabel(role: string): string { return LABELS[role] ?? role; }
```

Why it's enough, and why it lives in the app (not the library):

- **Fallback covers customs for free.** Unknown roles (any custom role an org
  invents) render as their raw name — never blank, never a crash. Add a nicer
  label when you care, ignore it when you don't.
- **Options come from the server.** The members page already receives
  `availableRoles` (from `AvailableRoles`, built-ins + that org's customs);
  `roleItems(availableRoles)` builds the invite/change-role selects with zero
  hardcoded lists. New custom role ⇒ appears in selects automatically.
- **Translations are per-app.** One app labels `admin` "Staff", another
  "Manager"; both are right for their users. A library-owned label map
  would be wrong for at least one app, and a library translation framework
  is scope creep. One file per app, owned by the people who write the
  product's copy.
- **It can't leak.** The helper only formats strings the server already sent
  for display; it grants nothing. All client call sites (`roleLabel(m.role)`,
  badges, layout headers) stay presentation-only by construction.

One cleanup the migration should do: stop shipping raw `role` inside
`nav` for gating purposes. `nav` keeps `organization / organizations / user`;
any page that needs "am I staff-ish here" gets its explicit booleans instead.

### 3.5 Ordering: membership → permission → plan

Every gated handler applies gates in this order, so each failure mode reads
correctly:

1. `RequireMember` / middleware — outsider ⇒ 404 (existence hidden).
2. `RequirePermission` — member without the capability ⇒ deny.
3. `subs.RequireFeature` / `AllowsUsage` — capable member on a plan without
   the feature ⇒ "upgrade" deny.

## 4. Roles, custom roles, multi-role

- `type Role string` with `RoleOwner / RoleAdmin / RoleMember` constants.
  Custom roles are any other lowercase value, stored per-org in
  `organization_roles` with their `[]Permission`. `CreateCustomRole` rejects
  overriding a built-in name.
- `DefaultRoles map[Role][]Permission` is the code source of truth for
  built-ins (overridable via `Options`); the DB holds only customs.
  `GetRolePermissions` checks the map first, then the table.
- `Permission` is an **open string vocabulary**. The library ships the five
  backbone constants (`member:read/invite/manage`, `team:manage`, `org:edit`)
  and never validates against a closed set — apps define their own
  (`"project:write"`) and `CreateCustomRole` accepts them.
- **Multi-role is designed for, not built.** v0.1 keeps the single `role`
  column (verbatim migration, zero migration risk). Because callers only use
  `MemberHasPermission` / `RequirePermission` / `PermissionMap`, a future
  `organization_member_roles` join table changes those three implementations
  (union the sets) with an empty handler diff. `HasRole` is documented as
  lifecycle-only (owner guards), and `UpdateMemberRole` is renamed
  `SetMemberRole` to leave room for future `Add/RemoveMemberRole` siblings.

## 5. API surface (no blessed wrappers)

The library exposes exactly one authorization primitive; the old
`ManageOrganization / ManageMembers / InviteMembers / ManageTeams` wrappers
do **not** move over (they imply a closed set — see §3). Apps write their own
3-line abilities in `app/policies/` over the primitive:

```go
func MemberHasPermission(ctx context.Context, orgID, userID int64, p Permission) (bool, error)
func RequirePermission(ctx context.Context, orgID, userID int64, p Permission) error
```

Plus the existing domain surface, retyped to `(ctx, orgID, userID, …)` with no
`*User` / `*Organization` params. Every function that acts for a caller
takes that caller's user ID and enforces its own permission check, so a
handler cannot forget the gate: team functions on `team:manage`, invite
cancel on `member:invite`, custom roles on `member:manage`. Actor checks run
before target or role validation, so outsiders learn nothing from error
differences. The only actorless paths are creation (`CreateOrganization`,
`ProvisionOrganization`), hygiene (`PruneExpiredInvitations`), and the
trusted-operator `subs` grants — each documented where it lives:
`FindMember`, `RequireMember`,
`TeamInOrg` / `InviteInOrg` / `MemberInOrg` (cross-tenant 404s),
`CreateOrganization`, `CreatePersonalOrganization`, `ProvisionOrganization`,
`InviteMember` / `ResendInvitation` / `RejectInvitation` / `AcceptInvitation`
(+ `HashInviteToken`, `LookupInviteByTokenHash` for pre-create `?invite=`
validation) / `CancelInvitation` / `PruneExpiredInvitations`,
`SetMemberRole`, `AddMember`, `RemoveMember`, `LeaveOrganization`
(last-owner guards throughout), `CreateTeam` / `UpdateTeam` /
`Add/RemoveTeamMember` / `DeleteTeam`, `ListTeams` / `ListTeamMembers` /
`ListUserTeams`, `CreateCustomRole` / `UpdateCustomRole` /
`DeleteCustomRole`, `CreateOrganization` / `UpdateOrganization` /
`GetOrganization` / `DeleteOrganization` / `CreatePersonalOrganization` /
`ProvisionOrganization`, `AvailableRoles`, `GetRolePermissions`, `PermissionMap` (server-side batch fetch
for §3.3 booleans — its keys never cross to the client),
`CountMembers` / `PendingInviteCount` / `RemainingSeats`, and the `subs`
surface (`CurrentSubscription`, `CurrentPlan`, `List`, `Quota`, `HasFeature`,
`AllowsUsage`, `RequireFeature`, `Grant`, `Cancel`, `Catalog` value type
replacing the `Plans` global).

## 6. Models & schema ownership

- Library owns its tables and their structs: `organizations`,
  `organization_members`, `organization_invitations`, `teams`, `team_members`,
  `organization_roles`, `subscriptions` (+ the partial unique index
  `subscriptions_one_active_per_org`). Migrations move with the code and run
  under their existing timestamp names (never rename a shipped migration).
- App owns `users` and stays the only importer of it. `organization_members`
  keeps `(organization_id, user_id)` with **no email column** — invitations
  carry `email` (the invitee has no account yet), memberships never do.
- Dropped in the move: the `belongs_to User` preload on `Member` (it named the
  app's type). The app composes member+user display data itself in a ~10-line
  helper (README recipe).

## 7. Package wiring

`orgstack.New(Options{…})` implements `laravel.Package`; `Register` contributes
`Migrations`, `Commands` (`orgs:provision`, `subs:grant`, `prune:invitations`),
`Schedule` (daily prune), `Features` (all five org flags — signup,
creation, personal workspaces, onboarding, per-org pilots), and the
`Organization` middleware *type* (the app still wraps its own route group —
URLs are product). `Options` carries `Plans` catalog, `DefaultPlan`,
`DefaultRoles` override, `InviteTTL`, and the two user hooks from §1. Truly
product-specific flags (unrelated to orgs) stay in the app, appended to
`Options.Features`. `migrations.All` /
`commands.All` stay exported for a manual-wiring trial (e.g. a compile
check with a `replace` directive).

## 8. Security fixes baked into the extraction

1. `AcceptInvitation` re-checks `RemainingSeats` inside the accept txn
   (invite-time check alone allows quota bypass); already-member case excluded.
2. `ErrInvitationEmailMismatch` maps to 404 at the helper boundary; callers
   return 404 for unknown/used/expired/mismatched tokens alike.
3. `RequireMember` + `TeamInOrg` / `InviteInOrg` / `MemberInOrg` exported and
   documented; target-user membership checks use them (the cross-tenant
   add-member call site itself stays an app fix).
4. Plan/history/seat reads document "needs `org:edit` (or explicit decision)"
   — enforced via `RequirePermission` at call sites, not inside plan getters.
5. `HasPermission` `"*"` owner semantics centralized in
   `MemberHasPermission` so custom roles can't silently lose staff powers.
6. `LookupInviteByTokenHash` / `HashInviteToken` exposed so registration can
   validate `?invite=` before `User` creation.
