// Package abilities builds auth.Ability values over the orgs permission
// primitive. Handlers enforce with auth.Authorize; the view side resolves
// named booleans via orgs.PermissionMap (see docs/spec.md §3.3).
//
// The constructors are generic over the app's User type because the
// library never names it: the app passes a one-line ID projection, and the
// same constructors work under password, OAuth, or any future login.
package abilities

import (
	"context"

	"go.laravel.com/auth"

	"github.com/antostryniu/orgstack/middleware"
	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// memberOf resolves the request's membership for orgID and userID: the row
// the Organization middleware stashed when one is present, otherwise a
// database query. Abilities resolve membership through here so group routes
// reuse the middleware's lookup while standalone uses keep working.
func memberOf(ctx context.Context, orgID, userID int64) (*models.OrganizationMember, error) {
	if m, ok := middleware.MemberOf(ctx, orgID, userID); ok {
		return m, nil
	}
	return orgs.FindMember(ctx, orgID, userID)
}

func requirePermission[U any](orgID int64, permission orgs.Permission, idOf func(*U) int64) auth.Ability[U] {
	return func(ctx context.Context, user *U) error {
		m, err := memberOf(ctx, orgID, idOf(user))
		if err != nil {
			return err
		}
		if m == nil {
			return auth.DenyAsNotFound()
		}
		perms, err := orgs.GetRolePermissions(ctx, orgID, orgs.Role(m.Role))
		if err != nil {
			return err
		}
		if !orgs.HasPermission(perms, permission) {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}

// ViewOrganization allows members of the org. Outsiders deny as not found,
// so org IDs cannot be probed.
func ViewOrganization[U any](orgID int64, idOf func(*U) int64) auth.Ability[U] {
	return func(ctx context.Context, user *U) error {
		m, err := memberOf(ctx, orgID, idOf(user))
		if err != nil {
			return err
		}
		if m == nil {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}

// RequirePermission allows members holding permission in the org.
// Outsiders deny as not found; members without the capability deny too.
//
// There are deliberately no ManageMembers-style named wrappers here: the
// permission vocabulary is open (apps define their own), and a blessed
// list would imply a closed set. Name the permission at the call site:
//
//	auth.Authorize(r, abilities.RequirePermission[models.User](org.ID, orgs.PermMemberManage, idOf))
func RequirePermission[U any](orgID int64, permission orgs.Permission, idOf func(*U) int64) auth.Ability[U] {
	return requirePermission(orgID, permission, idOf)
}

// RequireSubscriptionFeature allows members whose plan enables feature.
// Outsiders deny as not found, so org IDs cannot be probed. Check
// membership before the plan gate.
func RequireSubscriptionFeature[U any](orgID int64, feature string, idOf func(*U) int64) auth.Ability[U] {
	return func(ctx context.Context, user *U) error {
		m, err := memberOf(ctx, orgID, idOf(user))
		if err != nil {
			return err
		}
		if m == nil {
			return auth.DenyAsNotFound()
		}
		return subs.RequireFeature(ctx, orgID, feature)
	}
}
