# orgstack

Organization, membership, and subscription library for Laravel-Go
applications: multi-tenancy (organizations, members, invites, teams,
custom roles) and subscriptions (plans, quotas, grants), plus the HTTP
error helpers handlers need.

Install once via `go get` instead of copy-pasting the same org system into
every app. Design contract lives in
[`docs/spec.md`](docs/spec.md) — read it before reaching for a new API:

- **AuthN is the app's, AuthZ is the library's.** The library never names
  your `User` type and works identically under password, OAuth, or any
  future login. It authorizes already-authenticated IDs.
- **IDs are plain `int64`.** `(ctx, orgID, userID, …)` order is conventional.
- **Handlers gate on permissions, never roles**, and resolve named booleans
  (`canManageMembers`) for components. Permission strings never cross to
  the client.

## Install

```sh
go get github.com/antostryniu/orgstack@latest
```

Requires `go.laravel.com v0.7.0`, go 1.27. Released under the MIT license
(see [`LICENSE`](LICENSE)).

## Wiring

```go
// bootstrap/app.go
import "github.com/antostryniu/orgstack"

func Options() laravel.Options {
    return laravel.Options{
        Packages: []laravel.Package{
            orgstack.New(orgstack.Options{
                Plans:       products.Plans, // your catalog, moved verbatim
                DefaultPlan: "free",
                // DefaultRoles: nil keeps the library defaults.
                // InviteTTL:    zero keeps 7 days.
                FindUserByEmail: users.FindIDByEmail, // ~5 lines, see below
                CurrentUserID:   users.CurrentID,     // ~5 lines, see below
            }),
        },
        // ...your routes, middleware, migrations, commands, features
    }
}
```

The package registers: `Migrations` (org + subscription tables),
`Commands` (`orgs:provision`, `subs:grant`, `prune:invitations`),
`Schedule` (daily prune), and `Features` (`public_signup`,
`org_create`, `org_personal_create`, `owner_onboarding`, `ai_reports`). Routes and
middleware stay in the app — URLs are product; wrap your org routes with the
middleware yourself:

```go
route.Middleware(middleware.Organization{
    CurrentUserID: users.CurrentID,
}).Group(func(route *routing.Router) {
    route.Get("/orgs/{org}", organizations.Get).Name("orgs.show")
    ...
})
```

The two hooks (both ~5 lines against your `users` table):

```go
// users/users.go
func FindIDByEmail(ctx context.Context, email string) (int64, bool, error) {
    u, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
    if db.IsNotFound(err) {
        return 0, false, nil
    }
    if err != nil {
        return 0, false, err
    }
    return u.ID, true, nil
}

func CurrentID(r *web.Request) (int64, bool) {
    u := models.CurrentUser(r)
    if u == nil {
        return 0, false
    }
    return u.ID, true
}
```

