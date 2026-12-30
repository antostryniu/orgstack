// Package tests exercises orgstack end to end the Laravel way: laraveltest
// boots the harness app with RefreshDatabase, which gives each test a
// fresh migrated database (see main_test.go for how the database URL is
// chosen).
//
// The harness app is deliberately minimal: a users table (app-owned, as in
// every real app), the orgstack package with a test catalog, session auth,
// and a handful of routes that expose middleware, abilities, and webx over
// HTTP. Domain behavior is tested by direct calls; the HTTP layer proves
// the security properties (outsiders 404, members without permission deny,
// pending orgs redirect).
package tests

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/factory"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"

	"github.com/antostryniu/orgstack"
	"github.com/antostryniu/orgstack/abilities"
	"github.com/antostryniu/orgstack/middleware"
	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
	"github.com/antostryniu/orgstack/webx"
)

// databaseURL is set by TestMain from the testcontainers Postgres.
var databaseURL string

// User is the harness app's user: app-owned, like in every real app. The
// library never imports it; it only receives IDs and emails.
type User struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	Password        string     `json:"-"`
	RememberToken   *string    `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (u User) AuthIdentifier() string {
	return strconv.FormatInt(u.ID, 10)
}

func (u User) AuthPassword() string {
	return u.Password
}

func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}

func idOf(u *User) int64 { return u.ID }

// TestPlans mirrors a realistic small catalog: a capped free tier, a
// larger pro tier with a feature, and an uncapped tier for the Unlimited
// paths.
var TestPlans = map[string]subs.Plan{
	"free": {
		Slug:   "free",
		Name:   "Free",
		Quotas: map[string]int{subs.QuotaMembers: 5},
	},
	"pro": {
		Slug:     "pro",
		Name:     "Pro",
		Quotas:   map[string]int{subs.QuotaMembers: 50},
		Features: map[string]bool{"reports": true},
	},
	"enterprise": {
		Slug:   "enterprise",
		Name:   "Enterprise",
		Quotas: map[string]int{subs.QuotaMembers: subs.Unlimited},
	},
}

// FindUserIDByEmail is the Options hook against the harness users table.
func FindUserIDByEmail(ctx context.Context, email string) (int64, bool, error) {
	u, err := model.Query[User]().WhereEq("email", email).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return u.ID, true, nil
}

// CurrentUserID is the Options hook for the Organization middleware.
func CurrentUserID(r *web.Request) (int64, bool) {
	u := auth.User[User](r.Context())
	if u == nil {
		return 0, false
	}
	return u.ID, true
}

func createUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("email").Unique()
		table.Timestamp("email_verified_at").Nullable()
		table.String("password")
		table.RememberToken()
		table.Timestamps()
	})
}

// Web exposes the library's HTTP surface minimally: a middleware group
// with a member ping, a permission-gated route, an ability-gated route,
// and webx mapping probes.
func Web(route *routing.Router, cfg *config.Config) {
	route.Middleware(middleware.Organization{CurrentUserID: CurrentUserID}).Group(func(route *routing.Router) {
		route.Get("/orgs/{org}/ping", ping).Name("ping")
		route.Get("/orgs/{org}/manage", manage).Name("manage")
		route.Get("/orgs/{org}/ability", ability).Name("ability")
	})
	// A second group with an overridden onboarding target, so the
	// override path has HTTP coverage.
	route.Middleware(middleware.Organization{
		CurrentUserID:  CurrentUserID,
		OnboardingPath: func(orgID int64) string { return "/welcome" },
	}).Group(func(route *routing.Router) {
		route.Get("/custom-orgs/{org}/ping", ping).Name("custom.ping")
	})

	route.Get("/boom/toast", boomToast)
	route.Get("/boom/notfound", boomNotFound)
	route.Get("/boom/deny", boomDeny)
	route.Post("/boom/invalid", boomInvalid)

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(404)
	})
}

func ping(r *web.Request) *web.Response {
	org, err := middleware.Org(r)
	if err != nil {
		return webx.Fail(r, err)
	}
	return web.Text(fmt.Sprintf("pong:%d", org.ID))
}

func manage(r *web.Request) *web.Response {
	org, err := middleware.Org(r)
	if err != nil {
		return webx.Fail(r, err)
	}
	user := auth.User[User](r.Context())
	if err := orgs.RequirePermission(r, org.ID, user.ID, orgs.PermMemberManage); err != nil {
		return webx.Fail(r, err)
	}
	return web.Text("managed")
}

func ability(r *web.Request) *web.Response {
	org, err := middleware.Org(r)
	if err != nil {
		return webx.Fail(r, err)
	}
	if err := auth.Authorize(r, abilities.RequirePermission[User](org.ID, orgs.PermTeamManage, idOf)); err != nil {
		return webx.Fail(r, err)
	}
	return web.Text("able")
}

func boomToast(r *web.Request) *web.Response {
	return webx.Fail(r, orgs.ErrLastOwner, webx.Toast(orgs.ErrLastOwner, "Nie można wykonać tej czynności."))
}

func boomNotFound(r *web.Request) *web.Response {
	return webx.Fail(r, orgs.ErrInvitationNotFound, webx.NotFound(orgs.ErrInvitationNotFound))
}

func boomDeny(r *web.Request) *web.Response {
	return webx.Fail(r, orgs.ErrLastOwner, webx.Deny(orgs.ErrLastOwner, "Niedostępne."))
}

func boomInvalid(r *web.Request) *web.Response {
	return webx.Fail(r, orgs.Invalid("name", "Nazwa jest wymagana."))
}

// driverFor picks the database driver from the URL scheme: sqlite for the
// zero-dependency in-memory path, postgres otherwise.
func driverFor(url string) db.Driver {
	if strings.HasPrefix(strings.ToLower(url), "sqlite:") {
		return sqlite.Driver
	}
	return postgres.Driver
}

// Options builds the harness application.
func Options() laravel.Options {
	return laravel.Options{
		Routes: laravel.Routes{
			Web:    Web,
			Health: "/up",
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Web.Append(auth.Session[User]{})
		},
		Drivers:    []db.Driver{driverFor(databaseURL)},
		Migrations: []db.Migration{{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable}},
		Packages: []laravel.Package{
			orgstack.New(orgstack.Options{
				Plans:           TestPlans,
				DefaultPlan:     "free",
				FindUserByEmail: FindUserIDByEmail,
				CurrentUserID:   CurrentUserID,
			}),
		},
	}
}

// New boots the harness app with a fresh database.
func New(t testing.TB) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, Options(),
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"DATABASE_URL":         databaseURL,
			"FEATURE_STORE":        "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SEARCH_ENGINE":        "database",
			"SESSION_DRIVER":       "memory",
			"SMS_SENDER":           "log",
			"WORKFLOW_STORE":       "memory",
		}),
		laraveltest.RefreshDatabase,
	)
}

// UserFactory mints harness users.
var UserFactory = factory.New(func(fake *factory.Faker) User {
	return User{
		Name:            fake.Name(),
		Email:           fake.Unique().Email(),
		EmailVerifiedAt: new(fake.Now()),
		Password:        fake.Password(),
	}
})

// Helpers shared by the suite.

func newOrg(t *testing.T) (*laraveltest.Client, User, models.Organization) {
	t.Helper()
	client := New(t)
	owner := client.Create(UserFactory)
	org, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	return client, owner, org
}

func joinOrg(t *testing.T, client *laraveltest.Client, orgID, inviterID int64, email string, role orgs.Role) User {
	t.Helper()
	user := client.Create(UserFactory, func(u *User) { u.Email = email })
	res, err := orgs.InviteMember(client.Context(), orgID, inviterID, email, role)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), user.ID, user.Email, res.RawToken); err != nil {
		t.Fatal(err)
	}
	return user
}

func mustMember(t *testing.T, client *laraveltest.Client, orgID, userID int64) models.OrganizationMember {
	t.Helper()
	m, err := orgs.FindMember(client.Context(), orgID, userID)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("expected membership to exist")
	}
	return *m
}

// statusCode extracts the HTTP status a domain error maps to.
func statusCode(t *testing.T, err error) int {
	t.Helper()
	var sc interface{ StatusCode() int }
	if !errors.As(err, &sc) {
		t.Fatalf("expected a status-coded error, got %T (%v)", err, err)
	}
	return sc.StatusCode()
}
