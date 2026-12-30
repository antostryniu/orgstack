package tests

import (
	"net/url"
	"strconv"
	"testing"

	"go.laravel.com/feature"

	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/orgs"
)

func orgPath(orgID int64, rest string) string {
	return "/orgs/" + strconv.FormatInt(orgID, 10) + rest
}

// TestOutsidersSeeNothing proves the membership gate: every route inside
// the middleware group answers 404 for non-members, never 403, so org IDs
// cannot be probed.
func TestOutsidersSeeNothing(t *testing.T) {
	client, _, org := newOrg(t)
	outsider := client.Create(UserFactory)
	other := client.Create(UserFactory)
	outsiderClient := client.ActingAs(&outsider)

	outsiderClient.Get(orgPath(org.ID, "/ping")).AssertNotFound()
	outsiderClient.Get(orgPath(org.ID, "/manage")).AssertNotFound()
	outsiderClient.Get(orgPath(org.ID, "/ability")).AssertNotFound()

	// A member of one org is an outsider to another.
	second, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &other.ID, Name: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	outsiderClient.Get(orgPath(second.ID, "/ping")).AssertNotFound()
	client.AssertNothingReported()
}

// TestGuestsPassMiddleware documents a deliberate choice: the middleware
// passes requests with no user through instead of deciding for the app.
// Handlers that need the org then fail loudly (500, a wiring signal) rather
// than leaking data — real apps wrap the group with auth.Authenticate to
// reject guests first.
func TestGuestsPassMiddleware(t *testing.T) {
	client, _, org := newOrg(t)

	client.Get(orgPath(org.ID, "/ping")).AssertInternalServerError()
	// No AssertNothingReported: the 500 is a genuine wiring signal and the
	// application is right to report it.
}

// TestMembersWithoutPermissionAreDenied proves the capability gate inside
// the group: members see the org (200 on ping) but fail the permission
// check, while holders pass. Note the status split by layer: the ability
// (like the old policies) denies unpermitted members as 404 so probing a
// capability reveals nothing; the direct RequirePermission call used by
// mutating handlers denies the same member as 403 (covered in
// TestRequirePermissionStatuses).
func TestMembersWithoutPermissionAreDenied(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	memberClient := client.ActingAs(&memberUser)
	memberClient.Get(orgPath(org.ID, "/ping")).AssertOK()
	memberClient.Get(orgPath(org.ID, "/manage")).AssertForbidden()
	memberClient.Get(orgPath(org.ID, "/ability")).AssertNotFound()

	ownerClient := client.ActingAs(&owner)
	ownerClient.Get(orgPath(org.ID, "/manage")).AssertOK()
	ownerClient.Get(orgPath(org.ID, "/ability")).AssertOK()
	client.AssertNothingReported()
}

// TestAdminDefaults proves the default admin set is per-capability: an
// admin manages members and teams alike, straight from DefaultRolePermissions.
func TestAdminDefaults(t *testing.T) {
	client, owner, org := newOrg(t)
	admin := joinOrg(t, client, org.ID, owner.ID, "admin@example.com", orgs.RoleAdmin)

	adminClient := client.ActingAs(&admin)
	adminClient.Get(orgPath(org.ID, "/manage")).AssertOK()
	adminClient.Get(orgPath(org.ID, "/ability")).AssertOK()
	client.AssertNothingReported()
}

// TestPendingOrgRedirectsMembers proves the onboarding bounce: members of
// a pending org land on onboarding while the managed flow is on, and pass
// through when it is off.
func TestPendingOrgRedirectsMembers(t *testing.T) {
	client := New(t)
	feature.Fake(client.Context(), features.OwnerOnboarding, true)

	owner := client.Create(UserFactory)
	org, res, err := orgs.ProvisionOrganization(client.Context(), orgs.Provision{Email: owner.Email})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), owner.ID, owner.Email, res.RawToken); err != nil {
		t.Fatal(err)
	}

	ownerClient := client.ActingAs(&owner)
	ownerClient.Get(orgPath(org.ID, "/ping")).AssertRedirect("/orgs/" + strconv.FormatInt(org.ID, 10) + "/onboarding")

	feature.Fake(client.Context(), features.OwnerOnboarding, false)
	ownerClient.Get(orgPath(org.ID, "/ping")).AssertOK()
	client.AssertNothingReported()
}

// TestWebxMappingOverHTTP proves the error-to-response contract end to end.
func TestWebxMappingOverHTTP(t *testing.T) {
	client, _, org := newOrg(t)
	_ = org

	client.From("/elsewhere").Get("/boom/toast").AssertRedirectBack().AssertSessionHas("inertia.flash_data", map[string]string{
		"error": `"Nie można wykonać tej czynności."`,
	})
	client.Get("/boom/notfound").AssertNotFound()
	client.Get("/boom/deny").AssertForbidden()
	client.Post("/boom/invalid", url.Values{}).AssertInvalid("name")
	client.AssertNothingReported()
}
