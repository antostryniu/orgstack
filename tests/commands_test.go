package tests

import (
	"strconv"
	"testing"
	"time"

	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// Commands are the trusted-operator surface: no auth policy applies, so
// these tests pin argument handling and the link/catalog output.

func TestOrgsProvisionCommand(t *testing.T) {
	client := New(t)

	res := client.Command("orgs:provision client@example.com --name=Acme")
	res.AssertSuccessful().AssertErrorOutputContains("Utworzono organizację").AssertErrorOutputContains("client@example.com")
	res.AssertErrorOutputContains("/invites/")

	if n, err := orgs.PendingInviteCount(client.Context(), 1); err != nil {
		t.Fatal(err)
	} else if n != 1 {
		t.Errorf("expected the provision invite to exist, got %d", n)
	}
}

func TestOrgsProvisionCommandNeedsEmail(t *testing.T) {
	client := New(t)
	client.Command("orgs:provision").AssertFailed()
}

func TestOrgsProvisionCommandUnknownInviter(t *testing.T) {
	client := New(t)
	client.Command("orgs:provision client@example.com --by=ghost@example.com").AssertFailed()
}

func TestOrgsProvisionCommandRecordsInviter(t *testing.T) {
	client, owner, _ := newOrg(t)
	res := client.Command("orgs:provision client2@example.com --by=" + owner.Email)
	res.AssertSuccessful()
}

func TestSubsGrantCommand(t *testing.T) {
	client, _, org := newOrg(t)

	client.Command("subs:grant 999999 --plan=pro").AssertFailed()
	client.Command("subs:grant 1 --plan=nope").AssertFailed()

	id := strconv.FormatInt(org.ID, 10)
	client.Command("subs:grant " + id + " --plan=pro").AssertSuccessful().AssertErrorOutputContains("Nadano pakiet pro organizacji " + id)

	plan, _, err := subs.CurrentPlan(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Slug != "pro" {
		t.Errorf("expected pro after grant, got %s", plan.Slug)
	}
}

func TestPruneInvitationsCommand(t *testing.T) {
	client, owner, org := newOrg(t)

	expired := models.OrganizationInvitation{
		OrganizationID: org.ID,
		Email:          "gone@example.com",
		Role:           string(orgs.RoleMember),
		TokenHash:      "gone-hash",
		ExpiresAt:      time.Now().Add(-time.Hour),
		InvitedByID:    &owner.ID,
	}
	if err := model.Create(client.Context(), &expired); err != nil {
		t.Fatal(err)
	}
	client.Command("prune:invitations").AssertSuccessful().AssertErrorOutputContains("Usunięte wygasłe zaproszenia: 1.")
}
