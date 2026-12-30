package commands

import (
	"context"
	"flag"
	"fmt"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"github.com/antostryniu/orgstack/orgs"
)

// OrgsProvision creates a stub org for a client who has no account yet and
// prints the owner invite link to send them. Trusted admin only; there is
// no HTTP endpoint, so no auth policy is needed. The client clicks the
// link, registers, accepts as owner, and completes onboarding.
//
//	laravel orgs:provision client@example.com
//	laravel orgs:provision client@example.com --name="Acme Inc"
//	laravel orgs:provision client@example.com --by admin@example.com
type OrgsProvision struct {
	// FindUser resolves the --by admin email against the app's users
	// table. Nil means system-provisioned (no inviter recorded).
	FindUser FindUser

	name string
	by   string
}

func (*OrgsProvision) Name() string { return "orgs:provision" }
func (*OrgsProvision) Description() string {
	return "Utwórz tymczasową organizację i wypisz link zaproszenia właściciela"
}
func (*OrgsProvision) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "EMAIL", Description: "Adres e-mail klienta (konto nie jest jeszcze potrzebne)"}}
}
func (c *OrgsProvision) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.name, "name", "", "Tymczasowa nazwa organizacji (klient zmienia ją podczas konfiguracji)")
	flags.StringVar(&c.by, "by", "", "Adres e-mail administratora zapisywany jako zapraszający (pomiń dla systemu)")
}
func (c *OrgsProvision) Run(ctx context.Context, con *console.Console) error {
	if len(con.Args) < 1 {
		return fmt.Errorf("brak adresu e-mail klienta")
	}
	email := strings.ToLower(strings.TrimSpace(con.Args[0]))
	var invitedBy *int64
	if by := strings.ToLower(strings.TrimSpace(c.by)); by != "" {
		if c.FindUser == nil {
			return fmt.Errorf("nie można rozpoznać zapraszającego %q: nie skonfigurowano FindUser", by)
		}
		id, ok, err := c.FindUser(ctx, by)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("nie znaleziono zapraszającego %q", by)
		}
		invitedBy = &id
	}
	org, res, err := orgs.ProvisionOrganization(ctx, orgs.Provision{Email: email, Name: c.name, InvitedByID: invitedBy})
	if err != nil {
		return err
	}
	base := strings.TrimSuffix(strings.TrimSpace(config.From(ctx).App.URL), "/")
	link := "/invites/" + res.RawToken
	if base != "" {
		link = base + link
	}
	con.Successf("Utworzono organizację %d (%s) dla %s.", org.ID, org.Name, email)
	con.Successf("Link zaproszenia właściciela (wygasa %s): %s", res.Invitation.ExpiresAt.Format("2006-01-02"), link)
	return nil
}
