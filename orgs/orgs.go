package orgs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/feature"
	"go.laravel.com/model"
	"go.laravel.com/validation"

	"github.com/antostryniu/orgstack/features"
	"github.com/antostryniu/orgstack/models"
	"github.com/antostryniu/orgstack/subs"
)

// InvalidInput carries field problems out of an action.
// Handlers turn it into web.InvalidErrors (422, back to the form);
// jobs, commands and tests read .Fields directly.
type InvalidInput struct {
	Fields validation.Errors
}

func (e *InvalidInput) Error() string { return "nieprawidłowe dane" }

// Invalid tags a single business-rule failure with the form field it
// belongs to. Domain functions build these with Invalid and handlers map
// them to responses with webx.Fail.
func Invalid(field, message string) *InvalidInput {
	var fields validation.Errors
	fields.Add(field, message)
	return &InvalidInput{Fields: fields}
}

// FindMember returns the membership of userID in the org, or nil when the
// user is not a member. It always queries the database. Code running
// inside the Organization middleware group that only needs the current
// request's membership should prefer the stashed row (see middleware),
// which abilities resolve before falling back here.
func FindMember(ctx context.Context, orgID, userID int64) (*models.OrganizationMember, error) {
	m, err := model.Query[models.OrganizationMember]().
		WhereEq("organization_id", orgID).
		WhereEq("user_id", userID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return &m, nil
}

// RequireMember returns the membership or denies with 404. Missing
// membership is treated as not found, never as a server error, so
// cross-tenant IDs cannot be probed.
func RequireMember(ctx context.Context, orgID, userID int64) (*models.OrganizationMember, error) {
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, auth.DenyAsNotFound()
	}
	return m, nil
}

// TeamInOrg loads the team named by the {team} route parameter and reports
// 404 unless it belongs to orgID. Use it in nested team routes so a team id
// from another organization reads as not found instead of leaking across
// tenants.
func TeamInOrg(q model.Request, orgID int64) (models.Team, error) {
	team, err := model.FromRoute[models.Team](q, "team")
	if err != nil {
		return models.Team{}, err
	}
	if team.OrganizationID != orgID {
		return models.Team{}, auth.DenyAsNotFound()
	}
	return team, nil
}

// InviteInOrg loads the invitation named by the {invite} route parameter
// and reports 404 unless it belongs to orgID. Same cross-tenant rule as
// TeamInOrg, for nested invite routes.
func InviteInOrg(q model.Request, orgID int64) (models.OrganizationInvitation, error) {
	inv, err := model.FromRoute[models.OrganizationInvitation](q, "invite")
	if err != nil {
		return models.OrganizationInvitation{}, err
	}
	if inv.OrganizationID != orgID {
		return models.OrganizationInvitation{}, auth.DenyAsNotFound()
	}
	return inv, nil
}

// MemberInOrg loads the member named by the {member} route parameter and
// reports 404 unless they belong to orgID. Same cross-tenant rule as
// TeamInOrg, for nested member routes.
func MemberInOrg(q model.Request, orgID int64) (models.OrganizationMember, error) {
	m, err := model.FromRoute[models.OrganizationMember](q, "member")
	if err != nil {
		return models.OrganizationMember{}, err
	}
	if m.OrganizationID != orgID {
		return models.OrganizationMember{}, auth.DenyAsNotFound()
	}
	return m, nil
}

// Gating contract: every function that acts for a caller takes that
// caller's user ID and enforces its own permission check, so a handler
// cannot forget the gate. Actorless creation paths (CreateOrganization,
// ProvisionOrganization) and hygiene (PruneExpiredInvitations) are the only
// exceptions; subs.Grant and subs.Cancel are trusted-operator only and say
// so on their own docs.

// PendingInviteCount returns the number of unexpired unaccepted invitations
// for the org. Seat checks count members plus these reserved seats; expired
// invites free their seat without waiting for the prune job.
func PendingInviteCount(ctx context.Context, orgID int64) (int, error) {
	return model.Query[models.OrganizationInvitation]().
		WhereEq("organization_id", orgID).
		WhereNull("accepted_at").
		Where("expires_at", ">", date.Now(ctx)).
		Count(ctx)
}

