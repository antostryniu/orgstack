package subs

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/antostryniu/orgstack/models"
)

var (
	// ErrUnknownPlan means the plan slug is not in the catalog.
	// Messages in this package are Polish: they can reach users verbatim
	// (CLI output, debug error pages), like every other user-facing string
	// in the library; errors.Is identity is unaffected.
	ErrUnknownPlan = errors.New("nieznany pakiet")
	// ErrNoActiveSubscription means the org has no active subscription row.
	ErrNoActiveSubscription = errors.New("brak aktywnej subskrypcji")
)

// CurrentSubscription returns the org's active subscription, or nil when
// the org has none. A nil row means the org is on the default plan.
func CurrentSubscription(ctx context.Context, orgID int64) (*models.Subscription, error) {
	sub, err := model.Query[models.Subscription]().
		WhereEq("organization_id", orgID).
		WhereEq("status", models.SubscriptionActive).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return &sub, nil
}

// CurrentPlan returns the org's effective plan and its active row.
// Every org is granted a plan at creation, so a missing row means corrupt
// data and returns ErrNoActiveSubscription instead of a silent default.
func CurrentPlan(ctx context.Context, orgID int64) (Plan, *models.Subscription, error) {
	sub, err := CurrentSubscription(ctx, orgID)
	if err != nil {
		return Plan{}, nil, err
	}
	if sub == nil {
		return Plan{}, nil, ErrNoActiveSubscription
	}
	plan, ok := configured.PlanBySlug(sub.Plan)
	if !ok {
		return Plan{}, sub, ErrUnknownPlan
	}
	return plan, sub, nil
}

// List returns every subscription of an org, newest first, for history views.
func List(ctx context.Context, orgID int64) ([]models.Subscription, error) {
	return model.Query[models.Subscription]().
		WhereEq("organization_id", orgID).
		OrderByDesc("created_at").
		Get(ctx)
}

// AtLimit reports whether used has reached limit. A negative limit never
// reports true, so Unlimited quotas always fit. Route every quota
// comparison through AtLimit so the Unlimited rule cannot be forgotten.
func AtLimit(limit, used int) bool {
	if limit < 0 {
		return false
	}
	return used >= limit
}

// Quota returns the numeric limit for key on the org's current plan.
func Quota(ctx context.Context, orgID int64, key string) (int, error) {
	plan, _, err := CurrentPlan(ctx, orgID)
	if err != nil {
		return 0, err
	}
	return plan.QuotaLimit(key), nil
}

// HasFeature reports whether the org's current plan enables feature.
func HasFeature(ctx context.Context, orgID int64, feature string) (bool, error) {
	plan, _, err := CurrentPlan(ctx, orgID)
	if err != nil {
		return false, err
	}
	return plan.Has(feature), nil
}

// AllowsUsage reports whether used fits within the quota for key on the
// org's current plan. Prefer it over Quota plus a manual comparison.
func AllowsUsage(ctx context.Context, orgID int64, key string, used int) (bool, error) {
	plan, _, err := CurrentPlan(ctx, orgID)
	if err != nil {
		return false, err
	}
	return plan.AllowsUsage(key, used), nil
}

// RequireFeature denies the request unless the org's current plan enables
// feature.
func RequireFeature(ctx context.Context, orgID int64, feature string) error {
	ok, err := HasFeature(ctx, orgID, feature)
	if err != nil {
		return err
	}
	if !ok {
		return auth.Deny("Wybrany pakiet nie zawiera funkcji " + feature + ".")
	}
	return nil
}

// GrantOpts describes a subscription grant. Only Plan is required. The
// provider fields stay nil for manual grants and are filled by billing
// integrations later. CreatedByID records who granted the subscription.
type GrantOpts struct {
	Plan                 string
	Provider             *string
	ProviderRef          *string
	StripeCustomerID     *string
	StripeSubscriptionID *string
	CreatedByID          *int64
}

// Grant moves the org to the plan in opts. It expires the current active
// subscription, if any, and creates a new active row. One subscription
// per org is active at a time. The transaction plus a partial unique
// index enforces that under concurrent grants. It takes no actor and checks
// no permission: the only caller is the trusted subs:grant command.
func Grant(ctx context.Context, orgID int64, opts GrantOpts) (models.Subscription, error) {
	slug := strings.ToLower(strings.TrimSpace(opts.Plan))
	if _, ok := configured.PlanBySlug(slug); !ok {
		return models.Subscription{}, ErrUnknownPlan
	}
	exists, err := model.Query[models.Organization]().WhereEq("id", orgID).Exists(ctx)
	if err != nil {
		return models.Subscription{}, err
	}
	if !exists {
		return models.Subscription{}, auth.DenyAsNotFound()
	}

	now := date.Now(ctx)
	var created models.Subscription
	err = db.Transaction(ctx, func(ctx context.Context) error {
		current, err := CurrentSubscription(ctx, orgID)
		if err != nil {
			return err
		}
		if current != nil {
			ended := now
			current.Status = models.SubscriptionExpired
			current.EndedAt = &ended
			if err := model.Save(ctx, current); err != nil {
				return err
			}
		}
		created = models.Subscription{
			OrganizationID:       orgID,
			Plan:                 slug,
			Status:               models.SubscriptionActive,
			StartedAt:            now,
			Provider:             opts.Provider,
			ProviderRef:          opts.ProviderRef,
			StripeCustomerID:     opts.StripeCustomerID,
			StripeSubscriptionID: opts.StripeSubscriptionID,
			CreatedByID:          opts.CreatedByID,
		}
		if err := model.Create(ctx, &created); err != nil {
			if db.IsUniqueViolation(err) {
				return errors.New("organizacja ma już aktywną subskrypcję")
			}
			return err
		}
		return nil
	})
	if err != nil {
		return models.Subscription{}, err
	}
	return created, nil
}

// Cancel ends the org's active subscription now and keeps the row for
// history. It returns ErrNoActiveSubscription when nothing is active.
// Like Grant, it takes no actor and checks no permission: cancellation
// comes from trusted callers (a future billing integration), never
// directly from a handler.
func Cancel(ctx context.Context, orgID int64) error {
	current, err := CurrentSubscription(ctx, orgID)
	if err != nil {
		return err
	}
	if !current.IsActive() {
		return ErrNoActiveSubscription
	}
	now := date.Now(ctx)
	current.Status = models.SubscriptionCanceled
	current.EndedAt = &now
	current.CanceledAt = &now
	return model.Save(ctx, current)
}
