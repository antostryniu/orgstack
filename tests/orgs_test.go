package tests

import (
	"errors"
	"testing"
	"time"

	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

func TestCreateOrganizationMakesOwnerAndGrantsPlan(t *testing.T) {
	client, owner, org := newOrg(t)

	m := mustMember(t, client, org.ID, owner.ID)
	if m.Role != string(orgs.RoleOwner) {
		t.Errorf("creator should be owner, got %s", m.Role)
	}
	if org.OnboardedAt == nil {
		t.Error("self-serve org should be onboarded at creation")
	}
	plan, sub, err := subs.CurrentPlan(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Slug != "free" || sub.Plan != "free" || !sub.IsActive() {
		t.Errorf("expected active free grant, got %+v", sub)
	}
}

func TestCreateOrganizationRejectsBlankName(t *testing.T) {
	client, owner, _ := newOrg(t)

	if _, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "  "}); err == nil {
		t.Fatal("expected name error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) {
			t.Fatalf("expected *orgs.InvalidInput, got %T", err)
		}
		if len(invalid.Fields.Messages("name")) == 0 {
			t.Error("expected a name field error")
		}
	}
}

func TestInviteAcceptFlow(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := client.Create(UserFactory)

	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, memberUser.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if res.RawToken == "" {
		t.Fatal("expected raw token")
	}
	if len(res.Invitation.TokenHash) != 64 || res.Invitation.TokenHash == res.RawToken {
		t.Error("expected a 64-hex hash, never the raw token, in storage")
	}

	acceptedOrg, err := orgs.AcceptInvitation(client.Context(), memberUser.ID, memberUser.Email, res.RawToken)
	if err != nil {
		t.Fatal(err)
	}
	if acceptedOrg.ID != org.ID {
		t.Error("accepted wrong org")
	}
	if got := mustMember(t, client, org.ID, memberUser.ID).Role; got != string(orgs.RoleMember) {
		t.Errorf("expected member role, got %q", got)
	}

	// Reuse is dead: the token reads as not found, not "already used".
	if _, err := orgs.AcceptInvitation(client.Context(), memberUser.ID, memberUser.Email, res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected ErrInvitationNotFound on reuse, got %v", err)
	}
}

// TestInviteTokenOracleClosed asserts every bad-token path collapses to one
// 404 sentinel, so probers learn nothing from error differences.
func TestInviteTokenOracleClosed(t *testing.T) {
	client, owner, org := newOrg(t)
	invited := client.Create(UserFactory)
	other := client.Create(UserFactory)

	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, invited.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}

	// Every dead token reads the same: unknown, wrong email, expired.
	for name, tc := range map[string]struct {
		userID int64
		email  string
		token  string
	}{
		"unknown token": {invited.ID, invited.Email, "deadbeef"},
		"wrong email":   {other.ID, other.Email, res.RawToken},
	} {
		if _, err := orgs.AcceptInvitation(client.Context(), tc.userID, tc.email, tc.token); !errors.Is(err, orgs.ErrInvitationNotFound) {
			t.Errorf("%s: expected ErrInvitationNotFound, got %v", name, err)
		}
	}

	// Expired token reads the same.
	inv := res.Invitation
	inv.ExpiresAt = time.Now().Add(-time.Hour)
	if err := model.Save(client.Context(), &inv); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), invited.ID, invited.Email, res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expired: expected ErrInvitationNotFound, got %v", err)
	}

	// Email mismatch is case-insensitive-equal (EqualFold), exact otherwise.
	if _, err := orgs.AcceptInvitation(client.Context(), invited.ID, "OTHER@example.com", res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("case-differing mismatch: expected ErrInvitationNotFound, got %v", err)
	}
}

func TestInviteValidation(t *testing.T) {
	client, owner, org := newOrg(t)

	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "member@example.com", "nope"); err == nil {
		t.Fatal("expected unknown role error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) {
			t.Fatalf("expected *orgs.InvalidInput, got %T", err)
		}
		if len(invalid.Fields.Messages("role")) == 0 {
			t.Error("expected a role field error")
		}
	}

	// A plain member inviting is a permission failure, never a field error.
	member := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	if _, err := orgs.InviteMember(client.Context(), org.ID, member.ID, "x@example.com", orgs.RoleMember); err == nil {
		t.Fatal("expected permission error")
	} else {
		var invalid *orgs.InvalidInput
		if errors.As(err, &invalid) {
			t.Errorf("permission failures must not be field errors, got %v", invalid.Fields)
		}
		if got := statusCode(t, err); got != 403 {
			t.Errorf("expected 403 for member without permission, got %d", got)
		}
	}

	// An outsider inviting reads as 404.
	outsider := client.Create(UserFactory)
	if _, err := orgs.InviteMember(client.Context(), org.ID, outsider.ID, "y@example.com", orgs.RoleMember); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 for outsider, got %d", got)
	}

	// An outsider with a bogus role still reads as 404: role names are not
	// enumerable without membership.
	if _, err := orgs.InviteMember(client.Context(), org.ID, outsider.ID, "z@example.com", "secret-role"); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 for outsider with bogus role, got %d", got)
	}
	// Re-inviting a member is a friendly field error, not a 500.
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, owner.Email, orgs.RoleMember); err == nil {
		t.Fatal("expected already-a-member error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("email")) == 0 {
			t.Errorf("expected an email field error, got %v", err)
		}
	}
}

