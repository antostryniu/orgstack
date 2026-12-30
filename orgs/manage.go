package orgs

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

// GetOrganization loads the org by ID. A miss reads as
// ErrOrganizationNotFound so callers map it to a single 404.
func GetOrganization(ctx context.Context, orgID int64) (models.Organization, error) {
	org, err := model.Query[models.Organization]().WhereEq("id", orgID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Organization{}, ErrOrganizationNotFound
		}
		return models.Organization{}, err
	}
	return org, nil
}

// UpdateOrganization renames the org and sets its logo. Pass the full
// desired state: name is always validated and stored, a nil logo removes
// it. Naming a pending org completes its onboarding: the managed
// onboarding flow ends when the owner names the org.
func UpdateOrganization(ctx context.Context, orgID, actorID int64, name string, logo *string) (models.Organization, error) {
	if err := RequirePermission(ctx, orgID, actorID, PermOrgEdit); err != nil {
		return models.Organization{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return models.Organization{}, Invalid("name", "Nazwa jest wymagana.")
	}
	org, err := GetOrganization(ctx, orgID)
	if err != nil {
		return models.Organization{}, err
	}
	org.Name = name
	org.Logo = logo
	if org.OnboardedAt == nil {
		now := date.Now(ctx)
		org.OnboardedAt = &now
	}
	if err := model.Save(ctx, &org); err != nil {
		return models.Organization{}, err
	}
	return org, nil
}

// DeleteOrganization deletes the org and everything in it: memberships,
// invites, teams, roles, and subscriptions all cascade on the org row.
// Only owners can delete; outsiders read as not found.
func DeleteOrganization(ctx context.Context, orgID, actorID int64) error {
	if _, err := RequireMember(ctx, orgID, actorID); err != nil {
		return err
	}
	owner, err := HasRole(ctx, orgID, actorID, RoleOwner)
	if err != nil {
		return err
	}
	if !owner {
		return auth.Deny("Tylko właściciele mogą usunąć organizację.")
	}
	_, err = model.Query[models.Organization]().WhereEq("id", orgID).Delete(ctx)
	return err
}

// AddMember adds an existing app user to the org directly, without an
// invite. It follows the same rules as inviting: the actor needs the
// invite permission, only owners can add owners, and the seat quota
// applies.
func AddMember(ctx context.Context, orgID, actorID, userID int64, role Role) error {
	if role == "" {
		role = RoleMember
	}
	if err := RequirePermission(ctx, orgID, actorID, PermMemberInvite); err != nil {
		return err
	}
	if _, err := GetRolePermissions(ctx, orgID, role); err != nil {
		if errors.Is(err, ErrUnknownRole) {
			return Invalid("role", "Nieznana rola.")
		}
		return err
	}
	if role == RoleOwner {
		owner, err := HasRole(ctx, orgID, actorID, RoleOwner)
		if err != nil {
			return err
		}
		if !owner {
			return Invalid("role", "Tylko właściciele mogą dodawać właścicieli.")
		}
	}
	existing, err := FindMember(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if existing != nil {
		return Invalid("user_id", "Ten użytkownik jest już członkiem organizacji.")
	}
	if err := checkSeatLimit(ctx, orgID); err != nil {
		return err
	}
	return model.Create(ctx, &models.OrganizationMember{
		OrganizationID: orgID,
		UserID:         userID,
		Role:           string(role),
	})
}

// RejectInvitation lets the invitee decline their own invite. The email
// match is the authorization: anything else (unknown, accepted, expired,
// or another address) reads as not found. The row is deleted, like a
// cancellation.
func RejectInvitation(ctx context.Context, inviteID int64, userEmail string) error {
	inv, err := model.Query[models.OrganizationInvitation]().WhereEq("id", inviteID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return ErrInvitationNotFound
		}
		return err
	}
	now := date.Now(ctx)
	if inv.IsAccepted() || inv.IsExpired(now) || !strings.EqualFold(inv.Email, userEmail) {
		return ErrInvitationNotFound
	}
	_, err = model.Query[models.OrganizationInvitation]().WhereEq("id", inviteID).Delete(ctx)
	return err
}

// ListInvitations returns the org's unaccepted invites, newest first, for
// the invites index. Only members who can invite may list.
func ListInvitations(ctx context.Context, orgID, actorID int64) ([]models.OrganizationInvitation, error) {
	if err := RequirePermission(ctx, orgID, actorID, PermMemberInvite); err != nil {
		return nil, err
	}
	return model.Query[models.OrganizationInvitation]().
		WhereEq("organization_id", orgID).
		WhereNull("accepted_at").
		OrderByDesc("created_at").
		Get(ctx)
}

// ListUserInvitations returns the pending invites awaiting an email
// address: unaccepted and unexpired, newest first. It powers the "your
// invitations" list and takes no actor, since the invitee may not belong
// to any org yet. Accepting still verifies the address.
func ListUserInvitations(ctx context.Context, email string) ([]models.OrganizationInvitation, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return []models.OrganizationInvitation{}, nil
	}
	return model.Query[models.OrganizationInvitation]().
		WhereEq("email", email).
		WhereNull("accepted_at").
		Where("expires_at", ">", date.Now(ctx)).
		OrderByDesc("created_at").
		Get(ctx)
}

