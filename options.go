package orgstack

import (
	"context"
	"time"

	"go.laravel.com/web"

	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// Options configures the package. Plans and DefaultPlan are the app's own
// catalog moved verbatim; everything else has a working zero value except
// CurrentUserID, which Register requires.
type Options struct {
	// Plans is the subscription catalog, keyed by lowercase slug.
	// Every plan should define the "members" quota (org seats); a missing
	// key blocks. Well-known keys beyond "members" are app-defined.
	Plans map[string]subs.Plan
	// DefaultPlan is granted to every new org. Must exist in Plans.
	DefaultPlan string
	// DefaultRoles overrides the built-in role → permissions map.
	// Nil keeps the library defaults. The database holds per-org custom
	// roles on top of whichever map is configured here.
	DefaultRoles map[orgs.Role][]orgs.Permission
	// InviteTTL overrides the 7-day invite lifetime. Zero keeps 7 days.
	InviteTTL time.Duration
	// FindUserByEmail resolves an app user ID by email for the invite
	// duplicate check. Nil skips the check (inviting an existing member's
	// email then fails at accept with a duplicate, not a friendly error).
	FindUserByEmail func(ctx context.Context, email string) (userID int64, ok bool, err error)
	// CurrentUserID maps a request to the authenticated app user's ID.
	// Used by the Organization middleware. Required.
	CurrentUserID func(r *web.Request) (int64, bool)
}

// catalogValidated assembles the subscription catalog and rejects a
// configuration that could never grant a plan.
func (o Options) catalogValidated() (subs.Catalog, error) {
	cat := subs.Catalog{Plans: o.Plans, DefaultPlan: o.DefaultPlan}
	if err := cat.Validate(); err != nil {
		return subs.Catalog{}, err
	}
	return cat, nil
}
