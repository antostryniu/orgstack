package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/antostryniu/orgstack/subs"
)

// SubsGrant provisions a subscription for an org. Developers only; there
// is no HTTP endpoint, so no auth policy is needed.
//
//	laravel subs:grant 123 --plan=pro
type SubsGrant struct {
	// Catalog validates the --plan slug against the app's plans.
	Catalog subs.Catalog

	plan string
}

func (*SubsGrant) Name() string { return "subs:grant" }
func (*SubsGrant) Description() string {
	return "Nadaj pakiet subskrypcji organizacji"
}

func (*SubsGrant) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "ORG_ID", Description: "ID organizacji, której nadajesz pakiet"}}
}

func (c *SubsGrant) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.plan, "plan", "", "Slug pakietu do nadania (np. free, pro)")
}

func (c *SubsGrant) Run(ctx context.Context, con *console.Console) error {
	if len(con.Args) < 1 {
		return fmt.Errorf("brak ORG_ID (dostępne pakiety: %s)", strings.Join(c.Catalog.PlanSlugs(), ", "))
	}
	orgID, err := strconv.ParseInt(con.Args[0], 10, 64)
	if err != nil {
		return fmt.Errorf("nieprawidłowe ORG_ID %q: musi być liczbą całkowitą", con.Args[0])
	}
	plan := strings.ToLower(strings.TrimSpace(c.plan))
	if plan == "" {
		return fmt.Errorf("brak --plan (dostępne pakiety: %s)", strings.Join(c.Catalog.PlanSlugs(), ", "))
	}
	sub, err := subs.Grant(ctx, orgID, subs.GrantOpts{Plan: plan})
	if err != nil {
		return err
	}
	con.Successf("Nadano pakiet %s organizacji %d (subskrypcja %d).", sub.Plan, orgID, sub.ID)
	return nil
}
