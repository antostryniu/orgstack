package tests

import (
	"testing"

	"go.laravel.com/feature"

	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/models"
)

// TestFeatureDefaults pins the fresh-install behavior: open signup and
// org creation on, onboarding and pilots off.
func TestFeatureDefaults(t *testing.T) {
	client := New(t)
	ctx := client.Context()

	for flag, want := range map[*feature.Flag[feature.Global, bool]]bool{
		features.PublicSignup:        true,
		features.OrgCreation:         true,
		features.PersonalOrgCreation: true,
		features.OwnerOnboarding:     false,
	} {
		got, err := feature.Active(ctx, flag)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("expected default %v, got %v", want, got)
		}
	}

	pilot, err := feature.For(&models.Organization{ID: 1}).Active(ctx, features.AIReports)
	if err != nil {
		t.Fatal(err)
	}
	if pilot {
		t.Error("expected AIReports off by default")
	}
	if len(features.All) != 5 {
		t.Errorf("expected 5 owned flags, got %d", len(features.All))
	}
}