`FindUserByEmail` feeds the invite duplicate check. Nil skips the check
(inviting a member's email then fails at accept, less friendly). The
middleware needs `CurrentUserID`; `Register` errors without it.

## Handler patterns

Enforce with `RequirePermission`, resolve view booleans with
`PermissionMap` (one round trip), name the permission constant — never a
string:

```go
perms, err := orgs.PermissionMap(r, org.ID, user.ID)
if err != nil {
    return webx.Fail(r, err)
}
props, err := shared.Page(r, org, inertia.Props{
    "members":          members,
    "availableRoles":   available,
    "canInviteMembers": perms[orgs.PermMemberInvite],
    "canManageMembers": perms[orgs.PermMemberManage],
})
```

```go
// mutations re-check; booleans are display-only
if err := orgs.RequirePermission(r, org.ID, user.ID, orgs.PermMemberManage); err != nil {
    return webx.Fail(r, err)
}
```

Every mutating function takes the acting user's ID and enforces its own
permission check, so handlers cannot forget the gate: teams on
`team:manage`, invite cancel on `member:invite`, custom roles on
`member:manage`. The only actorless paths are creation, prune hygiene, and
the trusted-operator `subs` grants.

```tsx
{canInviteMembers && <InviteButton />}
```

Custom permissions are open vocabulary — define them in one file per app
with the same type, use them the same way:

```go
// app/permissions/permissions.go
const PermProjectWrite orgs.Permission = "project:write"
```

Custom roles compose existing permissions: `orgs.CreateCustomRole(r,
org.ID, "editor", []orgs.Permission{orgs.PermMemberRead,
permissions.PermProjectWrite})`.

Map domain errors with `webx.Fail`, mirroring the old `shared.Fail`:

```go
return webx.Fail(r, err,
    webx.Toast(orgs.ErrLastOwner, "Cannot remove the last owner."),
    webx.NotFound(orgs.ErrInvitationNotFound),
)
```

Gate plan features with `subs.RequireFeature(r, org.ID, "reports")` or
check quotas with `subs.AllowsUsage`. Apply gates in order: membership
(404) → permission (deny) → plan (upgrade nudge).

## What moves, what stays

**Moves here:** `orgs` + `subs` actions, models (minus `User`),
`Organization` middleware, abilities, `OwnerOnboarding` +
`NeedsOnboarding`, the four migrations, the three commands.

**Stays in the app:** `User` model and auth, routes, Inertia pages, the nav
`Page()` builder (it composes your user display data), role-label/translation
helpers (`resources/js/lib/role-labels.ts` pattern: `roleLabel()` with
raw-name fallback + `roleItems(availableRoles)` for selects), product
domain logic (extend `teams` with your own `ALTER TABLE` migration if your
teams need extra fields), bulk-invite batch UX (loops over `InviteMember`;
keep your own copy). Truly product-specific
(non-org) feature flags stay in the app, appended to `Options.Features`.

Validating `?invite=` before the account exists (registration bypass fix):

```go
inv, err := orgs.LookupInviteByTokenHash(r, orgs.HashInviteToken(token))
if err != nil { // ErrInvitationNotFound covers unknown/used/expired
    return webx.Fail(r, err, webx.NotFound(orgs.ErrInvitationNotFound))
}
```

## Security notes (baked in, not optional)

- `AcceptInvitation` re-checks seats inside the accept transaction.
- Unknown, used, expired, and mismatched invite tokens all read as
  `ErrInvitationNotFound` — map to one 404.
- Non-members deny as 404 everywhere (`RequireMember`, `TeamInOrg`,
  `InviteInOrg`, `MemberInOrg`, middleware).
- Reads of plans/history/seats need `org:edit` (or an explicit decision) —
  enforced at call sites, not inside plan getters.
- Cross-tenant writes need a membership check on the **target** user too,
  not just the actor: adding user X into org A must verify X
  belongs to A (`FindMember`), otherwise an org-A member can pull a
  stranger's row into A. The library exposes the primitive; the call site
  owns the check.
- Known limitation: the last-owner guard is check-then-act without row
  locking (the model API offers no `SELECT … FOR UPDATE`), so two owners
  demoting each other in the same instant could both pass. Exploiting it
  needs owner privileges plus precise timing; recovery is direct DB access.
  An advisory lock or a serialized removal path would close it.

## App responsibilities (not owned by this library)

Fix in your handlers, not here:

- Registration `?invite=` must be validated with
  `LookupInviteByTokenHash` + `HashInviteToken` **before** `User` creation,
  and signup needs rate limiting — otherwise invite links bypass
  registration gates.
- Email-change flows need re-verification.
- Generated files must live at a per-instance path
  (`generated/<orgID>/<uuid>.pdf`), never a shared/predictable one.
- Free-text `storage_path` / `file_path` values must be allowlisted —
  never served by raw user input.
- Server-side render inputs need size caps.
- Uploads serve with `Content-Disposition: attachment`, and never as SVG.

## Migrating an existing app

Do it in this order so the repo builds after each commit:

1. `go get github.com/antostryniu/orgstack@latest`, add the `Packages`
   entry from Wiring above. Move your `Plans` map verbatim into
   `Options.Plans` and your role map into `Options.DefaultRoles`
   (or keep nil for the library defaults). Write the two hooks.
2. Delete your copies of the owned tables' models and re-export during
   the transition: `app/models` keeps `User`; everything org/sub moves
   to `orgstack/models`. Migrate handlers import by import.
3. Delete your `actions/orgs`, `actions/subs`, `middleware/organization`,
   `policies/organization`, `policies/subscription`, and `features`
   (the org flags now come from the package; keep the file only for
   non-org product flags). Handlers call `orgs.*` / `subs.*` directly; abilities become
   `abilities.RequirePermission[models.User](org.ID, perm, idOf)` and
   view booleans come from `orgs.PermissionMap` (see Handler patterns).
4. Drop your four duplicated migrations and the three commands; the
   package registers its own. Keep your product migrations and routes
   (plus non-org feature flags, if any). `Page()`, role labels, and
   `BulkInvite`-style batch UX stay in the app.
5. Run your suite: `go test ./...`. Behavior is identical except the
   documented fixes (seat re-check in accept, unified invite 404s,
   unexpired-only seat counts, self-gated teams/roles/invite-cancel).

## Trial wiring

```sh
go mod edit -replace github.com/antostryniu/orgstack=../orgstack
go get github.com/antostryniu/orgstack@v0.0.0
go build ./...
```

Remove the `replace` before merging; releases are tags (`v1.0.0`, …),
consumed with `go get github.com/antostryniu/orgstack@v1.x`.

## Developing

```sh
gofmt -w . && go vet ./...
go test ./...            # sqlite in-memory, no dependencies
ORGSTACK_PG_CONTAINER=1 go test ./...   # throwaway Postgres via testcontainers (Docker required)
```

Tests boot the harness app in `tests/` with `laraveltest.RefreshDatabase` —
the Laravel-native fake-app path: each test gets a fresh migrated database.
SQLite is the default (fast, zero-dependency, dialect-agnostic properties);
run the container path before releases that touch migrations or raw SQL.
