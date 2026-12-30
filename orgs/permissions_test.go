package orgs

import "testing"

func TestHasPermissionWildcard(t *testing.T) {
	if !HasPermission([]Permission{PermMemberRead}, PermMemberRead) {
		t.Error("expected direct grant")
	}
	if HasPermission([]Permission{PermMemberRead}, PermMemberInvite) {
		t.Error("expected miss for ungranted permission")
	}
	if !HasPermission([]Permission{"*"}, "anything:at-all") {
		t.Error("expected wildcard to grant everything")
	}
	if !HasPermission(DefaultRolePermissions[RoleOwner], "anything:at-all") {
		t.Error("expected owner defaults to carry the wildcard")
	}
	if HasPermission(nil, PermMemberRead) {
		t.Error("expected nil perms to deny")
	}
}

func TestDefaultRolesCoverBackbone(t *testing.T) {
	for _, p := range []Permission{PermMemberRead, PermMemberInvite, PermMemberManage, PermTeamManage, PermOrgEdit} {
		if !HasPermission(DefaultRolePermissions[RoleAdmin], p) {
			t.Errorf("expected admin default to hold %q", p)
		}
	}
	if HasPermission(DefaultRolePermissions[RoleMember], PermMemberInvite) {
		t.Error("expected member default to miss member:invite")
	}
	if !HasPermission(DefaultRolePermissions[RoleMember], PermMemberRead) {
		t.Error("expected member default to hold member:read")
	}
}
