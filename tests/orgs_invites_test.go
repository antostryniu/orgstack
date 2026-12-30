package tests

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

func TestSeatLimitBlocksSixthInvite(t *testing.T) {
	// Free plan allows 5 seats (members + pending invites). Fill the org,
	// then the next invite must fail on the email field.
	client, owner, org := newOrg(t)
	for range 4 {
		u := client.Create(UserFactory)
		if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, u.Email, orgs.RoleMember); err != nil {
			t.Fatalf("expected invite to succeed while under plan limit: %v", err)
		}
	}

	overflowUser := client.Create(UserFactory)
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, overflowUser.Email, orgs.RoleMember); err == nil {
		t.Fatal("expected seat limit error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) {
			t.Fatalf("expected *orgs.InvalidInput, got %T", err)
		}
		if len(invalid.Fields.Messages("email")) == 0 {
			t.Error("expected the limit error on the email field")
		}
	}

	if got, err := orgs.RemainingSeats(client.Context(), org.ID); err != nil {
		t.Fatal(err)
	} else if got != 0 {
		t.Errorf("expected 0 remaining seats, got %d", got)
	}
}

// TestAcceptRechecksSeats crafts an over-quota state no invite flow can
// produce (InviteMember blocks at the door), then proves the accept
// transaction still refuses — the burst-accept quota bypass stays closed.
func TestAcceptRechecksSeats(t *testing.T) {
	client, owner, org := newOrg(t)

	// Owner + 5 crafted pendings = 6 against a quota of 5.
	for _, email := range []string{"a@x.com", "b@x.com", "c@x.com", "d@x.com", "e@x.com"} {
		inv := models.OrganizationInvitation{
			OrganizationID: org.ID,
			Email:          email,
			Role:           string(orgs.RoleMember),
			TokenHash:      orgs.HashInviteToken("tok-" + email),
			ExpiresAt:      time.Now().Add(time.Hour),
			InvitedByID:    &owner.ID,
		}
		if err := model.Create(client.Context(), &inv); err != nil {
			t.Fatal(err)
		}
	}
	victim := client.Create(UserFactory, func(u *User) { u.Email = "a@x.com" })
	if _, err := orgs.AcceptInvitation(client.Context(), victim.ID, victim.Email, "tok-a@x.com"); err == nil {
		t.Fatal("expected seat error inside accept transaction")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("email")) == 0 {
			t.Errorf("expected an email field error, got %v", err)
		}
	}

	// Already-members skip the re-check: a crafted pending invite for the
	// owner's own email still accepts in an over-quota org, so a member is
	// never locked out of an org that filled up after they joined.
	dup := models.OrganizationInvitation{
		OrganizationID: org.ID,
		Email:          owner.Email,
		Role:           string(orgs.RoleMember),
		TokenHash:      orgs.HashInviteToken("tok-owner-dup"),
		ExpiresAt:      time.Now().Add(time.Hour),
		InvitedByID:    &owner.ID,
	}
	if err := model.Create(client.Context(), &dup); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), owner.ID, owner.Email, "tok-owner-dup"); err != nil {
		t.Errorf("expected member re-accept to skip the seat check, got %v", err)
	}
}

// TestExpiredInvitesFreeSeats proves PendingInviteCount ignores expired
// rows: an org full of dead invites still has room.
func TestExpiredInvitesFreeSeats(t *testing.T) {
	client, owner, org := newOrg(t)

	for _, email := range []string{"a@x.com", "b@x.com", "c@x.com", "d@x.com"} {
		inv := models.OrganizationInvitation{
			OrganizationID: org.ID,
			Email:          email,
			Role:           string(orgs.RoleMember),
			TokenHash:      orgs.HashInviteToken("dead-" + email),
			ExpiresAt:      time.Now().Add(-time.Hour),
			InvitedByID:    &owner.ID,
		}
		if err := model.Create(client.Context(), &inv); err != nil {
			t.Fatal(err)
		}
	}
	fresh := client.Create(UserFactory)
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, fresh.Email, orgs.RoleMember); err != nil {
		t.Fatalf("expired invites must free their seats: %v", err)
	}
}

