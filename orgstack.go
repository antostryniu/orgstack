// Package orgstack is an organization and subscription library for
// Laravel-Go applications: multi-tenancy (organizations, members, invites,
// teams, custom roles) and subscriptions (plans, quotas, grants).
//
// Install it in bootstrap/app.go:
//
//	Packages: []laravel.Package{
//	    orgstack.New(orgstack.Options{
//	        Plans:       products.Plans, // the app's own catalog, moved verbatim
//	        DefaultPlan: "free",
//	        FindUserByEmail: users.FindIDByEmail,
//	        CurrentUserID:   users.CurrentID,
//	    }),
//	}
//
// Design contract (see docs/spec.md): the library never authenticates and
// never names the app's User type. Authentication is the app's job; the
// library authorizes already-authenticated IDs. Every function takes
// (ctx, orgID, userID, …) with plain int64 IDs.
package orgstack

import (
	"fmt"

	laravel "go.laravel.com"

	"github.com/antostryniu/orgstack/commands"
	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/migrations"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// Package is the laravel.Package installed in Options.Packages. It carries
// the Options so Register can wire the backbone components at boot.
type Package struct {
	opts Options
}

// New builds the package value for Options.Packages. Register validates the
// options when the application boots.
func New(opts Options) *Package {
	return &Package{opts: opts}
}

// Register contributes the backbone components: migrations, commands,
// schedule, and feature flags. Routes and middleware stay in the
// app: URLs are product, and the Organization middleware wraps the app's
// own route group.
func (p *Package) Register(app *laravel.Registrar) error {
	cat, err := p.opts.catalogValidated()
	if err != nil {
		return err
	}
	orgs.Configure(orgs.Config{
		Catalog:         cat,
		InviteTTL:       p.opts.InviteTTL,
		DefaultRoles:    p.opts.DefaultRoles,
		FindUserByEmail: p.opts.FindUserByEmail,
	})
	subs.Configure(cat)

	app.Migrations(migrations.All...)
	app.Commands(commands.All(cat, p.opts.FindUserByEmail)...)
	app.Schedule(commands.Schedule)
	app.Features(features.All...)

	if p.opts.CurrentUserID == nil {
		return fmt.Errorf("orgstack: Options.CurrentUserID jest wymagane: podaj funkcję mapującą *web.Request na ID uwierzytelnionego użytkownika")
	}

	return nil
}
