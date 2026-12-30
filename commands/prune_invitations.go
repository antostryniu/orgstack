package commands

import (
	"context"

	"go.laravel.com/console"

	"github.com/antostryniu/orgstack/orgs"
)

// PruneInvitations deletes expired pending organization invites. Expiry is
// enforced at read time (invites and seat counts ignore expired rows), so
// this is hygiene, not security.
type PruneInvitations struct{}

func (*PruneInvitations) Name() string { return "prune:invitations" }
func (*PruneInvitations) Description() string {
	return "Usuń wygasłe oczekujące zaproszenia do organizacji"
}

func (*PruneInvitations) Run(ctx context.Context, c *console.Console) error {
	removed, err := orgs.PruneExpiredInvitations(ctx)
	if err != nil {
		return err
	}
	c.Successf("Usunięte wygasłe zaproszenia: %d.", removed)

	return nil
}
