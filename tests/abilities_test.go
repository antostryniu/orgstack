package tests

import (
	"context"
	"strconv"
	"testing"

	"go.laravel.com/feature"

	"github.com/antostryniu/orgstack/abilities"
	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/middleware"
	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/subs"
)

// TestMemberOfStashRules proves the context stash never serves another
// org's or user's row — the property abilities rely on to skip a query.
func TestMemberOfStashRules(t *testing.T) {
	m := &models.OrganizationMember{ID: 7, OrganizationID: 1, UserID: 2, Role: "member"}
	ctx := middleware.ContextWithMember(context.Background(), m)

	if got, ok := middleware.MemberOf(ctx, 1, 2); !ok || got.ID != 7 {
		t.Error("expected the stashed membership back")
	}
	if _, ok := middleware.MemberOf(ctx, 999, 2); ok {
		t.Error("must not serve another org's row")
	}
	if _, ok := middleware.MemberOf(ctx, 1, 999); ok {
		t.Error("must not serve another user's row")
	}
	if _, ok := middleware.MemberOf(context.Background(), 1, 2); ok {
		t.Error("expected a miss without a stash")
	}
	if _, ok := middleware.MemberOf(middleware.ContextWithMember(context.Background(), nil), 1, 2); ok {
		t.Error("expected a miss for a nil stash")
	}
}

// TestAbilitiesDirect exercises the generic constructors without HTTP,
// through a stashed membership: member with the perm passes, member
// without and outsiders 404.
func TestAbilitiesDirect(t *testing.T) {
	client, owner, org := newOrg(t)
	memberUser := joinOrg(t, client, org.ID, owner.ID, "member@example.com", orgs.RoleMember)
	outsider := client.Create(UserFactory)

	stash := func(userID int64, role string) context.Context {
		m := &models.OrganizationMember{OrganizationID: org.ID, UserID: userID, Role: role}
		return middleware.ContextWithMember(client.Context(), m)
	}

	if err := abilities.ViewOrganization[User](org.ID, idOf)(stash(memberUser.ID, "member"), &memberUser); err != nil {
		t.Errorf("member should view, got %v", err)
	}
	// A stash for another org misses and falls back to the database, where
	// the outsider has no row.
	wrongOrg := &models.OrganizationMember{OrganizationID: org.ID + 9999, UserID: outsider.ID, Role: "member"}
	if err := abilities.ViewOrganization[User](org.ID, idOf)(middleware.ContextWithMember(client.Context(), wrongOrg), &outsider); err == nil {
		t.Error("expected outsider view to fail")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}
	// A nil stash falls back to the database: real member passes.
	if err := abilities.ViewOrganization[User](org.ID, idOf)(client.Context(), &memberUser); err != nil {
		t.Errorf("expected DB fallback to pass for member, got %v", err)
	}
	if err := abilities.ViewOrganization[User](org.ID, idOf)(client.Context(), &outsider); err == nil {
		t.Error("expected DB fallback to fail for outsider")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404, got %d", got)
	}

	if err := abilities.RequirePermission[User](org.ID, orgs.PermMemberManage, idOf)(stash(owner.ID, "owner"), &owner); err != nil {
		t.Errorf("owner should hold member:manage, got %v", err)
	}
	if err := abilities.RequirePermission[User](org.ID, orgs.PermMemberManage, idOf)(stash(memberUser.ID, "member"), &memberUser); err == nil {
		t.Error("expected member without permission to fail")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("abilities deny unpermitted members as 404, got %d", got)
	}

	if err := abilities.RequireSubscriptionFeature[User](org.ID, "reports", idOf)(stash(owner.ID, "owner"), &owner); err == nil {
		t.Error("expected free plan to deny reports")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403 from plan gate, got %d", got)
	}
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro"}); err != nil {
		t.Fatal(err)
	}
	if err := abilities.RequireSubscriptionFeature[User](org.ID, "reports", idOf)(stash(owner.ID, "owner"), &owner); err != nil {
		t.Errorf("expected pro plan to allow reports, got %v", err)
	}
	// A stash for another org misses and falls back to the database, where
	// the outsider has no row: membership is checked before the plan gate.
	wrongOrgPlan := &models.OrganizationMember{OrganizationID: org.ID + 9999, UserID: outsider.ID, Role: "member"}
	if err := abilities.RequireSubscriptionFeature[User](org.ID, "reports", idOf)(middleware.ContextWithMember(client.Context(), wrongOrgPlan), &outsider); err == nil {
		t.Error("expected outsider plan check to fail on membership first")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 (membership before plan), got %d", got)
	}
}

// TestNeedsOnboardingDirect pins the flag logic: onboarded orgs never
// report pending, even with the flow on.
func TestNeedsOnboardingDirect(t *testing.T) {
	client, _, org := newOrg(t)
	feature.Fake(client.Context(), features.OwnerOnboarding, true)

	pending, err := features.NeedsOnboarding(client.Context(), org)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Error("onboarded org must not need onboarding with the flow on")
	}

	provisioned, _, err := orgs.ProvisionOrganization(client.Context(), orgs.Provision{Email: "pending-client@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	pending, err = features.NeedsOnboarding(client.Context(), provisioned)
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Error("pending org must need onboarding with the flow on")
	}

	feature.Fake(client.Context(), features.OwnerOnboarding, false)
	pending, err = features.NeedsOnboarding(client.Context(), provisioned)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Error("no org needs onboarding with the flow off")
	}
}

// TestOnboardingPathOverride proves the middleware honors a custom
// redirect target instead of the default /orgs/<id>/onboarding.
func TestOnboardingPathOverride(t *testing.T) {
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

	path := "/custom-orgs/" + strconv.FormatInt(org.ID, 10) + "/ping"
	client.ActingAs(&owner).Get(path).AssertRedirect("/welcome")
	client.AssertNothingReported()
}
