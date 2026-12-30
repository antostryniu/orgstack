package orgs

import (
	"context"
	"time"

	"github.com/antostryniu/orgstack/subs"
)

// DefaultInviteTTL is the invite lifetime when Options.InviteTTL is zero.
const DefaultInviteTTL = 7 * 24 * time.Hour

// Config carries everything orgs needs that varies per application.
// orgstack.New wires it from Options at boot; tests call Configure
// directly. It is process-wide: do not install two packages with different
// catalogs in one process.
type Config struct {
	Catalog subs.Catalog
	// InviteTTL overrides the invite lifetime. Zero keeps DefaultInviteTTL.
	InviteTTL time.Duration
	// DefaultRoles overrides DefaultRolePermissions. Nil keeps them.
	DefaultRoles map[Role][]Permission
	// FindUserByEmail resolves an app user ID by email. Nil skips the
	// invite duplicate check.
	FindUserByEmail func(ctx context.Context, email string) (userID int64, ok bool, err error)
}

var configured = Config{}

// Configure installs the application config. Called once at boot by
// orgstack.Register.
func Configure(cfg Config) {
	if cfg.InviteTTL == 0 {
		cfg.InviteTTL = DefaultInviteTTL
	}
	if cfg.DefaultRoles != nil {
		cp := make(map[Role][]Permission, len(cfg.DefaultRoles))
		for role, perms := range cfg.DefaultRoles {
			cp[role] = append([]Permission(nil), perms...)
		}
		cfg.DefaultRoles = cp
	}
	configured = cfg
	subs.Configure(cfg.Catalog)
}

// inviteTTL returns the configured invite lifetime.
func inviteTTL() time.Duration {
	if configured.InviteTTL == 0 {
		return DefaultInviteTTL
	}
	return configured.InviteTTL
}

// rolePermissions resolves the configured built-in map.
func rolePermissions() map[Role][]Permission {
	if configured.DefaultRoles != nil {
		return configured.DefaultRoles
	}
	return DefaultRolePermissions
}

// findUserByEmail resolves an app user ID by email, or reports unknown
// when no hook is configured.
func findUserByEmail(ctx context.Context, email string) (int64, bool, error) {
	if configured.FindUserByEmail == nil {
		return 0, false, nil
	}
	return configured.FindUserByEmail(ctx, email)
}
