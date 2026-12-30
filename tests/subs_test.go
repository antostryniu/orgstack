package tests

import (
	"errors"
	"testing"

	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/subs"
)

func TestSubsGrantAndActive(t *testing.T) {
	client, _, org := newOrg(t)

	plan, current, err := subs.CurrentPlan(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Slug != "free" {
		t.Errorf("expected default plan free, got %s", plan.Slug)
	}
	if current == nil || current.Plan != "free" || !current.IsActive() {
		t.Errorf("expected an active default subscription row, got %+v", current)
	}

	sub, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro"})
	if err != nil {
		t.Fatal(err)
	}
	if !sub.IsActive() || sub.Plan != "pro" {
		t.Errorf("unexpected grant result: %+v", sub)
	}

	active, err := subs.CurrentSubscription(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.ID != sub.ID {
		t.Error("expected granted subscription to be active")
	}
}

func TestSubsGrantRejectsUnknownPlan(t *testing.T) {
	client, _, org := newOrg(t)
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "enterprise-plus"}); !errors.Is(err, subs.ErrUnknownPlan) {
		t.Fatalf("expected ErrUnknownPlan, got %v", err)
	}
	// Slugs are normalized: case and whitespace do not create new plans.
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "  PRO "}); err != nil {
		t.Fatalf("expected normalized slug to grant, got %v", err)
	}
}

func TestSubsGrantRejectsUnknownOrg(t *testing.T) {
	client, _, _ := newOrg(t)
	if _, err := subs.Grant(client.Context(), 999999, subs.GrantOpts{Plan: "pro"}); err == nil {
		t.Fatal("expected error for missing org")
	} else if got := statusCode(t, err); got != 404 {
		t.Errorf("expected 404 for missing org, got %d", got)
	}
}

func TestSubsGrantKeepsSingleActive(t *testing.T) {
	client, _, org := newOrg(t)
	created, err := subs.CurrentSubscription(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if created == nil || created.Plan != "free" {
		t.Fatalf("expected creation to grant free, got %+v", created)
	}
	second, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro"})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == second.ID {
		t.Fatal("expected a new row on re-grant")
	}
	active, err := subs.CurrentSubscription(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active.ID != second.ID {
		t.Error("expected the latest grant to be the active one")
	}
	history, err := subs.List(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("expected 2 history rows (creation grant + pro), got %d", len(history))
	}
	// Multiset, not order: same-instant grants can share a timestamp.
	seen := map[string]string{}
	for _, h := range history {
		seen[h.Plan] = h.Status
	}
	if seen["free"] != "expired" || seen["pro"] != "active" {
		t.Errorf("expected expired free + active pro, got %v", seen)
	}
}

func TestSubsCancel(t *testing.T) {
	client, _, org := newOrg(t)
	if err := subs.Cancel(client.Context(), org.ID); err != nil {
		t.Fatal(err)
	}
	if err := subs.Cancel(client.Context(), org.ID); !errors.Is(err, subs.ErrNoActiveSubscription) {
		t.Fatalf("expected ErrNoActiveSubscription, got %v", err)
	}
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro"}); err != nil {
		t.Fatal(err)
	}
	if err := subs.Cancel(client.Context(), org.ID); err != nil {
		t.Fatal(err)
	}
	active, err := subs.CurrentSubscription(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if active.IsActive() {
		t.Error("expected no active subscription after cancel")
	}
	// Cancel keeps the row for history.
	rows, err := subs.List(client.Context(), org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Errorf("expected creation + pro + cancel to keep 2 rows, got %d", len(rows))
	}
}

func TestSubsGates(t *testing.T) {
	client, _, org := newOrg(t)
	quota, err := subs.Quota(client.Context(), org.ID, subs.QuotaMembers)
	if err != nil {
		t.Fatal(err)
	}
	if quota != 5 {
		t.Errorf("expected free members quota 5, got %d", quota)
	}
	if quota, err := subs.Quota(client.Context(), org.ID, "nonexistent"); err != nil {
		t.Fatal(err)
	} else if quota != 0 {
		t.Errorf("expected missing quota key to block (0), got %d", quota)
	}
	ok, err := subs.HasFeature(client.Context(), org.ID, "reports")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("free plan should not allow reports")
	}
	if err := subs.RequireFeature(client.Context(), org.ID, "reports"); err == nil {
		t.Error("expected RequireFeature to deny on free")
	} else if got := statusCode(t, err); got != 403 {
		t.Errorf("expected 403 from RequireFeature, got %d", got)
	}
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro"}); err != nil {
		t.Fatal(err)
	}
	quota, err = subs.Quota(client.Context(), org.ID, subs.QuotaMembers)
	if err != nil {
		t.Fatal(err)
	}
	if quota != 50 {
		t.Errorf("expected pro members quota 50, got %d", quota)
	}
	ok, err = subs.HasFeature(client.Context(), org.ID, "reports")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("pro plan should allow reports")
	}
	if err := subs.RequireFeature(client.Context(), org.ID, "reports"); err != nil {
		t.Errorf("expected RequireFeature to pass on pro, got %v", err)
	}
}

func TestSubsCurrentPlanWithoutRow(t *testing.T) {
	client, owner, org := newOrg(t)

	// Delete every row: a missing row is corrupt data and must error,
	// never silently fall back to the default plan.
	if _, err := model.Query[models.Subscription]().WhereEq("organization_id", org.ID).Delete(client.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := subs.CurrentPlan(client.Context(), org.ID); !errors.Is(err, subs.ErrNoActiveSubscription) {
		t.Errorf("expected ErrNoActiveSubscription, got %v", err)
	}
	_ = owner
}

func TestSubsAllowsUsageBounds(t *testing.T) {
	client, _, org := newOrg(t)

	for used, want := range map[int]bool{4: true, 5: false, 99: false} {
		ok, err := subs.AllowsUsage(client.Context(), org.ID, subs.QuotaMembers, used)
		if err != nil {
			t.Fatal(err)
		}
		if ok != want {
			t.Errorf("used=%d: expected %v, got %v", used, want, ok)
		}
	}
	if _, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "enterprise"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := subs.AllowsUsage(client.Context(), org.ID, subs.QuotaMembers, 1000000); err != nil || !ok {
		t.Errorf("expected unlimited to always fit, got %v %v", ok, err)
	}
}

func TestSubsGrantPersistsProviderFields(t *testing.T) {
	client, owner, org := newOrg(t)
	provider, ref := "stripe", "sub_123"
	sub, err := subs.Grant(client.Context(), org.ID, subs.GrantOpts{Plan: "pro", Provider: &provider, ProviderRef: &ref, CreatedByID: &owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	if sub.Provider == nil || *sub.Provider != "stripe" || sub.ProviderRef == nil || *sub.ProviderRef != "sub_123" {
		t.Errorf("expected provider fields to persist, got %+v", sub)
	}
}
