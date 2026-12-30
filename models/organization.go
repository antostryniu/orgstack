package models

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/feature"
)

// Organization is the tenant. Every shared table keys off it. There is no
// schema-per-tenant. The users table is deliberately absent here: users are
// app-owned (see docs/spec.md §1). Membership rows carry user_id integers.
type Organization struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Logo        *string `json:"logo"`
	CreatedByID *int64  `json:"created_by_id"`
	// OnboardedAt is set when the org leaves the provisioning stub state:
	// self-serve orgs are onboarded at creation, provisioned orgs when
	// their owner completes onboarding. NULL means onboarding is pending.
	OnboardedAt *time.Time           `json:"onboarded_at"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Members     []OrganizationMember `json:"members,omitzero" model:"has_many"`
	Teams       []Team               `json:"teams,omitzero" model:"has_many"`
}

// FeatureScope keys per-org feature values as "Organization:<id>", so every
// member of the org shares one value.
func (o *Organization) FeatureScope() string {
	return feature.KeyOf("Organization", o.ID)
}

// OrganizationMember is one app user's membership in one org, carrying
// their role as a plain string (built-in or custom; see orgs.Role).
type OrganizationMember struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organization_id"`
	UserID         int64     `json:"user_id"`
	Role           string    `json:"role"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`

	Organization *Organization `json:"organization,omitzero" model:"belongs_to"`
}

// HasRole reports whether the member holds the given role.
// A nil member has no role.
func (m *OrganizationMember) HasRole(role string) bool {
	return m != nil && m.Role == role
}

// OrganizationInvitation is a pending invite for an email address that may
// not have an account yet. Only the token hash is stored; the raw token
// lives with the invitee.
type OrganizationInvitation struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organization_id"`
	Email          string    `json:"email"`
	Role           string    `json:"role"`
	TokenHash      string    `json:"-"`
	ExpiresAt      time.Time `json:"expires_at"`
	// InvitedByID is the inviter, or NULL when the system provisioned the
	// invite via orgs:provision.
	InvitedByID *int64 `json:"invited_by_id"`
	// TeamID optionally assigns the member to a team on accept.
	// NULL means no team assignment.
	TeamID     *int64     `json:"team_id"`
	AcceptedAt *time.Time `json:"accepted_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

func (i OrganizationInvitation) IsExpired(now time.Time) bool {
	return !now.Before(i.ExpiresAt)
}

func (i OrganizationInvitation) IsAccepted() bool {
	return i.AcceptedAt != nil
}

// IsPending reports whether the invite can still be accepted:
// not yet accepted and not expired.
func (i OrganizationInvitation) IsPending(now time.Time) bool {
	return !i.IsAccepted() && !i.IsExpired(now)
}

// Team is a named group inside one org. Names are unique per org.
type Team struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organization_id"`
	Name           string    `json:"name"`
	CreatedByID    int64     `json:"created_by_id"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`

	Members []TeamMember `json:"members,omitzero" model:"has_many"`
}

// TeamMember links an app user to a team. Team rows key on users, so
// removing an org membership cleans these up (see orgs.RemoveMember).
type TeamMember struct {
	ID        int64     `json:"id"`
	TeamID    int64     `json:"team_id"`
	UserID    int64     `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// OrganizationRole is a per-org custom role with its own permission list.
// Built-in roles live in code (see orgs.DefaultRolePermissions), never here.
type OrganizationRole struct {
	ID             int64             `json:"id"`
	OrganizationID int64             `json:"organization_id"`
	Name           string            `json:"name"`
	Permissions    db.JSON[[]string] `json:"permissions"`
	CreatedAt      time.Time         `json:"created_at"`
}