// HasRole reports whether a user holds exactly the given role in an org,
// for example when gating owner-only transitions. Capability checks
// must use MemberHasPermission instead. Roles are titles, permissions are
// the gate (see docs/spec.md §3).
func HasRole(ctx context.Context, orgID, userID int64, role Role) (bool, error) {
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return false, err
	}
	return m != nil && m.Role == string(role), nil
}

// NewOrg describes an organization creation. CreatedByID is the founding
// owner's app user ID. Nil creates an ownerless org, useful for imports,
// but nothing in the API can add its first member afterwards (every
// membership path requires an existing member or a provision invite), so
// prefer ProvisionOrganization for system-created orgs and pass a creator
// everywhere else.
type NewOrg struct {
	CreatedByID *int64
	Name        string
	Logo        *string
}

// CreateOrganization creates an org with CreatedByID as its owner. The org
// starts onboarded, unless the managed onboarding flow is enabled. Then it
// starts pending like a provisioned org, and the owner completes onboarding
// by naming it.
func CreateOrganization(ctx context.Context, in NewOrg) (models.Organization, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return models.Organization{}, Invalid("name", "Nazwa jest wymagana.")
	}
	flowEnabled, err := feature.Active(ctx, features.OwnerOnboarding)
	if err != nil {
		return models.Organization{}, err
	}

	var org models.Organization
	err = db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx)
		org = models.Organization{Name: name, Logo: in.Logo, CreatedByID: in.CreatedByID}
		if !flowEnabled {
			org.OnboardedAt = &now
		}
		if err := model.Create(ctx, &org); err != nil {
			return err
		}

		if in.CreatedByID != nil {
			member := models.OrganizationMember{
				OrganizationID: org.ID,
				UserID:         *in.CreatedByID,
				Role:           string(RoleOwner),
			}
			if err := model.Create(ctx, &member); err != nil {
				return err
			}
		}

		// Every org starts on the default plan. Grant runs in a savepoint,
		// so a failure rolls back the whole creation.
		if _, err := subs.Grant(ctx, org.ID, subs.GrantOpts{Plan: configured.Catalog.DefaultPlan, CreatedByID: in.CreatedByID}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return models.Organization{}, err
	}
	return org, nil
}

// GetRolePermissions returns the permissions for a role in an org. The
// configured default map (code) is the source of truth for default roles
// and always wins; the database holds only user-created custom roles.
// There is nothing to drift.
func GetRolePermissions(ctx context.Context, orgID int64, role Role) ([]Permission, error) {
	if perms, ok := rolePermissions()[role]; ok {
		return perms, nil
	}
	row, err := model.Query[models.OrganizationRole]().
		WhereEq("organization_id", orgID).
		WhereEq("name", string(role)).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, fmt.Errorf("%w: %s", ErrUnknownRole, role)
		}
		return nil, err
	}
	out := make([]Permission, 0, len(row.Permissions.V))
	for _, p := range row.Permissions.V {
		out = append(out, Permission(p))
	}
	return out, nil
}

// AvailableRoles returns every role usable in an org: built-in defaults
// plus its custom DB roles.
func AvailableRoles(ctx context.Context, orgID int64) ([]string, error) {
	seen := make(map[string]bool)
	var out []string
	for role := range rolePermissions() {
		seen[string(role)] = true
		out = append(out, string(role))
	}
	rows, err := model.Query[models.OrganizationRole]().WhereEq("organization_id", orgID).Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !seen[r.Name] {
			seen[r.Name] = true
			out = append(out, r.Name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// PermissionMap returns the permissions userID holds in the org, keyed
// by permission. The keys are derived from the configured defaults plus
// any custom permissions stored on the org's roles, so nothing needs
// to be kept in sync by hand. The result is a server-side batch fetch:
// resolve it to named booleans (canInviteMembers, …) before passing props
// to the client. Permission strings never cross to components.
// The server still enforces everything; the booleans only let the UI hide
// what would fail.
func PermissionMap(ctx context.Context, orgID, userID int64) (map[Permission]bool, error) {
	out := make(map[Permission]bool)
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return out, nil
	}
	seen := make(map[Permission]bool)
	var candidates []Permission
	add := func(perms []Permission) {
		for _, p := range perms {
			if !seen[p] {
				seen[p] = true
				candidates = append(candidates, p)
			}
		}
	}
	for _, perms := range rolePermissions() {
		add(perms)
	}
	rows, err := model.Query[models.OrganizationRole]().WhereEq("organization_id", orgID).Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		var perms []Permission
		for _, p := range r.Permissions.V {
			perms = append(perms, Permission(p))
		}
		add(perms)
	}
	mine, err := GetRolePermissions(ctx, orgID, Role(m.Role))
	if err != nil {
		// Role was deleted after assignment: no permissions, not a crash.
		if errors.Is(err, ErrUnknownRole) {
			return out, nil
		}
		return nil, err
	}
	for _, p := range candidates {
		out[p] = HasPermission(mine, p)
	}
	return out, nil
}

// MemberHasPermission reports whether userID holds permission in the org.
// Users outside the org return false. This is the read behind every gate;
// RequirePermission is the enforcing write-side twin.
func MemberHasPermission(ctx context.Context, orgID, userID int64, permission Permission) (bool, error) {
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return false, err
	}
	if m == nil {
		return false, nil
	}
	perms, err := GetRolePermissions(ctx, orgID, Role(m.Role))
	if err != nil {
		return false, err
	}
	return HasPermission(perms, permission), nil
}