func TestUnlimitedPlanSkipsSeatChecks(t *testing.T) {
	client, owner, org := newOrg(t)
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "enterprise"}); err != nil {
		t.Fatal(err)
	}
	if got, err := orgs.RemainingSeats(client.Context(), org.ID); err != nil {
		t.Fatal(err)
	} else if got != subs.Unlimited {
		t.Errorf("expected Unlimited, got %d", got)
	}
	// Ten invites against a quota of 5 must all succeed on unlimited.
	for range 10 {
		u := client.Create(UserFactory)
		if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, u.Email, orgs.RoleMember); err != nil {
			t.Fatalf("unlimited plan must not block invites: %v", err)
		}
	}
}

func TestResendInvitation(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := client.Create(UserFactory)

	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, memberUser.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}

	resent, err := orgs.ResendInvitation(client.Context(), org.ID, owner.ID, res.Invitation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resent.RawToken == "" || resent.RawToken == res.RawToken {
		t.Error("expected a fresh token after resend")
	}
	if resent.Invitation.ExpiresAt.Before(res.Invitation.ExpiresAt) {
		t.Error("expected expiry to be extended after resend")
	}

	if _, err := orgs.AcceptInvitation(client.Context(), memberUser.ID, memberUser.Email, res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected old token to be dead, got %v", err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), memberUser.ID, memberUser.Email, resent.RawToken); err != nil {
		t.Errorf("expected new token to work, got %v", err)
	}

	// A member without invite permission cannot resend.
	plain := joinOrg(t, client, org.ID, owner.ID, "plain@example.com", orgs.RoleMember)
	if _, err := orgs.ResendInvitation(client.Context(), org.ID, plain.ID, resent.Invitation.ID); err == nil {
		t.Error("expected permission error on resend")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403, got %d", got)
	}
}

func TestCancelInvitation(t *testing.T) {
	client, owner, org := newOrg(t)

	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "pending@example.com", orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.CancelInvitation(client.Context(), org.ID, owner.ID, res.Invitation.ID); err != nil {
		t.Fatal(err)
	}

	cancelled := client.Create(UserFactory, func(u *User) { u.Email = "pending@example.com" })
	if _, err := orgs.AcceptInvitation(client.Context(), cancelled.ID, cancelled.Email, res.RawToken); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected cancelled token to be dead, got %v", err)
	}
	if _, err := orgs.ResendInvitation(client.Context(), org.ID, owner.ID, res.Invitation.ID); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected resend of cancelled invite to fail, got %v", err)
	}
}

func TestPruneExpiredInvitations(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := client.Create(UserFactory)

	expired := models.OrganizationInvitation{
		OrganizationID: org.ID,
		Email:          "gone@example.com",
		Role:           string(orgs.RoleMember),
		TokenHash:      "expired-token-hash",
		ExpiresAt:      time.Now().Add(-time.Hour),
		InvitedByID:    &owner.ID,
	}
	if err := model.Create(client.Context(), &expired); err != nil {
		t.Fatal(err)
	}
	active, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, memberUser.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}

	removed, err := orgs.PruneExpiredInvitations(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Errorf("expected 1 pruned invite, got %d", removed)
	}
	stillThere, err := model.Query[models.OrganizationInvitation]().
		WhereEq("id", active.Invitation.ID).
		Exists(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !stillThere {
		t.Error("expected the active invite to survive pruning")
	}
}

