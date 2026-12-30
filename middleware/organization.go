// Package middleware holds the organization request plumbing: it resolves
// the {org} route parameter once, refuses non-members with 404, bounces
// members of pending orgs to onboarding, and stashes the org plus the
// request's membership in the context for handlers and abilities.
package middleware

import (
	"context"
	"errors"
	"strconv"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
)

// orgContextKey carries the resolved organization through the request
// context. Only Organization writes it, so a missing value means the route
// was registered outside the Organization group.
type orgContextKey struct{}

// memberKey carries the request's organization membership through the
// context. Only Organization writes it, so a miss means the route was
// registered outside the Organization group.
type memberKey struct{}

// ContextWithMember returns a copy of ctx carrying m as the current
// request's organization membership. Organization calls it after loading
// the member, so the rest of the request can reuse the row instead of
// querying it again.
func ContextWithMember(ctx context.Context, m *models.OrganizationMember) context.Context {
	return context.WithValue(ctx, memberKey{}, m)
}

// MemberOf returns the membership stashed by the Organization middleware,
// but only when it names exactly orgID and userID. Anything else reports a
// miss so callers fall back to a database query. The id check keeps nested
// or reused contexts from ever serving another org's row.
func MemberOf(ctx context.Context, orgID, userID int64) (*models.OrganizationMember, bool) {
	m, ok := ctx.Value(memberKey{}).(*models.OrganizationMember)
	if !ok || m == nil || m.OrganizationID != orgID || m.UserID != userID {
		return nil, false
	}
	return m, true
}

// Org returns the organization that the Organization middleware loaded for
// this request. It reads from the request context and performs no database
// query, which is the reason handlers inside the group call Org instead of
// loading the organization from the route again.
//
// It returns an error when the route sits outside the Organization group.
// That error signals a wiring mistake in routes, not a missing record, so
// pass it to webx.Fail and fix the route grouping.
func Org(r *web.Request) (models.Organization, error) {
	org, ok := r.Context().Value(orgContextKey{}).(models.Organization)
	if !ok {
		return models.Organization{}, errors.New("middleware: brak organizacji w kontekście żądania: zarejestruj trasę w grupie middleware Organization")
	}
	return org, nil
}

// Organization loads the organization named by the {org} route parameter,
// refuses visitors who are not members, redirects members of pending
// organizations to onboarding, and stores the loaded organization in the
// request context so handlers can read it with Org instead of querying the
// database a second time.
//
// The app wires it with its own current-user lookup:
//
//	route.Middleware(middleware.Organization{
//	    CurrentUserID: users.CurrentID, // func(*web.Request) (int64, bool)
//	}).Group(func(route *routing.Router) {
//	    route.Get("/orgs/{org}", organizations.Get).Name("orgs.show")
//	    ...
//	})
//
// Membership is the default gate: every route inside the group needs it,
// while the specific permission for the route stays in the handler as a
// RequirePermission call. A pending organization is one that still awaits
// onboarding while the managed onboarding flow is enabled. Members of a
// pending organization are redirected to its onboarding page. Everyone else
// passes through untouched, so handlers keep answering 404 for
// organizations the visitor cannot see. That silence matters. Redirecting
// strangers would confirm that a pending organization exists.
//
// Keep the routes that complete or escape the flow outside the group.
// GET /orgs/{org}/onboarding renders the onboarding page itself, so it must
// stay reachable while the organization is pending. PUT /orgs/{org} saves
// the name that completes onboarding. POST /invites/{token} lets a newcomer
// join, and POST /orgs/{org}/leave lets anyone walk away.
type Organization struct {
	// CurrentUserID maps the request to the authenticated app user's ID.
	// Guests (ok == false) pass through to the next handler, which decides
	// (usually auth.Authenticate rejects them first).
	CurrentUserID func(r *web.Request) (userID int64, ok bool)
	// OnboardingPath overrides the pending-org redirect target.
	// Nil keeps "/orgs/<id>/onboarding".
	OnboardingPath func(orgID int64) string
}

var _ web.Middleware = Organization{}

// Handle loads the organization, answers 404 for non-members, applies the
// onboarding redirect for members of pending organizations, and forwards
// the request carrying the organization and membership to the next handler.
func (o Organization) Handle(r *web.Request, next web.Next) *web.Response {
	org, err := model.FromRoute[models.Organization](r, "org")
	if err != nil {
		return web.Fail(err)
	}
	if o.CurrentUserID == nil {
		return next(r)
	}
	userID, ok := o.CurrentUserID(r)
	if !ok {
		return next(r)
	}
	m, err := orgs.FindMember(r, org.ID, userID)
	if err != nil {
		return web.Fail(err)
	}
	if m == nil {
		return web.Fail(auth.DenyAsNotFound())
	}
	// The feature flag lookup is memoized per request, and organizations
	// that already finished onboarding skip it entirely, so the middleware
	// costs two primary-key queries on the common path.
	pending, err := features.NeedsOnboarding(r, org)
	if err != nil {
		return web.Fail(err)
	}
	if pending {
		path := "/orgs/" + strconv.FormatInt(org.ID, 10) + "/onboarding"
		if o.OnboardingPath != nil {
			path = o.OnboardingPath(org.ID)
		}
		return web.Redirect(path)
	}
	ctx := context.WithValue(r.Context(), orgContextKey{}, org)
	return next(r.WithContext(ContextWithMember(ctx, m)))
}
