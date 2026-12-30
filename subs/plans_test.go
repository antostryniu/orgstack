package subs

import "testing"

func TestAtLimit(t *testing.T) {
	for used, wantReached := range map[int]bool{4: false, 5: true, 99: true} {
		if got := AtLimit(5, used); got != wantReached {
			t.Errorf("AtLimit(5, %d): expected reached=%v, got %v", used, wantReached, got)
		}
	}
	if AtLimit(Unlimited, 1000000) {
		t.Error("expected Unlimited to never report reached")
	}
	if !AtLimit(0, 0) {
		t.Error("expected zero quota to block immediately")
	}
}

func TestPlanMissingKeysBlock(t *testing.T) {
	var p Plan
	if p.QuotaLimit("members") != 0 {
		t.Error("expected missing quota key to read 0")
	}
	if p.Has("reports") {
		t.Error("expected missing feature to deny")
	}
	if p.AllowsUsage("members", 0) {
		t.Error("expected missing quota to block even zero usage")
	}
}

func TestCatalogValidate(t *testing.T) {
	if err := (Catalog{}).Validate(); err == nil {
		t.Error("expected empty catalog to fail validation")
	}
	bad := Catalog{Plans: map[string]Plan{"free": {Slug: "free"}}, DefaultPlan: "pro"}
	if err := bad.Validate(); err == nil {
		t.Error("expected unknown default plan to fail validation")
	}
	good := Catalog{Plans: map[string]Plan{"free": {Slug: "free"}}, DefaultPlan: "free"}
	if err := good.Validate(); err != nil {
		t.Errorf("expected valid catalog to pass, got %v", err)
	}
	if _, ok := good.PlanBySlug("nope"); ok {
		t.Error("expected unknown slug to miss")
	}
	if slugs := good.PlanSlugs(); len(slugs) != 1 || slugs[0] != "free" {
		t.Errorf("expected [free], got %v", slugs)
	}
}