func TestCustomRoles(t *testing.T) {
	client, owner, org := newOrg(t)

	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "Support", []orgs.Permission{"member:read", "project:write"}); err != nil {
		t.Fatal(err)
	}
	// Unknown-to-the-library permissions are accepted: the vocabulary is open.
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "owner", nil); err == nil {
		t.Fatal("expected default-override error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("name")) == 0 {
			t.Errorf("expected a typed name error, got %v", err)
		}
	}
	// Case variants collide too: names are lowercased before the check.
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "Owner", nil); err == nil {
		t.Fatal("expected case-variant default-override error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("name")) == 0 {
			t.Errorf("expected a typed name error, got %v", err)
		}
	}
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "  ", []orgs.Permission{"member:read"}); err == nil {
		t.Error("expected blank name error")
	}
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "empty", []orgs.Permission{"  "}); err == nil {
		t.Error("expected blank permission error")
	}

	roles, err := orgs.AvailableRoles(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range roles {
		if r == "support" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected support in available roles, got %v", roles)
	}

	memberUser := joinOrg(t, client, org.ID, owner.ID, "support@example.com", orgs.Role("support"))
	can, err := orgs.PermissionMap(client.Context(), org.ID, memberUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !can["member:read"] || !can["project:write"] || can["member:invite"] {
		t.Errorf("expected custom role permissions, got %v", can)
	}
	if ok, err := orgs.MemberHasPermission(client.Context(), org.ID, memberUser.ID, "project:write"); err != nil || !ok {
		t.Errorf("expected custom permission grant, got %v %v", ok, err)
	}
}

func TestPermissionMapSemantics(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	ownerCan, err := orgs.PermissionMap(client.Context(), org.ID, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ownerCan["member:invite"] {
		t.Error("expected owners to see member:invite")
	}
	// PermissionMap answers the known vocabulary (defaults + custom rows);
	// the open-ended check is MemberHasPermission, where the owner wildcard
	// grants even permissions nothing defines.
	if ok, err := orgs.MemberHasPermission(client.Context(), org.ID, owner.ID, "anything:at-all"); err != nil || !ok {
		t.Errorf("expected owner wildcard to grant unknown permissions, got %v %v", ok, err)
	}
	memberCan, err := orgs.PermissionMap(client.Context(), org.ID, memberUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if memberCan["member:invite"] || !memberCan["member:read"] {
		t.Error("expected plain member to miss member:invite but hold member:read")
	}

	outsider := client.Create(UserFactory)
	outsiderCan, err := orgs.PermissionMap(client.Context(), org.ID, outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(outsiderCan) != 0 {
		t.Errorf("expected empty map for non-members, got %v", outsiderCan)
	}

	// A member whose role was deleted after assignment degrades to no
	// permissions instead of crashing the page.
	ghost := models.OrganizationMember{OrganizationID: org.ID, UserID: outsider.ID, Role: "ghost"}
	if err := model.Create(client.Context(), &ghost); err != nil {
		t.Fatal(err)
	}
	ghostCan, err := orgs.PermissionMap(client.Context(), org.ID, outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ghostCan) != 0 {
		t.Errorf("expected empty map for deleted role, got %v", ghostCan)
	}
	if _, err := orgs.GetRolePermissions(client.Context(), org.ID, "ghost"); !errors.Is(err, orgs.ErrUnknownRole) {
		t.Errorf("expected ErrUnknownRole, got %v", err)
	}
}

func TestRequirePermissionStatuses(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	if err := orgs.RequirePermission(client.Context(), org.ID, owner.ID, orgs.PermMemberManage); err != nil {
		t.Errorf("owner should hold member:manage, got %v", err)
	}
	if err := orgs.RequirePermission(client.Context(), org.ID, memberUser.ID, orgs.PermMemberManage); err == nil {
		t.Error("expected deny for member without permission")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403 for member without permission, got %d", got)
	}
	if err := orgs.RequirePermission(client.Context(), org.ID, outsider.ID, orgs.PermMemberRead); err == nil {
		t.Error("expected deny for outsider")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 for outsider, got %d", got)
	}
	// Unknown-role members error loudly on direct checks (use PermissionMap
	// for the tolerant page path).
	ghost := models.OrganizationMember{OrganizationID: org.ID, UserID: outsider.ID, Role: "ghost"}
	if err := model.Create(client.Context(), &ghost); err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.MemberHasPermission(client.Context(), org.ID, outsider.ID, orgs.PermMemberRead); !errors.Is(err, orgs.ErrUnknownRole) {
		t.Errorf("expected ErrUnknownRole, got %v", err)
	}
}

func TestInviteWithTeamAssignsOnAccept(t *testing.T) {
	client, owner, org := newOrg(t)
	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	student := client.Create(UserFactory)
	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, student.Email, orgs.RoleMember, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orgs.AcceptInvitation(client.Context(), student.ID, student.Email, res.RawToken); err != nil {
		t.Fatal(err)
	}
	exists, err := model.Query[models.TeamMember]().
		WhereEq("team_id", team.ID).
		WhereEq("user_id", student.ID).
		Exists(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Error("expected team assignment to carry over on accept")
	}
}

func TestInviteWithTeamValidation(t *testing.T) {
	client, owner, org := newOrg(t)
	otherOrg, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	_ = otherOrg

	// Cross-org team is rejected.
	if _, err := orgs.InviteMember(client.Context(), otherOrg.ID, owner.ID, "a@x.com", orgs.RoleMember, team.ID); err == nil {
		t.Error("expected cross-org team rejection")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("team_id")) == 0 {
			t.Errorf("expected a team_id field error, got %v", err)
		}
	}
	// Non-members cannot ride along on a team invite.
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "b@x.com", orgs.RoleAdmin, team.ID); err == nil {
		t.Error("expected member-only team error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("team_id")) == 0 {
			t.Errorf("expected a team_id field error, got %v", err)
		}
	}
	// Unknown team is rejected.
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "c@x.com", orgs.RoleMember, 999999); err == nil {
		t.Error("expected unknown team error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("team_id")) == 0 {
			t.Errorf("expected a team_id field error, got %v", err)
		}
	}
	// An inviter with member:invite but without team:manage cannot smuggle
	// members into a team.
	if _, err := orgs.CreateCustomRole(client.Context(), org.ID, owner.ID, "inviter", []orgs.Permission{orgs.PermMemberInvite}); err != nil {
		t.Fatal(err)
	}
	limited := joinOrg(t, client, org.ID, owner.ID, "limited@example.com", orgs.Role("inviter"))
	if _, err := orgs.InviteMember(client.Context(), org.ID, limited.ID, "d@x.com", orgs.RoleMember, team.ID); err == nil {
		t.Error("expected team-permission error")
	} else {
		var invalid *orgs.InvalidInput
		if !errors.As(err, &invalid) || len(invalid.Fields.Messages("team_id")) == 0 {
			t.Errorf("expected a team_id field error, got %v", err)
		}
	}
}

func TestInviteTeamDeletedBeforeAcceptSkips(t *testing.T) {
	client, owner, org := newOrg(t)
	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatal(err)
	}
	student := client.Create(UserFactory)
	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, student.Email, orgs.RoleMember, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := orgs.DeleteTeam(client.Context(), org.ID, owner.ID, team.ID); err != nil {
		t.Fatal(err)
	}
	// Accept still succeeds; only the team assignment is skipped.
	if _, err := orgs.AcceptInvitation(client.Context(), student.ID, student.Email, res.RawToken); err != nil {
		t.Fatalf("expected accept to survive a deleted team, got %v", err)
	}
}