// RequirePermission denies the request unless the user holds permission in
// the org. Outsiders deny as not found so org IDs cannot be probed;
// members without the capability get a plain deny.
func RequirePermission(ctx context.Context, orgID, userID int64, permission Permission) error {
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if m == nil {
		return auth.DenyAsNotFound()
	}
	perms, err := GetRolePermissions(ctx, orgID, Role(m.Role))
	if err != nil {
		return err
	}
	if !HasPermission(perms, permission) {
		return auth.Deny("Nie masz uprawnień do wykonania tej czynności.")
	}
	return nil
}

func newInviteToken() (raw string, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(raw))
	hash = hex.EncodeToString(sum[:])
	return raw, hash, nil
}

// HashInviteToken hashes a raw invite token for database lookup. Only the
// hash is stored; the raw token is shown to the invitee once.
func HashInviteToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// LookupInviteByTokenHash loads an invite by its stored hash, so the app
// can validate a ?invite= token before the invitee's account exists.
// Callers map a miss to 404: unknown, used, and expired tokens must be
// indistinguishable to probers.
func LookupInviteByTokenHash(ctx context.Context, hash string) (models.OrganizationInvitation, error) {
	inv, err := model.Query[models.OrganizationInvitation]().WhereEq("token_hash", hash).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.OrganizationInvitation{}, ErrInvitationNotFound
		}
		return models.OrganizationInvitation{}, err
	}
	return inv, nil
}

// InvitationResult is a created invite plus the raw token to share with
// the invitee. Only the hash is stored.
type InvitationResult struct {
	Invitation models.OrganizationInvitation
	RawToken   string
}