// ListTeams returns the org's teams ordered by name. Team names alone
// reveal nothing sensitive, so plain membership is enough to list.
func ListTeams(ctx context.Context, orgID, actorID int64) ([]models.Team, error) {
	if _, err := RequireMember(ctx, orgID, actorID); err != nil {
		return nil, err
	}
	return model.Query[models.Team]().
		WhereEq("organization_id", orgID).
		OrderBy("name").
		Get(ctx)
}

// ListTeamMembers returns the memberships of one team. The app joins user
// display data itself against its own users table.
func ListTeamMembers(ctx context.Context, orgID, actorID, teamID int64) ([]models.TeamMember, error) {
	if _, err := RequireMember(ctx, orgID, actorID); err != nil {
		return nil, err
	}
	if _, err := teamInOrg(ctx, orgID, teamID); err != nil {
		return nil, err
	}
	return model.Query[models.TeamMember]().
		WhereEq("team_id", teamID).
		OrderBy("id").
		Get(ctx)
}

// ListUserTeams returns the teams userID belongs to in the org. The actor
// must be a member; the target can be anyone in the org, so member lists
// and admin views share one path.
func ListUserTeams(ctx context.Context, orgID, actorID, userID int64) ([]models.Team, error) {
	if _, err := RequireMember(ctx, orgID, actorID); err != nil {
		return nil, err
	}
	rows, err := model.Query[models.TeamMember]().WhereEq("user_id", userID).Get(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []models.Team{}, nil
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.TeamID)
	}
	return model.Query[models.Team]().
		WhereIn("id", ids).
		WhereEq("organization_id", orgID).
		OrderBy("name").
		Get(ctx)
}

// UpdateTeam renames a team. Team names stay unique per org: a clash reads
// as a field error, not a server error.
func UpdateTeam(ctx context.Context, orgID, actorID, teamID int64, name string) (models.Team, error) {
	if err := RequirePermission(ctx, orgID, actorID, PermTeamManage); err != nil {
		return models.Team{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return models.Team{}, Invalid("name", "Nazwa jest wymagana.")
	}
	team, err := teamInOrg(ctx, orgID, teamID)
	if err != nil {
		return models.Team{}, err
	}
	team.Name = name
	if err := model.Save(ctx, &team); err != nil {
		if db.IsUniqueViolation(err) {
			return models.Team{}, Invalid("name", "Ta nazwa jest już zajęta.")
		}
		return models.Team{}, err
	}
	return team, nil
}

// UpdateCustomRole renames a custom role and replaces its permission list.
// Names stay lowercase and unique per org, and cannot collide with a
// default role. Members holding the role keep it; their effective
// permissions change with the row.
func UpdateCustomRole(ctx context.Context, orgID, actorID, roleID int64, name string, permissions []Permission) (models.OrganizationRole, error) {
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
	role, err := model.Query[models.OrganizationRole]().
		WhereEq("id", roleID).
		WhereEq("organization_id", orgID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.OrganizationRole{}, ErrUnknownRole
		}
		return models.OrganizationRole{}, err
	}
	role.Name = name
	role.Permissions.V = make([]string, 0, len(permissions))
	for _, p := range permissions {
		p = Permission(strings.TrimSpace(string(p)))
		if p == "" {
			return models.OrganizationRole{}, Invalid("permissions", "Uprawnienia nie mogą być puste.")
		}
		role.Permissions.V = append(role.Permissions.V, string(p))
	}
	if err := model.Save(ctx, &role); err != nil {
		if db.IsUniqueViolation(err) {
			return models.OrganizationRole{}, Invalid("name", "Ta nazwa jest już zajęta.")
		}
		return models.OrganizationRole{}, err
	}
	return role, nil
}

// DeleteCustomRole deletes a per-org custom role. Members holding it lose
// its permissions (see PermissionMap) until they are moved to another
// role; nothing is reassigned automatically.
func DeleteCustomRole(ctx context.Context, orgID, actorID, roleID int64) error {
	if err := RequirePermission(ctx, orgID, actorID, PermMemberManage); err != nil {
		return err
	}
	n, err := model.Query[models.OrganizationRole]().
		WhereEq("id", roleID).
		WhereEq("organization_id", orgID).
		Delete(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrUnknownRole
	}
	return nil
}