func TestBulkInvite(t *testing.T) {
	client, owner, org := newOrg(t)
	member := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	if _, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, "pending@example.com", orgs.RoleMember); err != nil {
		t.Fatal(err)
	}

	results, err := orgs.BulkInvite(client.Context(), org.ID, owner.ID, []orgs.BulkInviteItem{
		{Email: "new@example.com", Role: orgs.RoleMember},
		{Email: member.Email, Role: orgs.RoleMember},
		{Email: "pending@example.com", Role: orgs.RoleMember},
		{Email: "not-an-email", Role: orgs.RoleMember},
		{Email: "other@example.com", Role: "nope"},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []orgs.BulkInviteStatus{
		orgs.BulkInviteSent,
		orgs.BulkInviteAlreadyMember,
		orgs.BulkInviteAlreadyInvited,
		orgs.BulkInviteFailed,
		orgs.BulkInviteFailed,
	}
	if len(results) != len(want) {
		t.Fatalf("expected %d results, got %d", len(want), len(results))
	}
	for i, status := range want {
		if results[i].Status != status {
			t.Errorf("row %d (%s): expected %s, got %s", i, results[i].Email, status, results[i].Status)
		}
	}
	if results[0].RawToken == "" {
		t.Error("expected a raw token on sent rows")
	}
	if results[1].RawToken != "" || results[2].RawToken != "" {
		t.Error("only sent rows carry tokens")
	}
	// No fail-fast: the last row failed, but the first row still invited.
	exists, err := model.Query[models.OrganizationInvitation]().
		WhereEq("organization_id", org.ID).
		WhereEq("email", "new@example.com").
		Exists(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Error("expected the first row's invite to persist despite later failures")
	}
}

func TestBulkInviteRespectsSeatLimit(t *testing.T) {
	client, owner, org := newOrg(t)

	var overflow *orgs.SeatLimitError
	_, err := orgs.BulkInvite(client.Context(), org.ID, owner.ID, []orgs.BulkInviteItem{
		{Email: "a@x.com", Role: orgs.RoleMember},
		{Email: "b@x.com", Role: orgs.RoleMember},
		{Email: "c@x.com", Role: orgs.RoleMember},
		{Email: "d@x.com", Role: orgs.RoleMember},
		{Email: "e@x.com", Role: orgs.RoleMember},
	})
	if !errors.As(err, &overflow) {
		t.Fatalf("expected *orgs.SeatLimitError for 5 new seats against 4 free, got %v", err)
	}
	if overflow.Remaining != 4 {
		t.Errorf("expected 4 remaining, got %d", overflow.Remaining)
	}
	// The whole batch is rejected: nothing was created.
	n, err := orgs.PendingInviteCount(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("expected zero invites after rejected batch, got %d", n)
	}
}

func TestBulkInviteDuplicateEmailsInOneBatch(t *testing.T) {
	client, owner, org := newOrg(t)

	results, err := orgs.BulkInvite(client.Context(), org.ID, owner.ID, []orgs.BulkInviteItem{
		{Email: "dup@example.com", Role: orgs.RoleMember},
		{Email: "dup@example.com", Role: orgs.RoleMember},
		{Email: "bad-email", Role: orgs.RoleMember},
		{Email: "bad-email", Role: orgs.RoleMember},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}
	if results[0].Status != orgs.BulkInviteSent || results[0].RawToken == "" {
		t.Errorf("expected first dup sent with a token, got %+v", results[0])
	}
	if results[1].Status != orgs.BulkInviteAlreadyInvited || results[1].RawToken != "" {
		t.Errorf("expected second dup alreadyInvited without a token, got %+v", results[1])
	}
	// Invalid rows fail individually, even when repeated.
	if results[2].Status != orgs.BulkInviteFailed || results[3].Status != orgs.BulkInviteFailed {
		t.Errorf("expected both invalid rows failed, got %+v", results[2:4])
	}
	// Only one invite exists and the first token is the live one.
	n, err := model.Query[models.OrganizationInvitation]().WhereEq("organization_id", org.ID).WhereEq("email", "dup@example.com").Count(client.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("expected exactly one invite for the dup email, got %d", n)
	}
	dupUser := client.Create(UserFactory, func(u *User) { u.Email = "dup@example.com" })
	if _, err := orgs.AcceptInvitation(client.Context(), dupUser.ID, dupUser.Email, results[0].RawToken); err != nil {
		t.Errorf("expected the first token to stay live, got %v", err)
	}
}

func TestTeamsCallerGatesContract(t *testing.T) {
	// Pinned contract (see the gating-contract note on the orgs package):
	// team functions enforce their own gate on the actor. An outsider
	// cannot create, a member without team:manage cannot either, and the
	// holder can.
	client, owner, org := newOrg(t)
	outsider := client.Create(UserFactory)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	if _, err := orgs.CreateTeam(client.Context(), org.ID, outsider.ID, "Sneaky"); err == nil {
		t.Error("expected outsider team creation to fail")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 for outsider, got %d", got)
	}
	if _, err := orgs.CreateTeam(client.Context(), org.ID, memberUser.ID, "Sneaky"); err == nil {
		t.Error("expected member without team:manage to fail")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403 for member without permission, got %d", got)
	}
	team, err := orgs.CreateTeam(client.Context(), org.ID, owner.ID, "Rockets")
	if err != nil {
		t.Fatalf("expected holder team creation to succeed, got %v", err)
	}
	if err := orgs.DeleteTeam(client.Context(), org.ID, owner.ID, team.ID); err != nil {
		t.Fatal(err)
	}
}

func TestLookupInviteByTokenHash(t *testing.T) {
	client, owner, org := newOrg(t)
	invited := client.Create(UserFactory)
	res, err := orgs.InviteMember(client.Context(), org.ID, owner.ID, invited.Email, orgs.RoleMember)
	if err != nil {
		t.Fatal(err)
	}

	found, err := orgs.LookupInviteByTokenHash(client.Context(), orgs.HashInviteToken(res.RawToken))
	if err != nil {
		t.Fatal(err)
	}
	if found.ID != res.Invitation.ID {
		t.Error("expected the invite back by token hash")
	}
	if _, err := orgs.LookupInviteByTokenHash(client.Context(), "nope"); !errors.Is(err, orgs.ErrInvitationNotFound) {
		t.Errorf("expected ErrInvitationNotFound, got %v", err)
	}

	h1 := orgs.HashInviteToken("abc")
	if h1 != orgs.HashInviteToken("abc") || len(h1) != 64 {
		t.Error("expected deterministic 64-hex hashes")
	}
	if strings.Contains(h1, "abc") {
		t.Error("hash must not contain the raw token")
	}
}

func TestProvisionAndPersonalOrgs(t *testing.T) {
	client := New(t)

	org, res, err := orgs.ProvisionOrganization(client.Context(), orgs.Provision{Email: "client@example.com", Name: ""})
	if err != nil {
		t.Fatal(err)
	}
	if org.OnboardedAt != nil {
		t.Error("provisioned org should be pending onboarding")
	}
	if org.CreatedByID != nil {
		t.Error("provisioned org should have no creator")
	}
	if org.Name == "" || res.RawToken == "" {
		t.Fatal("expected stub name and raw token")
	}
	if res.Invitation.Role != string(orgs.RoleOwner) || res.Invitation.InvitedByID != nil {
		t.Error("expected system-provisioned owner invite")
	}

	user := client.Create(UserFactory, func(u *User) { u.Email = "client@example.com" })
	accepted, err := orgs.AcceptInvitation(client.Context(), user.ID, user.Email, res.RawToken)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.ID != org.ID || accepted.OnboardedAt != nil {
		t.Error("org should still pend onboarding after accept")
	}
	if got := mustMember(t, client, org.ID, user.ID).Role; got != string(orgs.RoleOwner) {
		t.Errorf("expected owner after accept, got %q", got)
	}

	personal, err := orgs.CreatePersonalOrganization(client.Context(), user.ID, "Zoe")
	if err != nil {
		t.Fatal(err)
	}
	if personal.Name != "Zoe's Org" {
		t.Errorf("expected personal name, got %q", personal.Name)
	}
	anon, err := orgs.CreatePersonalOrganization(client.Context(), user.ID, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if anon.Name != "Personal" {
		t.Errorf("expected fallback name, got %q", anon.Name)
	}
}

func TestUserOrganizationsOrderedByName(t *testing.T) {
	client, owner, _ := newOrg(t)

	for _, name := range []string{"Zulu", "Alpha"} {
		if _, err := orgs.CreateOrganization(client.Context(), orgs.NewOrg{CreatedByID: &owner.ID, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	orgsList, err := orgs.UserOrganizations(client.Context(), owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgsList) != 3 || orgsList[0].Name != "Acme" || orgsList[1].Name != "Alpha" || orgsList[2].Name != "Zulu" {
		t.Errorf("expected name-ordered orgs, got %v", orgsList)
	}
	outsider := client.Create(UserFactory)
	empty, err := orgs.UserOrganizations(client.Context(), outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Errorf("expected no orgs, got %v", empty)
	}
}