// InviteMember creates a pending invite for email with role. It enforces
// the org seat quota and replaces any pending invite for the same email.
// An optional team ID assigns the invitee to a team on accept; it requires
// the member role and the team:manage permission, and the team must belong
// to the org.
func InviteMember(ctx context.Context, orgID, inviterID int64, email string, role Role, teamID ...int64) (InvitationResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return InvitationResult{}, Invalid("email", "Podaj prawidłowy adres e-mail.")
	}
	if role == "" {
		role = RoleMember
	}
	// The actor check comes before role validation: role names must not be
	// enumerable by outsiders.
	if err := RequirePermission(ctx, orgID, inviterID, PermMemberInvite); err != nil {
		return InvitationResult{}, err
	}
	if _, err := GetRolePermissions(ctx, orgID, role); err != nil {
		if errors.Is(err, ErrUnknownRole) {
			return InvitationResult{}, Invalid("role", "Nieznana rola.")
		}
		return InvitationResult{}, err
	}
	if role == RoleOwner {
		owner, err := HasRole(ctx, orgID, inviterID, RoleOwner)
		if err != nil {
			return InvitationResult{}, err
		}
		if !owner {
			return InvitationResult{}, Invalid("role", "Tylko właściciele mogą zapraszać właścicieli.")
		}
	}

	var teamRef *int64
	if len(teamID) > 0 && teamID[0] != 0 {
		if role != RoleMember {
			return InvitationResult{}, Invalid("team_id", "Tylko członkowie mogą dołączyć do zespołu przy zaproszeniu.")
		}
		team, err := model.Query[models.Team]().
			WhereEq("id", teamID[0]).
			WhereEq("organization_id", orgID).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return InvitationResult{}, Invalid("team_id", "Nieznany zespół.")
			}
			return InvitationResult{}, err
		}
		// Team assignment is team management: an inviter who cannot
		// manage teams must not smuggle members into one.
		allowed, err := MemberHasPermission(ctx, orgID, inviterID, PermTeamManage)
		if err != nil {
			return InvitationResult{}, err
		}
		if !allowed {
			return InvitationResult{}, Invalid("team_id", "Nie masz uprawnień, aby przypisać ten zespół.")
		}
		id := team.ID
		teamRef = &id
	}

	if userID, ok, err := findUserByEmail(ctx, email); err != nil {
		return InvitationResult{}, err
	} else if ok {
		m, err := FindMember(ctx, orgID, userID)
		if err != nil {
			return InvitationResult{}, err
		}
		if m != nil {
			return InvitationResult{}, Invalid("email", "Ten użytkownik jest już członkiem organizacji.")
		}
	}

	if err := checkSeatLimit(ctx, orgID); err != nil {
		return InvitationResult{}, err
	}

	raw, hash, err := newInviteToken()
	if err != nil {
		return InvitationResult{}, err
	}

	now := date.Now(ctx)
	inv := models.OrganizationInvitation{
		OrganizationID: orgID,
		Email:          email,
		Role:           string(role),
		TokenHash:      hash,
		ExpiresAt:      now.Add(inviteTTL()),
		InvitedByID:    &inviterID,
		TeamID:         teamRef,
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		_, err := model.Query[models.OrganizationInvitation]().
			WhereEq("organization_id", orgID).
			WhereEq("email", email).
			WhereNull("accepted_at").
			Delete(ctx)
		if err != nil {
			return err
		}
		return model.Create(ctx, &inv)
	})
	if err != nil {
		return InvitationResult{}, err
	}

	return InvitationResult{Invitation: inv, RawToken: raw}, nil
}

// AcceptInvitation adds the user to the org named by rawToken and marks the
// invite accepted. Unknown, used, expired, and mismatched tokens all read
// as ErrInvitationNotFound so callers map them to a single 404 and
// invitation IDs cannot be probed through error differences.
func AcceptInvitation(ctx context.Context, userID int64, userEmail, rawToken string) (models.Organization, error) {
	hash := HashInviteToken(strings.TrimSpace(rawToken))
	inv, err := LookupInviteByTokenHash(ctx, hash)
	if err != nil {
		return models.Organization{}, err
	}
	now := date.Now(ctx)
	if inv.IsAccepted() {
		return models.Organization{}, ErrInvitationNotFound
	}
	if inv.IsExpired(now) {
		return models.Organization{}, ErrInvitationNotFound
	}
	if !strings.EqualFold(inv.Email, userEmail) {
		return models.Organization{}, ErrInvitationNotFound
	}

	org, err := model.Query[models.Organization]().WhereEq("id", inv.OrganizationID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Organization{}, ErrOrganizationNotFound
		}
		return models.Organization{}, err
	}

	// Role may have been deleted after the invite was sent.
	if _, err := GetRolePermissions(ctx, org.ID, Role(inv.Role)); err != nil {
		return models.Organization{}, err
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		existing, err := FindMember(ctx, org.ID, userID)
		if err != nil {
			return err
		}
		if existing == nil {
			// The seat quota is re-checked inside the accept transaction:
			// the invite-time check alone lets a burst of accepts
			// overshoot the quota. Members re-accepting skip the check.
			if err := checkSeatLimit(ctx, org.ID); err != nil {
				return err
			}
			m := models.OrganizationMember{
				OrganizationID: org.ID,
				UserID:         userID,
				Role:           inv.Role,
			}
			if err := model.Create(ctx, &m); err != nil {
				if !db.IsUniqueViolation(err) {
					return err
				}
			}
		}
		// A team stored on the invite carries over on accept. A team
		// deleted meanwhile simply skips the assignment.
		if inv.TeamID != nil && inv.Role == string(RoleMember) {
			team, err := model.Query[models.Team]().
				WhereEq("id", *inv.TeamID).
				WhereEq("organization_id", org.ID).
				First(ctx)
			if err != nil {
				if !db.IsNotFound(err) {
					return err
				}
			} else {
				exists, err := model.Query[models.TeamMember]().
					WhereEq("team_id", team.ID).
					WhereEq("user_id", userID).
					Exists(ctx)
				if err != nil {
					return err
				}
				if !exists {
					if err := model.Create(ctx, &models.TeamMember{TeamID: team.ID, UserID: userID}); err != nil {
						if !db.IsUniqueViolation(err) {
							return err
						}
					}
				}
			}
		}
		accepted := now
		inv.AcceptedAt = &accepted
		return model.Save(ctx, &inv)
	})
	if err != nil {
		return models.Organization{}, err
	}
	return org, nil
}

