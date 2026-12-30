package models

import (
	"time"
)

// Subscription statuses. Only one row per org is active at a time;
// history rows are canceled or expired.
const (
	SubscriptionActive   = "active"
	SubscriptionCanceled = "canceled"
	SubscriptionExpired  = "expired"
)

// Subscription records that an org holds a plan. Only one row per org is
// active at a time. History rows stay for the record and are never updated.
//
// Provider and Stripe fields are empty for manual grants and filled by
// billing integrations later.
type Subscription struct {
	ID                   int64      `json:"id"`
	OrganizationID       int64      `json:"organization_id"`
	Plan                 string     `json:"plan"`
	Status               string     `json:"status"`
	StartedAt            time.Time  `json:"started_at"`
	EndedAt              *time.Time `json:"ended_at"`
	CanceledAt           *time.Time `json:"canceled_at"`
	Provider             *string    `json:"provider"`
	ProviderRef          *string    `json:"provider_ref"`
	StripeCustomerID     *string    `json:"stripe_customer_id"`
	StripeSubscriptionID *string    `json:"stripe_subscription_id"`
	CreatedByID          *int64     `json:"created_by_id"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`

	Organization *Organization `json:"organization,omitzero" model:"belongs_to"`
}

// IsActive reports whether the subscription is the org's current one.
// A nil subscription is not active.
func (s *Subscription) IsActive() bool {
	return s != nil && s.Status == SubscriptionActive
}
