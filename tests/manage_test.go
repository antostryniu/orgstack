package tests

import (
	"errors"
	"testing"

	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
)

func TestGetOrganization(t *testing.T) {
	client, _, org := newOrg(t)

	got, err := orgs.GetOrganization(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != org.ID || got.Name != org.Name {
		t.Errorf("expected the org back, got %+v", got)
	}
	if _, err := orgs.GetOrganization(client.Context(), 999999); !errors.Is(err, orgs.ErrOrganizationNotFound) {
		t.Errorf("expected ErrOrganizationNotFound, got %v", err)
	}
}

func TestUpdateOrganization(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	logo := "https://example.com/logo.png"
	updated, err := orgs.UpdateOrganization(client.Context(), org.ID, owner.ID, "Renamed", &logo)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Renamed" || updated.Logo == nil || *updated.Logo != logo {
		t.Errorf("expected renamed org with logo, got %+v", updated)
	}

	if _, err := orgs.UpdateOrganization(client.Context(), org.ID, owner.ID, "  ", nil); err == nil {
		t.Error("expected blank name error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("name")) == 0 {
			t.Errorf("expected a name field error, got %v", err)
		}
	}
	if _, err := orgs.UpdateOrganization(client.Context(), org.ID, memberUser.ID, "Nope", nil); err == nil {
		t.Error("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if _, err := orgs.UpdateOrganization(client.Context(), org.ID, outsider.ID, "Nope", nil); err == nil {
		t.Error("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	if _, err := orgs.UpdateOrganization(client.Context(), 999999, owner.ID, "Nope", nil); err == nil {
		t.Error("expected missing org error")
	}
}

func TestUpdateOrganizationCompletesOnboarding(t *testing.T) {
	client := New(t)
	owner := client.Create(UserFactory)
	org, res, err := orgs.ProvisionOrganization(client.Context(), orgs.Provision{Email: owner.Email})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), owner.ID, owner.Email, res.RawToken); err != nil {
		t.Fatal(err)
	}
	if org.OnboardedAt != nil {
		t.Fatal("expected pending org")
	}
	updated, err := orgs.UpdateOrganization(client.Context(), org.ID, owner.ID, "Named!", nil)
	if err != nil {
		t.Fatal(err)
	}
	if updated.OnboardedAt == nil {
		t.Error("expected naming a pending org to complete onboarding")
	}
	if updated.Logo != nil {
		t.Error("expected nil logo to clear")
	}
}

func TestDeleteOrganization(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	outsider := client.Create(UserFactory)

	if err := orgs.DeleteOrganization(client.Context(), org.ID, outsider.ID); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	if err := orgs.DeleteOrganization(client.Context(), org.ID, memberUser.ID); err == nil {
		t.Fatal("expected member error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if err := orgs.DeleteOrganization(client.Context(), org.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.GetOrganization(client.Context(), org.ID); !errors.Is(err, orgs.ErrOrganizationNotFound) {
		t.Errorf("expected org gone, got %v", err)
	}
	if m, err := orgs.FindMember(client.Context(), org.ID, owner.ID); err != nil || m != nil {
		t.Errorf("expected memberships cascaded, got %v %v", m, err)
	}
	if exists, err := model.Query[models.Team]().WhereEq("id", team.ID).Exists(client.Context()); err != nil || exists {
		t.Errorf("expected teams cascaded, got %v %v", exists, err)
	}
}

func TestAddMember(t *testing.T) {
	client, owner, org := newOrg(t)
	plain := joinOrg(t, client, org.ID, owner.ID, "plain@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)
	newcomer := client.Create(UserFactory)

	if err := orgs.AddMember(client.Context(), org.ID, owner.ID, newcomer.ID, orgs.RoleMember); err != nil {
		t.Fatal(err)
	}
	if got := mustMember(t, client, org.ID, newcomer.ID).Role; got != string(orgs.RoleMember) {
		t.Errorf("expected member role, got %q", got)
	}
	if err := orgs.AddMember(client.Context(), org.ID, owner.ID, newcomer.ID, orgs.RoleMember); err == nil {
		t.Fatal("expected duplicate error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("user_id")) == 0 {
			t.Errorf("expected a user_id field error, got %v", err)
		}
	}
	if err := orgs.AddMember(client.Context(), org.ID, owner.ID, outsider.ID, "nope"); err == nil {
		t.Fatal("expected unknown role error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("role")) == 0 {
			t.Errorf("expected a role field error, got %v", err)
		}
	}
	if err := orgs.AddMember(client.Context(), org.ID, plain.ID, outsider.ID, orgs.RoleMember); err == nil {
		t.Fatal("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if err := orgs.AddMember(client.Context(), org.ID, outsider.ID, plain.ID, orgs.RoleMember); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	// Owner-role adds stay owner-only, like invites.
	if err := orgs.AddMember(client.Context(), org.ID, plain.ID, outsider.ID, orgs.RoleOwner); err == nil {
		t.Fatal("expected owner-only error")
	}
	if err := orgs.AddMember(client.Context(), org.ID, owner.ID, outsider.ID, orgs.RoleOwner); err != nil {
		t.Fatalf("expected owner to add owner, got %v", err)
	}
}

func TestRejectInvitation(t *testing.T) {
	client, owner, org := newOrg(t)
	invited := client.Create(UserFactory)
	other := client.Create(UserFactory)

	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, invited.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.RejectInvitation(client.Context(), res.Invitation.ID, other.Email); err == nil {
		t.Fatal("expected wrong-email rejection to fail")
	} else if !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected ErrInvitationNotFound, got %v", err)
	}
	if err := orgs.RejectInvitation(client.Context(), res.Invitation.ID, invited.Email); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), invited.ID, invited.Email, res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected rejected invite to be dead, got %v", err)
	}
	if err := orgs.RejectInvitation(client.Context(), 999999, invited.Email); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected ErrInvitationNotFound for unknown id, got %v", err)
	}
}