// SetMemberRole changes a member's role. Demoting the last owner fails,
// as does granting the owner role without being an owner.
func SetMemberRole(ctx context.Context, orgID, actorID, memberID int64, newRole Role) error {
	// The actor check comes before role validation: role names must not be
	// enumerable by outsiders.
	if err := RequirePermission(ctx, orgID, actorID, PermMemberManage); err != nil {
		return err
	}
	if _, err := GetRolePermissions(ctx, orgID, newRole); err != nil {
		if errors.Is(err, ErrUnknownRole) {
			return Invalid("role", "Nieznana rola.")
		}
		return err
	}
	if newRole == RoleOwner {
		owner, err := HasRole(ctx, orgID, actorID, RoleOwner)
		if err != nil {
			return err
		}
		if !owner {
			return Invalid("role", "Rolę właściciela może przypisać tylko właściciel.")
		}
	}

	target, err := model.Query[models.OrganizationMember]().WhereEq("id", memberID).WhereEq("organization_id", orgID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			// A member ID from another org reads as not found, never as
			// a server error, so membership IDs cannot be probed.
			// (HTTP callers normally map this earlier via MemberInOrg.)
			return auth.DenyAsNotFound()
		}
		return err
	}

	if target.Role == string(RoleOwner) && string(newRole) != string(RoleOwner) {
		last, err := isLastOwner(ctx, orgID)
		if err != nil {
			return err
		}
		if last {
			return Invalid("role", "Nie można odebrać roli ostatniemu właścicielowi.")
		}
	}

	target.Role = string(newRole)
	return model.Save(ctx, &target)
}

// isLastOwner reports whether an organization is down to its final
// owner. Both demote and remove paths guard on this.
func isLastOwner(ctx context.Context, orgID int64) (bool, error) {
	count, err := model.Query[models.OrganizationMember]().
		WhereEq("organization_id", orgID).
		WhereEq("role", string(RoleOwner)).
		Count(ctx)
	if err != nil {
		return false, err
	}
	return count <= 1, nil
}

// RemoveMember removes memberID from the org. Removing yourself or the
// last owner fails.
func RemoveMember(ctx context.Context, orgID, actorID, memberID int64) error {
	actorMember, err := RequireMember(ctx, orgID, actorID)
	if err != nil {
		return err
	}
	if actorMember.ID == memberID {
		return ErrRemoveSelf
	}
	if err := RequirePermission(ctx, orgID, actorID, PermMemberManage); err != nil {
		return err
	}

	target, err := model.Query[models.OrganizationMember]().WhereEq("id", memberID).WhereEq("organization_id", orgID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			// Same cross-tenant rule as SetMemberRole.
			return auth.DenyAsNotFound()
		}
		return err
	}
	if target.Role == string(RoleOwner) {
		last, err := isLastOwner(ctx, orgID)
		if err != nil {
			return err
		}
		if last {
			return ErrLastOwner
		}
	}
	return deleteMembership(ctx, orgID, target.ID, target.UserID)
}

// deleteMembership removes an organization membership and every team
// membership the user holds in that org. Team rows key on user, so
// without this a removed member would linger in teams as an orphan.
func deleteMembership(ctx context.Context, orgID, memberID, userID int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.OrganizationMember]().WhereEq("id", memberID).Delete(ctx); err != nil {
			return err
		}
		teams, err := model.Query[models.Team]().WhereEq("organization_id", orgID).Get(ctx)
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			return nil
		}
		teamIDs := make([]int64, 0, len(teams))
		for _, team := range teams {
			teamIDs = append(teamIDs, team.ID)
		}
		_, err = model.Query[models.TeamMember]().
			WhereIn("team_id", teamIDs).
			WhereEq("user_id", userID).
			Delete(ctx)
		return err
	})
}

