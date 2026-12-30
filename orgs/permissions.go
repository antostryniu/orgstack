// Package orgs implements multi-tenancy: organizations, memberships, roles,
// invites, teams, and seat quotas.
//
// The package never names the app's User type (see docs/spec.md §1).
// Callers pass the already-authenticated user ID and email; the package
// authorizes IDs against its own tables. Handlers gate on permissions,
// never on roles (see docs/spec.md §3).
package orgs

// Role is an organization role: a built-in constant below or a per-org
// custom role stored in organization_roles. Storage is a plain string, so
// custom roles flow through the same type without a second representation.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Permission is a capability a role grants: "member:invite",
// "project:write", and similar. The vocabulary is open. The library ships the
// backbone constants and apps define their own with the same type
// (e.g. app/permissions). The library never validates against a closed
// set; CreateCustomRole accepts any non-empty permission.
type Permission string

const (
	PermMemberRead   Permission = "member:read"
	PermMemberInvite Permission = "member:invite"
	PermMemberManage Permission = "member:manage"
	PermTeamManage   Permission = "team:manage"
	PermOrgEdit      Permission = "org:edit"
)

// DefaultRolePermissions is the library's built-in role map: the code
// source of truth for default roles. Options.DefaultRoles overrides it per
// app; the database holds only per-org custom roles on top of whichever
// map is configured.
var DefaultRolePermissions = map[Role][]Permission{
	RoleOwner:  {"*"},
	RoleAdmin:  {PermMemberRead, PermMemberInvite, PermMemberManage, PermTeamManage, PermOrgEdit},
	RoleMember: {PermMemberRead},
}

// HasPermission reports whether perms grant permission. "*" grants
// everything and exists so the owner role needs no enumeration.
func HasPermission(perms []Permission, permission Permission) bool {
	for _, p := range perms {
		if p == "*" || p == permission {
			return true
		}
	}
	return false
}
