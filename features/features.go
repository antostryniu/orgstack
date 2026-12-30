// Package features defines the feature flags owned by the library.
//
// Every flag here is tied to the organization system: signup, org
// creation, personal workspaces, onboarding, and per-org pilots. Product
// flags unrelated to orgs stay in the app. Flag values are stored by
// storage name, so renaming a shipped name resets its value — these names
// are the contract.
package features

import (
	"context"

	"go.laravel.com/feature"

	"github.com/antostryniu/orgstack/models"
)

// PublicSignup gates public self-serve signup at /register: any gray
// person on the internet creating an account (which yields them
// a personal org, nothing more).
//
// When inactive, POST /register without ?invite= is rejected, but invite
// acceptance still works: /register?invite=token and /invites/token keep
// working so invited users can always sign up. Sign-in is never gated.
// Default on so fresh installs behave like before.
var PublicSignup = feature.Define(
	"public_signup",
	func(_ context.Context, _ feature.Global) (bool, error) {
		return true, nil
	},
)

// OrgCreation gates creating extra orgs from the web UI
// (POST /orgs). Admin commands call the org actions directly and bypass
// it, so you can turn off self-serve org creation and still provision orgs
// for clients via the CLI.
var OrgCreation = feature.Define(
	"org_create",
	func(_ context.Context, _ feature.Global) (bool, error) {
		return true, nil
	},
)

// PersonalOrgCreation gates minting a personal org for invitees at signup.
// Off: an invitee lands with only the org that invited them. On: they get
// a personal org on top. Public (non-invite) signup always mints one, since
// a standalone registrant arrives with no invite and needs a workspace to
// land in. Default on so fresh installs behave like before.
var PersonalOrgCreation = feature.Define(
	"org_personal_create",
	func(_ context.Context, _ feature.Global) (bool, error) {
		return true, nil
	},
)

// OwnerOnboarding routes not-yet-onboarded orgs through owner setup:
// accepting an invite to a pending org lands on the onboarding page
// instead of the dashboard, and the dashboard/settings pages bounce
// there until setup completes. New organizations start pending while
// the flow is enabled — provisioned and self-serve alike — and flip to
// onboarded when their owner names them. Default off.
//
// Independent of the other flags: it never closes signup or org creation.
// Pair it with PublicSignup off and OrgCreation off for invite-only
// provisioned mode, or leave everything on for both flows at once.
var OwnerOnboarding = feature.Define(
	"owner_onboarding",
	func(_ context.Context, _ feature.Global) (bool, error) {
		return false, nil
	},
)

// AIReports is the per-org pilot flag: every member of the same org
// sees the same value. Enable it for one org to pilot a feature before
// rolling it out everywhere. Apps add their own per-org flags the same
// way, scoped to *models.Organization.
var AIReports = feature.Define(
	"ai_reports",
	func(_ context.Context, _ *models.Organization) (bool, error) {
		return false, nil
	},
)

// NeedsOnboarding reports whether org still awaits owner setup while
// the onboarding flow is enabled. Self-serve orgs are onboarded
// at creation and never report true; provisioned orgs report true until
// their owner names them. Handlers use it to route to the onboarding page.
func NeedsOnboarding(ctx context.Context, org models.Organization) (bool, error) {
	if org.OnboardedAt != nil {
		return false, nil
	}
	return feature.Active(ctx, OwnerOnboarding)
}

// All lists every feature flag the library owns. The package registers
// them via Registrar.Features; the app appends its own non-org flags, if
// any. Keep it in sync with the vars above.
var All = []feature.Definition{PublicSignup, OrgCreation, PersonalOrgCreation, OwnerOnboarding, AIReports}