// LeaveOrganization removes the caller's own membership. It needs no
// permission, but the last owner cannot leave.
func LeaveOrganization(ctx context.Context, orgID, userID int64) error {
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if m == nil {
		return auth.DenyAsNotFound()
	}
	if m.Role == string(RoleOwner) {
		last, err := isLastOwner(ctx, orgID)
		if err != nil {
			return err
		}
		if last {
			return ErrLastOwner
		}
	}
	return deleteMembership(ctx, orgID, m.ID, userID)
}

// CountMembers returns the number of memberships in an organization.
// Seat checks count members plus pending invites (invited seats are
// reserved); see checkSeatLimit.
func CountMembers(ctx context.Context, orgID int64) (int, error) {
	return model.Query[models.OrganizationMember]().WhereEq("organization_id", orgID).Count(ctx)
}

// RemainingSeats returns how many more members plus pending invites still
// fit under the org's plan quota. subs.Unlimited means the org has no cap.
func RemainingSeats(ctx context.Context, orgID int64) (int, error) {
	members, err := CountMembers(ctx, orgID)
	if err != nil {
		return 0, err
	}
	pending, err := PendingInviteCount(ctx, orgID)
	if err != nil {
		return 0, err
	}
	limit, err := subs.Quota(ctx, orgID, subs.QuotaMembers)
	if err != nil {
		return 0, err
	}
	if limit == subs.Unlimited {
		return subs.Unlimited, nil
	}
	remaining := limit - members - pending
	if remaining < 0 {
		return 0, nil
	}
	return remaining, nil
}

// checkSeatLimit rejects the invite when members plus pending invites
// have reached the org's seat quota. Quota keys and seat math live here
// so subs stays free of membership concepts.
func checkSeatLimit(ctx context.Context, orgID int64) error {
	remaining, err := RemainingSeats(ctx, orgID)
	if err != nil {
		return err
	}
	if remaining != subs.Unlimited && remaining <= 0 {
		return Invalid("email", "Ta organizacja osiągnęła limit członków.")
	}
	return nil
}

// ResendInvitation rotates the token of a pending invite and extends
// its expiry, so the old link stops working and a fresh one goes out.
func ResendInvitation(ctx context.Context, orgID, inviterID, inviteID int64) (InvitationResult, error) {
	if err := RequirePermission(ctx, orgID, inviterID, PermMemberInvite); err != nil {
		return InvitationResult{}, err
	}
	inv, err := model.Query[models.OrganizationInvitation]().
		WhereEq("id", inviteID).
		WhereEq("organization_id", orgID).
		WhereNull("accepted_at").
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return InvitationResult{}, ErrInvitationNotFound
		}
		return InvitationResult{}, err
	}
	raw, hash, err := newInviteToken()
	if err != nil {
		return InvitationResult{}, err
	}
	inv.TokenHash = hash
	inv.ExpiresAt = date.Now(ctx).Add(inviteTTL())
	if err := model.Save(ctx, &inv); err != nil {
		return InvitationResult{}, err
	}
	return InvitationResult{Invitation: inv, RawToken: raw}, nil
}

// PruneExpiredInvitations deletes expired pending invites
// and returns how many were removed. The prune:invitations command
// runs this daily.
func PruneExpiredInvitations(ctx context.Context) (int64, error) {
	return model.Query[models.OrganizationInvitation]().
		WhereNull("accepted_at").
		WhereLt("expires_at", date.Now(ctx)).
		Delete(ctx)
}

// CreatePersonalOrganization creates a starter organization owned by
// a newly registered user: "<Name>'s Org", or "Personal" without a name.
func CreatePersonalOrganization(ctx context.Context, userID int64, userName string) (models.Organization, error) {
	name := strings.TrimSpace(userName)
	if name == "" {
		name = "Personal"
	} else {
		name += "'s Org"
	}
	return CreateOrganization(ctx, NewOrg{CreatedByID: &userID, Name: name})
}

// Provision describes a stub organization provisioned for a client who may
// not have an account yet.
type Provision struct {
	Email       string
	Name        string
	InvitedByID *int64
}

