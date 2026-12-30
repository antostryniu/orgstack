// Package commands holds the CLI surface of the library: provisioning orgs,
// granting plans, and pruning expired invites. All three are trusted-operator
// commands. There is no HTTP endpoint, so no auth policy applies.
package commands

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/schedule"

	"github.com/antostryniu/orgstack/subs"
)

// FindUser resolves an app user ID by email. It is Options.FindUserByEmail.
type FindUser func(ctx context.Context, email string) (userID int64, ok bool, err error)

// All builds every command the library owns, wired with the application
// catalog and user lookup. The package registers them via
// Registrar.Commands; an app command with the same name replaces the
// package's command.
func All(cat subs.Catalog, findUser FindUser) []laravel.Command {
	return []laravel.Command{
		&OrgsProvision{FindUser: findUser},
		&SubsGrant{Catalog: cat},
		&PruneInvitations{},
	}
}

// Schedule registers the library's recurring tasks. The package adds it
// via Registrar.Schedule; the prune keeps expired invites from
// accumulating (expiry itself is enforced at read time, not by the job).
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("prune:invitations").Daily()
}
