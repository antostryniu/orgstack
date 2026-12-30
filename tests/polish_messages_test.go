package tests

import (
	"errors"
	"testing"

	"go.laravel.com/auth"

	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// User-facing messages in the library are Polish: field errors render in
// forms, Deny messages on the 403 page, and sentinel Error() strings can
// reach users verbatim through BulkInvite row messages, CLI output, and
// debug error pages. These tests pin representative copy from each channel
// so a new English message fails the suite instead of shipping quietly.

func TestSentinelMessagesArePolish(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"unknown role", orgs.ErrUnknownRole, "nieznana rola"},
		{"last owner", orgs.ErrLastOwner, "nie można usunąć ostatniego właściciela"},
		{"remove self", orgs.ErrRemoveSelf, "nie można usunąć samego siebie"},
		{"organization not found", orgs.ErrOrganizationNotFound, "nie znaleziono organizacji"},
		{"invitation not found", orgs.ErrInvitationNotFound, "nie znaleziono zaproszenia"},
		{"unknown plan", subs.ErrUnknownPlan, "nieznany pakiet"},
		{"no active subscription", subs.ErrNoActiveSubscription, "brak aktywnej subskrypcji"},
		{"invalid input", orgs.Invalid("name", "x"), "nieprawidłowe dane"},
		{"seat limit empty", &orgs.SeatLimitError{}, "Ta organizacja nie ma wolnych miejsc na nowe zaproszenia."},
		{"seat limit partial", &orgs.SeatLimitError{Remaining: 3}, "Za mało wolnych miejsc na ten import. Dostępne miejsca: 3."},
	}
	for _, tc := range cases {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("%s: expected %q, got %q", tc.name, tc.want, got)
		}
	}

	if err := (subs.Catalog{}).Validate(); err == nil || err.Error() != "subs: katalog nie zawiera żadnych pakietów" {
		t.Errorf("expected Polish catalog validation error, got %v", err)
	}
}

func fieldMessage(t *testing.T, err error, field string) string {
	t.Helper()
	var invalid *orgs.InvalidInput
	if !errors.As(err, &invalid) {
		t.Fatalf("expected *orgs.InvalidInput, got %T (%v)", err, err)
	}
	messages := invalid.Fields.Messages(field)
	if len(messages) == 0 {
		t.Fatalf("expected a %q field message, got %v", field, invalid.Fields)
	}
	return messages[0]
}

func TestFieldMessagesArePolish(t *testing.T) {
	client, owner, org := newOrg(t)
	ctx := client.Context()

	if _, err := orgs.CreateOrganization(ctx, orgs.NewOrg{Name: "  "}); err == nil {
		t.Fatal("expected empty org name to fail")
	} else if got := fieldMessage(t, err, "name"); got != "Nazwa jest wymagana." {
		t.Errorf("expected Polish name message, got %q", got)
	}

	// Duplicate custom-role names read as the same Polish field error
	// on create as on update, never as a raw database error.
	if _, err := orgs.CreateCustomRole(ctx, org.ID, owner.ID, "editor", nil); err != nil {
		t.Fatalf("expected first custom role to succeed, got %v", err)
	}
	if _, err := orgs.CreateCustomRole(ctx, org.ID, owner.ID, " Editor ", nil); err == nil {
		t.Fatal("expected duplicate custom role name to fail")
	} else if got := fieldMessage(t, err, "name"); got != "Ta nazwa jest już zajęta." {
		t.Errorf("expected Polish duplicate-name message, got %q", got)
	}

	// Duplicate team names read as the same Polish field error on create
	// as on update, never as a raw database error.
	if _, err := orgs.CreateTeam(ctx, org.ID, owner.ID, "Team A"); err != nil {
		t.Fatalf("expected first team to succeed, got %v", err)
	}
	if _, err := orgs.CreateTeam(ctx, org.ID, owner.ID, "Team A"); err == nil {
		t.Fatal("expected duplicate team name to fail")
	} else if got := fieldMessage(t, err, "name"); got != "Ta nazwa jest już zajęta." {
		t.Errorf("expected Polish duplicate-name message, got %q", got)
	}

	if _, err := orgs.InviteMember(ctx, org.ID, owner.ID, "not-an-email", orgs.RoleMember); err == nil {
		t.Fatal("expected invalid invite email to fail")
	} else if got := fieldMessage(t, err, "email"); got != "Podaj prawidłowy adres e-mail." {
		t.Errorf("expected Polish email message, got %q", got)
	}

	// The free plan allows 5 seats; the owner plus four pending invites
	// fill them, so the next invite hits the seat-limit field message.
	for _, email := range []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com"} {
		if _, err := orgs.InviteMember(ctx, org.ID, owner.ID, email, orgs.RoleMember); err != nil {
			t.Fatalf("expected invite for %s to succeed, got %v", email, err)
		}
	}
	if _, err := orgs.InviteMember(ctx, org.ID, owner.ID, "e@example.com", orgs.RoleMember); err == nil {
		t.Fatal("expected sixth seat to be rejected")
	} else if got := fieldMessage(t, err, "email"); got != "Ta organizacja osiągnęła limit członków." {
		t.Errorf("expected Polish seat-limit message, got %q", got)
	}
}