// ProvisionOrganization creates a stub org for a client plus an owner invite
// for email, without requiring either to exist yet. Trusted callers only
// (CLI): it bypasses membership and permission checks. The returned
// InvitationResult carries the raw token to build the /invites/ link the
// client clicks. The org stays pending (OnboardedAt NULL) until its owner
// completes onboarding.
func ProvisionOrganization(ctx context.Context, in Provision) (models.Organization, InvitationResult, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || !strings.Contains(email, "@") {
		return models.Organization{}, InvitationResult{}, Invalid("email", "Podaj prawidłowy adres e-mail.")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "New organization"
	}

	raw, hash, err := newInviteToken()
	if err != nil {
		return models.Organization{}, InvitationResult{}, err
	}

	var org models.Organization
	var res InvitationResult
	err = db.Transaction(ctx, func(ctx context.Context) error {
		org = models.Organization{Name: name}
		if err := model.Create(ctx, &org); err != nil {
			return err
		}
		if _, err := subs.Grant(ctx, org.ID, subs.GrantOpts{Plan: configured.Catalog.DefaultPlan}); err != nil {
			return err
		}
		now := date.Now(ctx)
		inv := models.OrganizationInvitation{
			OrganizationID: org.ID,
			Email:          email,
			Role:           string(RoleOwner),
			TokenHash:      hash,
			ExpiresAt:      now.Add(inviteTTL()),
			InvitedByID:    in.InvitedByID,
		}
		if err := model.Create(ctx, &inv); err != nil {
			return err
		}
		res = InvitationResult{Invitation: inv, RawToken: raw}
		return nil
	})
	if err != nil {
		return models.Organization{}, InvitationResult{}, err
	}
	return org, res, nil
}

// CreateTeam creates a team in the org, recording the actor as its creator.
// Team names are unique per org: a clash reads as a field error, not a
// server error (same rule as UpdateTeam).
func CreateTeam(ctx context.Context, orgID, actorID int64, name string) (models.Team, error) {
	if err := RequirePermission(ctx, orgID, actorID, PermTeamManage); err != nil {
		return models.Team{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return models.Team{}, Invalid("name", "Nazwa jest wymagana.")
	}
	team := models.Team{OrganizationID: orgID, Name: name, CreatedByID: actorID}
	if err := model.Create(ctx, &team); err != nil {
		if db.IsUniqueViolation(err) {
			return models.Team{}, Invalid("name", "Ta nazwa jest już zajęta.")
		}
		return models.Team{}, err
	}
	return team, nil
}

// teamInOrg loads a team scoped to the org: cross-org IDs read as not
// found instead of leaking across tenants.
func teamInOrg(ctx context.Context, orgID, teamID int64) (models.Team, error) {
	team, err := model.Query[models.Team]().
		WhereEq("id", teamID).
		WhereEq("organization_id", orgID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Team{}, auth.DenyAsNotFound()
		}
		return models.Team{}, err
	}
	return team, nil
}

// AddTeamMember adds userID to team. The user must already belong to the org.
func AddTeamMember(ctx context.Context, orgID, actorID, teamID, userID int64) error {
	if err := RequirePermission(ctx, orgID, actorID, PermTeamManage); err != nil {
		return err
	}
	team, err := teamInOrg(ctx, orgID, teamID)
	if err != nil {
		return err
	}
	m, err := FindMember(ctx, team.OrganizationID, userID)
	if err != nil {
		return err
	}
	if m == nil {
		return Invalid("user_id", "Użytkownik musi najpierw zostać członkiem organizacji.")
	}
	exists, err := model.Query[models.TeamMember]().
		WhereEq("team_id", team.ID).
		WhereEq("user_id", userID).
		Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	tm := models.TeamMember{TeamID: team.ID, UserID: userID}
	return model.Create(ctx, &tm)
}

// RemoveTeamMember removes userID from team.
func RemoveTeamMember(ctx context.Context, orgID, actorID, teamID, userID int64) error {
	if err := RequirePermission(ctx, orgID, actorID, PermTeamManage); err != nil {
		return err
	}
	if _, err := teamInOrg(ctx, orgID, teamID); err != nil {
		return err
	}
	_, err := model.Query[models.TeamMember]().
		WhereEq("team_id", teamID).
		WhereEq("user_id", userID).
		Delete(ctx)
	return err
}

