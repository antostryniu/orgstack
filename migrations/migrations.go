package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// All lists every migration the library owns. The package registers them
// via Registrar.Migrations; they run in name order interleaved with the
// app's own migrations. Never rename a shipped migration: a rename reads
// as "new migration plus missing old one" to every installed app.
var All = []db.Migration{
	{Name: "2026_12_03_000001_create_organizations_tables", Run: createOrganizationsTables},
	{Name: "2026_12_04_000001_create_subscriptions_table", Run: createSubscriptionsTable},
	{Name: "2026_12_05_000001_managed_onboarding_columns", Run: createManagedOnboardingColumns},
	{Name: "2026_12_09_000001_invite_team", Run: inviteTeam},
}

func createOrganizationsTables(ctx context.Context) error {
	if err := schema.Create(ctx, "organizations", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("logo").Nullable()
		table.ForeignID("created_by_id").References("users").CascadeOnDelete()
		table.Timestamps()
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "organization_members", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").References("organizations").CascadeOnDelete()
		table.ForeignID("user_id").References("users").CascadeOnDelete()
		table.String("role").Length(50)
		table.Timestamps()

		table.Unique("organization_id", "user_id")
		table.Index("user_id", "organization_id")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "organization_invitations", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").References("organizations").CascadeOnDelete()
		table.String("email")
		table.String("role").Length(50)
		table.String("token_hash").Length(64).Unique()
		table.Timestamp("expires_at")
		table.ForeignID("invited_by_id").References("users").CascadeOnDelete()
		table.Timestamp("accepted_at").Nullable()
		table.Timestamp("created_at").Nullable()

		table.Index("organization_id", "email")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "teams", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").References("organizations").CascadeOnDelete()
		table.String("name")
		table.ForeignID("created_by_id").References("users").CascadeOnDelete()
		table.Timestamps()

		table.Unique("organization_id", "name")
	}); err != nil {
		return err
	}

	if err := schema.Create(ctx, "team_members", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("team_id").References("teams").CascadeOnDelete()
		table.ForeignID("user_id").References("users").CascadeOnDelete()
		table.Timestamp("created_at").Nullable()

		table.Unique("team_id", "user_id")
	}); err != nil {
		return err
	}

	return schema.Create(ctx, "organization_roles", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").References("organizations").CascadeOnDelete()
		table.String("name").Length(50)
		table.JSONB("permissions")
		table.Timestamp("created_at").Nullable()

		table.Unique("organization_id", "name")
	})
}

func createSubscriptionsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "subscriptions", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("organization_id").References("organizations").CascadeOnDelete()
		table.String("plan").Length(50)
		table.String("status").Length(20)
		table.Timestamp("started_at")
		table.Timestamp("ended_at").Nullable()
		table.Timestamp("canceled_at").Nullable()
		// Extension points for a future Stripe (or other provider)
		// integration. Manual grants leave them NULL.
		table.String("provider").Length(50).Nullable()
		table.String("provider_ref").Nullable()
		table.String("stripe_customer_id").Nullable()
		table.String("stripe_subscription_id").Nullable()
		table.ForeignID("created_by_id").Nullable().References("users").NullOnDelete()
		table.Timestamps()

		table.Index("organization_id", "status")
	}); err != nil {
		return err
	}

	// One active subscription per org. The blueprint builder has no
	// partial-index API, so create it with raw SQL (Postgres).
	_, err := db.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS subscriptions_one_active_per_org ON subscriptions (organization_id) WHERE status = 'active'`)
	return err
}

func createManagedOnboardingColumns(ctx context.Context) error {
	if err := schema.Alter(ctx, "organizations", func(table *schema.Blueprint) {
		table.ForeignID("created_by_id").Nullable().Change()
		table.Timestamp("onboarded_at").Nullable()
	}); err != nil {
		return err
	}
	return schema.Alter(ctx, "organization_invitations", func(table *schema.Blueprint) {
		table.ForeignID("invited_by_id").Nullable().Change()
	})
}

func inviteTeam(ctx context.Context) error {
	return schema.Alter(ctx, "organization_invitations", func(table *schema.Blueprint) {
		table.ForeignID("team_id").Nullable().References("teams").NullOnDelete()
	})
}