// TestSetMemberRoleMessagesArePolish pins the canonical library wording for
// the three SetMemberRole field errors. The library owns this copy: apps
// render InvalidInput verbatim, so there is exactly one text per failure
// and no per-call-site remapping (callers who need to distinguish failures
// match on the field, not on the message).
func TestSetMemberRoleMessagesArePolish(t *testing.T) {
	client, owner, org := newOrg(t)
	ctx := client.Context()
	ownerMembership := mustMember(t, client, org.ID, owner.ID)
	adminUser := joinOrg(t, client, org.ID, owner.ID, "admin@example.com", orgs.RoleAdmin)

	if err := orgs.SetMemberRole(ctx, org.ID, owner.ID, ownerMembership.ID, orgs.Role("bogus")); err == nil {
		t.Fatal("expected unknown role to fail")
	} else if got := fieldMessage(t, err, "role"); got != "Nieznana rola." {
		t.Errorf("expected Polish unknown-role message, got %q", got)
	}

	if err := orgs.SetMemberRole(ctx, org.ID, adminUser.ID, ownerMembership.ID, orgs.RoleOwner); err == nil {
		t.Fatal("expected non-owner owner-grant to fail")
	} else if got := fieldMessage(t, err, "role"); got != "Rolę właściciela może przypisać tylko właściciel." {
		t.Errorf("expected Polish owner-grant message, got %q", got)
	}

	if err := orgs.SetMemberRole(ctx, org.ID, owner.ID, ownerMembership.ID, orgs.RoleMember); err == nil {
		t.Fatal("expected last-owner demotion to fail")
	} else if got := fieldMessage(t, err, "role"); got != "Nie można odebrać roli ostatniemu właścicielowi." {
		t.Errorf("expected Polish last-owner message, got %q", got)
	}
}

func denyMessage(t *testing.T, err error) string {
	t.Helper()
	var denial *auth.Denial
	if !errors.As(err, &denial) {
		t.Fatalf("expected *auth.Denial, got %T (%v)", err, err)
	}
	return denial.Message
}

func TestDenyMessagesArePolish(t *testing.T) {
	client, owner, org := newOrg(t)
	ctx := client.Context()
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)

	err := orgs.RequirePermission(ctx, org.ID, memberUser.ID, orgs.PermMemberManage)
	if got := denyMessage(t, err); got != "Nie masz uprawnień do wykonania tej czynności." {
		t.Errorf("expected Polish permission deny message, got %q", got)
	}

	if err := orgs.DeleteOrganization(ctx, org.ID, memberUser.ID); err == nil {
		t.Fatal("expected non-owner delete to be denied")
	} else if got := denyMessage(t, err); got != "Tylko właściciele mogą usunąć organizację." {
		t.Errorf("expected Polish delete deny message, got %q", got)
	}

	if err := subs.RequireFeature(ctx, org.ID, "reports"); err == nil {
		t.Fatal("expected missing plan feature to be denied")
	} else if got := denyMessage(t, err); got != "Wybrany pakiet nie zawiera funkcji reports." {
		t.Errorf("expected Polish plan deny message, got %q", got)
	}
}