func TestListInvitations(t *testing.T) {
	client, owner, org := newOrg(t)
	plain := joinOrg(t, client, org.ID, owner.ID, "plain@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	a := client.Create(UserFactory)
	b := client.Create(UserFactory)
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, a.Email, orgs.RoleMember); err != nil {
		t.Fatal(err)
	}
	resB, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, b.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	// Accepted invites leave the list.
	if _, err := orgs.AcceptInvitation(client.Context(), b.ID, b.Email, resB.RawToken); err != nil {
		t.Fatal(err)
	}
	list, err := orgs.ListInvitations(client.Context(), org.ID, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Email != a.Email {
		t.Errorf("expected only the pending invite, got %v", list)
	}
	if _, err := orgs.ListInvitations(client.Context(), org.ID, plain.ID); err == nil {
		t.Fatal("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if _, err := orgs.ListInvitations(client.Context(), org.ID, outsider.ID); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
}

func TestListUserInvitations(t *testing.T) {
	client, owner, org := newOrg(t)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	mine := client.Create(UserFactory)
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, mine.Email, orgs.RoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.InviteMember(client.Context(), otherOrg.ID, owner.ID, mine.Email, orgs.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	// Accepted and expired invites are excluded.
	done, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "done@example.com", orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	doneUser := client.Create(UserFactory, func(u *User) { u.Email = "done@example.com" })
	if _, err := orgs.AcceptInvitation(client.Context(), doneUser.ID, doneUser.Email, done.RawToken); err != nil {
		t.Fatal(err)
	}

	list, err := orgs.ListUserInvitations(client.Context(), mine.Email)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 pending invites across orgs, got %v", list)
	}
	empty, err := orgs.ListUserInvitations(client.Context(), "nobody@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Errorf("expected no invites, got %v", empty)
	}
	blank, err := orgs.ListUserInvitations(client.Context(), "   ")
	if err != nil {
		t.Fatal(err)
	}
	if len(blank) != 0 {
		t.Errorf("expected no invites for blank email, got %v", blank)
	}
}

func TestListTeams(t *testing.T) {
	client, owner, org := newOrg(t)
	outsider := client.Create(UserFactory)

	if _, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Zulu"); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Alpha"); err != nil {
		t.Fatal(err)
	}
	teams, err := orgs.ListTeams(client.Context(), org.ID, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(teams) != 2 || teams[0].Name != "Alpha" || teams[1].Name != "Zulu" {
		t.Errorf("expected name-ordered teams, got %v", teams)
	}
	if _, err := orgs.ListTeams(client.Context(), org.ID, outsider.ID); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
}

func TestListTeamMembers(t *testing.T) {
	client, owner, org := newOrg(t)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, team.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	members, err := orgs.ListTeamMembers(client.Context(), org.ID, owner.ID, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 1 || members[0].UserID != memberUser.ID {
		t.Errorf("expected the one team member, got %v", members)
	}
	if _, err := orgs.ListTeamMembers(client.Context(), org.ID, outsider.ID, team.ID); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	// Cross-org team IDs read as 404, like the other team paths.
	if _, err := orgs.ListTeamMembers(client.Context(), otherOrg.ID, owner.ID, team.ID); err == nil {
		t.Fatal("expected cross-org error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
}

func TestListUserTeams(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	a, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "B"); err != nil {
		t.Fatal(err)
	}
	if err := orgs.AddTeamMember(client.Context(), org.ID, owner.ID, a.ID, memberUser.ID); err != nil {
		t.Fatal(err)
	}
	teams, err := orgs.ListUserTeams(client.Context(), org.ID, owner.ID, memberUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(teams) != 1 || teams[0].Name != "A" {
		t.Errorf("expected only team A, got %v", teams)
	}
	mine, err := orgs.ListUserTeams(client.Context(), org.ID, memberUser.ID, memberUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 {
		t.Errorf("expected own teams to list, got %v", mine)
	}
	if _, err := orgs.ListUserTeams(client.Context(), org.ID, outsider.ID, memberUser.ID); err == nil {
		t.Fatal("expected outsider-actor error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	none, err := orgs.ListUserTeams(client.Context(), org.ID, owner.ID, outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Errorf("expected no teams, got %v", none)
	}
}

func TestUpdateTeam(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Taken"); err != nil {
		t.Fatal(err)
	}
	renamed, err := orgs.UpdateTeam(client.Context(), org.ID, owner.ID, team.ID, "Stars")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Name != "Stars" {
		t.Errorf("expected renamed team, got %q", renamed.Name)
	}
	if _, err := orgs.UpdateTeam(client.Context(), org.ID, owner.ID, team.ID, "Taken"); err == nil {
		t.Fatal("expected taken-name error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("name")) == 0 {
			t.Errorf("expected a name field error, got %v", err)
		}
	}
	if _, err := orgs.UpdateTeam(client.Context(), org.ID, owner.ID, team.ID, "  "); err == nil {
		t.Fatal("expected blank name error")
	}
	if _, err := orgs.UpdateTeam(client.Context(), org.ID, memberUser.ID, team.ID, "Nope"); err == nil {
		t.Fatal("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if _, err := orgs.UpdateTeam(client.Context(), org.ID, outsider.ID, team.ID, "Nope"); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	if _, err := orgs.UpdateTeam(client.Context(), otherOrg.ID, owner.ID, team.ID, "Nope"); err == nil {
		t.Fatal("expected cross-org error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
}

func TestUpdateDeleteCustomRole(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}

	role, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "support", []orgs.Permission{"member:read"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "second", []orgs.Permission{"member:read"}); err != nil {
		t.Fatal(err)
	}
	updated, err := orgs.UpdateCustomRole(client.Context(), org.ID, owner.ID, role.ID, "helper", []orgs.Permission{"member:read", "member:invite"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "helper" {
		t.Errorf("expected renamed role, got %q", updated.Name)
	}
	holder := joinOrg(t, client, org.ID, owner.ID, "holder@example.com", orgs.Role("helper"))
	if ok, err := orgs.MemberHasPermission(client.Context(), org.ID, holder.ID, "member:invite"); err != nil || !ok {
		t.Errorf("expected updated permissions to apply, got %v %v", ok, err)
	}
	if _, err := orgs.UpdateCustomRole(client.Context(), org.ID, owner.ID, role.ID, "owner", nil); err == nil {
		t.Fatal("expected default-override error")
	}
	if _, err := orgs.UpdateCustomRole(client.Context(), org.ID, owner.ID, role.ID, "second", nil); err == nil {
		t.Fatal("expected taken-name error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("name")) == 0 {
			t.Errorf("expected a name field error, got %v", err)
		}
	}
	if _, err := orgs.UpdateCustomRole(client.Context(), otherOrg.ID, owner.ID, role.ID, "x", nil); err == nil {
		t.Fatal("expected cross-org error")
	} else if !errors.Is(err, orgs.ErrUnknownRole) {
		t.Errorf("expected ErrUnknownRole, got %v", err)
	}
	if _, err := orgs.UpdateCustomRole(client.Context(), org.ID, memberUser.ID, role.ID, "x", nil); err == nil {
		t.Fatal("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if _, err := orgs.UpdateCustomRole(client.Context(), org.ID, outsider.ID, role.ID, "x", nil); err == nil {
		t.Fatal("expected outsider error")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}

	if err := orgs.DeleteCustomRole(client.Context(), org.ID, memberUser.ID, role.ID); err == nil {
		t.Fatal("expected permission error")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
	if err := orgs.DeleteCustomRole(client.Context(), otherOrg.ID, owner.ID, role.ID); !errors.Is(err, orgs.ErrUnknownRole) {
		t.Errorf("expected ErrUnknownRole for cross-org delete, got %v", err)
	}
	if err := orgs.DeleteCustomRole(client.Context(), org.ID, owner.ID, role.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.GetRolePermissions(client.Context(), org.ID, "helper"); !errors.Is(err, orgs.ErrUnknownRole) {
		t.Errorf("expected role gone, got %v", err)
	}
	can, err := orgs.PermissionMap(client.Context(), org.ID, holder.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(can) != 0 {
		t.Errorf("expected holder of deleted role to lose permissions, got %v", can)
	}
}