func TestOnlyOwnersInviteOwners(t *testing.T) {
	client, owner, org := newOrg(t)
	admin := joinOrg(t, client, org.ID, owner.ID, "admin@example.com", orgs.RoleAdmin)
	outside := client.Create(UserFactory)

	if _, err := orgs.InviteMember(client.Context(), org.ID, admin.ID, outside.Email, orgs.RoleOwner); err == nil {
		t.Fatal("expected owner-only error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("role")) == 0 {
			t.Errorf("expected a typed role error, got %v", err)
		}
	}
}

func TestSetMemberRole(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	member := mustMember(t, client, org.ID, memberUser.ID)

	if err := orgs.SetMemberRole(client.Context(), org.ID, owner.ID, member.ID, orgs.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if got := mustMember(t, client, org.ID, memberUser.ID).Role; got != string(orgs.RoleAdmin) {
		t.Fatalf("expected admin after update, got %q", got)
	}

	if err := orgs.SetMemberRole(client.Context(), org.ID, owner.ID, member.ID, "nope"); err == nil {
		t.Error("expected unknown role error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("role")) == 0 {
			t.Errorf("expected a typed role error, got %v", err)
		}
	}

	// Admins cannot hand out the owner role.
	if err := orgs.SetMemberRole(client.Context(), org.ID, memberUser.ID, member.ID, orgs.RoleOwner); err == nil {
		t.Error("expected owner-only error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("role")) == 0 {
			t.Errorf("expected a typed role error, got %v", err)
		}
	}

	// Cannot demote the last owner.
	ownerMember := mustMember(t, client, org.ID, owner.ID)
	if err := orgs.SetMemberRole(client.Context(), org.ID, owner.ID, ownerMember.ID, orgs.RoleMember); err == nil {
		t.Error("expected last-owner error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("role")) == 0 {
			t.Errorf("expected a typed role error, got %v", err)
		}
	}
}

func TestLastOwnerProtection(t *testing.T) {
	client, owner, org := newOrg(t)
	admin := joinOrg(t, client, org.ID, owner.ID, "admin@example.com", orgs.RoleAdmin)
	other := client.Create(UserFactory)
	ownerMember := mustMember(t, client, org.ID, owner.ID)

	if err := orgs.RemoveMember(client.Context(), org.ID, admin.ID, ownerMember.ID); !errors.Is(err, orgs.ErrLastOwner) {
		t.Errorf("expected ErrLastOwner, got %v", err)
	}
	if err := orgs.RemoveMember(client.Context(), org.ID, owner.ID, ownerMember.ID); !errors.Is(err, orgs.ErrRemoveSelf) {
		t.Errorf("expected ErrRemoveSelf, got %v", err)
	}

	second := models.OrganizationMember{OrganizationID: org.ID, UserID: other.ID, Role: string(orgs.RoleOwner)}
	if err := model.Create(client.Context(), &second); err != nil {
		t.Fatal(err)
	}
	if err := orgs.RemoveMember(client.Context(), org.ID, other.ID, ownerMember.ID); err != nil {
		t.Errorf("should allow removing owner when another remains: %v", err)
	}
	if m, err := orgs.FindMember(client.Context(), org.ID, owner.ID); err != nil {
		t.Fatal(err)
	} else if m != nil {
		t.Error("expected removed owner membership to be gone")
	}
}

func TestLeaveOrganization(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	if err := orgs.LeaveOrganization(client.Context(), org.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	if m, err := orgs.FindMember(client.Context(), org.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	} else if m != nil {
		t.Error("expected membership to be gone after leave")
	}

	if err := orgs.LeaveOrganization(client.Context(), org.ID, owner.ID); !errors.Is(err, orgs.ErrLastOwner) {
		t.Errorf("expected ErrLastOwner, got %v", err)
	}

	// Leaving an org you never joined reads as 404, not 500.
	outsider := client.Create(UserFactory)
	if err := orgs.LeaveOrganization(client.Context(), org.ID, outsider.ID); err == nil {
		t.Fatal("expected error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
}

func TestRemoveMemberCascadesTeams(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	member := mustMember(t, client, org.ID, memberUser.ID)

	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Eng")
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, team.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}

	if err := orgs.RemoveMember(client.Context(), org.ID, owner.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	if m, err := orgs.FindMember(client.Context(), org.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	} else if m != nil {
		t.Fatal("expected organization membership to be removed")
	}
	stillThere, err := model.Query[models.TeamMember]().
		WhereEq("team_id", team.ID).
		WhereEq("user_id", memberUser.ID).
		Exists(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if stillThere {
		t.Error("expected team membership to be removed with the org membership")
	}
}

func TestTeams(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Eng")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "  "); err == nil {
		t.Error("expected blank team name error")
	}

	// Non-members cannot be added.
	outsider := client.Create(UserFactory)
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, team.ID, outsider.ID); err == nil {
		t.Fatal("expected non-member error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) {
			t.Errorf("expected *orgs.InvalidInput, got %T", err)
		}
	}

	// Double add is idempotent.
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, team.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, team.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := model.Query[models.TeamMember]().WhereEq("team_id", team.ID).WhereEq("user_id", memberUser.ID).Count(client.Context()); err != nil {
		t.Fatal(err)
	} else if n != 1 {
		t.Errorf("expected exactly one team membership, got %d", n)
	}

	if err := orgs.RemoveTeamMember(client.Context(), org.ID, owner.ID, team.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	if err := orgs.DeleteTeam(client.Context(), org.ID, owner.ID, team.ID); err != nil {
		t.Fatal(err)
	}
	if exists, err := model.Query[models.Team]().WhereEq("id", team.ID).Exists(client.Context()); err != nil {
		t.Fatal(err)
	} else if exists {
		t.Error("expected team to be deleted")
	}
}

// TestCrossTenantReadsAreNotFound proves team/member/invite IDs from another
// org can never act across tenants: every scoped write reads as 404 and
// the original rows survive.
func TestCrossTenantReadsAreNotFound(t *testing.T) {
	client, owner, org := newOrg(t)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	foreignMember := mustMember(t, client, org.ID, memberUser.ID)
	foreignTeam, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Foreign")
	if err != nil {
		t.Fatal(err)
	}
	foreignInvite, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "foreign@example.com", orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}

	if got := statusCode(t, mustErr(t, orgs.DeleteTeam(client.Context(), otherOrg.ID, owner.ID, foreignTeam.ID))); got != 404 {
		t.Errorf("cross-org team delete: expected 404, got %d", got)
	}
	// A member ID from another org reads as 404 at the library level, so
	// direct callers get the same answer as the MemberInOrg HTTP mapping.
	if got := statusCode(t, mustErr(t, orgs.RemoveMember(client.Context(), otherOrg.ID, owner.ID, foreignMember.ID))); got != 404 {
		t.Errorf("cross-org member remove: expected 404, got %d", got)
	}
	if got := statusCode(t, mustErr(t, orgs.SetMemberRole(client.Context(), otherOrg.ID, owner.ID, foreignMember.ID, orgs.RoleMember))); got != 404 {
		t.Errorf("cross-org role change: expected 404, got %d", got)
	}
	// CancelInvitation deletes by (id, org): a wrong org deletes zero rows
	// without error. The HTTP layer maps this via InviteInOrg (404) before
	// reaching here — the invariant is the original row surviving.
	if err := orgs.CancelInvitation(client.Context(), otherOrg.ID, owner.ID, foreignInvite.Invitation.ID); err != nil {
		t.Errorf("cross-org cancel: expected silent no-op, got %v", err)
	}
	if err := orgs.AddTeamMember(client.Context(), otherOrg.ID, owner.ID, foreignTeam.ID, memberUser.ID); err == nil {
		t.Error("expected cross-org team add to fail")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("cross-org team add: expected 404, got %d", got)
	}
	if m, err := orgs.FindMember(client.Context(), org.ID, memberUser.ID); err != nil || m == nil {
		t.Errorf("cross-org requests must not touch the original membership: %v", err)
	}
	if exists, err := model.Query[models.Team]().WhereEq("id", foreignTeam.ID).Exists(client.Context()); err != nil || !exists {
		t.Errorf("cross-org requests must not delete the original team: %v", err)
	}
	if exists, err := model.Query[models.OrganizationInvitation]().WhereEq("id", foreignInvite.Invitation.ID).Exists(client.Context()); err != nil || !exists {
		t.Errorf("cross-org requests must not delete the original invite: %v", err)
	}
}

func mustErr(t *testing.T, err error) error {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	return err
}