// DeleteTeam deletes the team. Team memberships cascade.
func DeleteTeam(ctx context.Context, orgID, actorID, teamID int64) error {
	if err := RequirePermission(ctx, orgID, actorID, PermTeamManage); err != nil {
		return err
	}
	if _, err := teamInOrg(ctx, orgID, teamID); err != nil {
		return err
	}
	_, err := model.Query[models.Team]().WhereEq("id", teamID).Delete(ctx)
	return err
}

// CancelInvitation deletes a pending invite. (HTTP callers normally scope
// this via InviteInOrg, which 404s cross-org IDs.)
func CancelInvitation(ctx context.Context, orgID, actorID, inviteID int64) error {
	if err := RequirePermission(ctx, orgID, actorID, PermMemberInvite); err != nil {
		return err
	}
	_, err := model.Query[models.OrganizationInvitation]().
		WhereEq("id", inviteID).
		WhereEq("organization_id", orgID).
		WhereNull("accepted_at").
		Delete(ctx)
	return err
}

// CreateCustomRole adds an org-specific role. Permissions are open vocabulary:
// any non-empty permission string is accepted, including app-defined ones
// the library has never heard of (e.g. "project:write"). Role names stay
// unique per org: a clash reads as a field error, not a server error (same
// rule as UpdateCustomRole).
func CreateCustomRole(ctx context.Context, orgID, actorID int64, name string, permissions []Permission) (models.OrganizationRole, error) {
	if err := RequirePermission(ctx, orgID, actorID, PermMemberManage); err != nil {
		return models.OrganizationRole{}, err
	}
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return models.OrganizationRole{}, Invalid("name", "Nazwa jest wymagana.")
	}
	if _, ok := rolePermissions()[Role(name)]; ok {
		return models.OrganizationRole{}, Invalid("name", "Nie można nadpisać domyślnej roli.")
	}
	role := models.OrganizationRole{OrganizationID: orgID, Name: name}
	role.Permissions.V = make([]string, 0, len(permissions))
	for _, p := range permissions {
		p = Permission(strings.TrimSpace(string(p)))
		if p == "" {
			return models.OrganizationRole{}, Invalid("permissions", "Uprawnienia nie mogą być puste.")
		}
		role.Permissions.V = append(role.Permissions.V, string(p))
	}
	if err := model.Create(ctx, &role); err != nil {
		if db.IsUniqueViolation(err) {
			return models.OrganizationRole{}, Invalid("name", "Ta nazwa jest już zajęta.")
		}
		return models.OrganizationRole{}, err
	}
	return role, nil
}

// UserOrganizations returns every org the user belongs to, ordered by name.
func UserOrganizations(ctx context.Context, userID int64) ([]models.Organization, error) {
	members, err := model.Query[models.OrganizationMember]().
		WhereEq("user_id", userID).
		OrderBy("organization_id").
		Get(ctx)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return []models.Organization{}, nil
	}
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.OrganizationID)
	}
	return model.Query[models.Organization]().WhereIn("id", ids).OrderBy("name").Get(ctx)
}

// OrganizationMembers returns the org's members ordered by join date. The
// app joins user display data itself against its own users table, while the
// library never names the app's User type.
func OrganizationMembers(ctx context.Context, orgID int64) ([]models.OrganizationMember, error) {
	return model.Query[models.OrganizationMember]().
		WhereEq("organization_id", orgID).
		OrderBy("created_at").
		Get(ctx)
}

// emailIsMember reports whether any app user with email belongs to the org.
// Unknown when no FindUserByEmail hook is configured.
func emailIsMember(ctx context.Context, orgID int64, email string) (bool, error) {
	userID, ok, err := findUserByEmail(ctx, email)
	if err != nil || !ok {
		return false, err
	}
	m, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return false, err
	}
	return m != nil, nil
}

// emailHasPendingInvite reports whether email has an unexpired pending
// invite in the org.
func emailHasPendingInvite(ctx context.Context, orgID int64, email string) (bool, error) {
	return model.Query[models.OrganizationInvitation]().
		WhereEq("organization_id", orgID).
		WhereEq("email", email).
		WhereNull("accepted_at").
		Where("expires_at", ">", date.Now(ctx)).
		Exists(ctx)
}
