package tests

import (
	"testing"

	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// testConfig mirrors what orgstack.Register installs for the harness.
func testConfig() orgs.Config {
	return orgs.Config{
		Catalog:         subs.Catalog{Plans: TestPlans, DefaultPlan: "free"},
		FindUserByEmail: FindUserIDByEmail,
	}
}

// TestInviteWithoutUserLookupHook pins the documented fallback: with no
// FindUserByEmail hook the invite duplicate check is skipped. The invite
// succeeds (and a later accept for an existing member is a harmless
// no-op), instead of failing loudly.
func TestInviteWithoutUserLookupHook(t *testing.T) {
	client, owner, org := newOrg(t)

	bare := testConfig()
	bare.FindUserByEmail = nil
	orgs.Configure(bare)
	defer orgs.Configure(testConfig())

	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, owner.Email, orgs.RoleMember); err != nil {
		t.Fatalf("expected invite to skip the duplicate check without a hook, got %v", err)
	}
}
