package orgs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/antostryniu/orgstack/subs"
)

// BulkInviteStatus is one row's outcome in a batch invite.
type BulkInviteStatus string

const (
	BulkInviteSent           BulkInviteStatus = "sent"
	BulkInviteAlreadyMember  BulkInviteStatus = "alreadyMember"
	BulkInviteAlreadyInvited BulkInviteStatus = "alreadyInvited"
	BulkInviteFailed         BulkInviteStatus = "failed"
)

// BulkInviteItem is one batch row: email plus role plus optional team.
type BulkInviteItem struct {
	Email  string
	Role   Role
	TeamID int64
}

// BulkInviteResult pairs a row with its outcome. RawToken is set for sent
// rows only, so the caller can mail the link; never flash it to the page.
type BulkInviteResult struct {
	Email    string
	Role     Role
	Status   BulkInviteStatus
	Message  string
	RawToken string
}

// SeatLimitError reports that a batch invite would exceed the org's seat
// quota. Remaining is how many new invites still fit, so the caller knows
// how much of the list can be invited safely.
type SeatLimitError struct {
	Remaining int
}

func (e *SeatLimitError) Error() string {
	if e.Remaining <= 0 {
		return "Ta organizacja nie ma wolnych miejsc na nowe zaproszenia."
	}
	return fmt.Sprintf("Za mało wolnych miejsc na ten import. Dostępne miejsca: %d.", e.Remaining)
}

// BulkInvite invites every row through InviteMember. The whole batch is
// rejected before any invite is created when it needs more seats than the
// org has left, so a quota failure never leaves a half-imported list.
// Rows that resolve to an existing member or a pending invite are
// reported, not re-invited.
func BulkInvite(ctx context.Context, orgID, inviterID int64, items []BulkInviteItem) ([]BulkInviteResult, error) {
	if err := ensureBulkSeatCapacity(ctx, orgID, items); err != nil {
		return nil, err
	}
	results := make([]BulkInviteResult, 0, len(items))
	sent := make(map[string]struct{}, len(items))
	for _, item := range items {
		email := strings.ToLower(strings.TrimSpace(item.Email))
		role := item.Role
		if _, dup := sent[email]; dup {
			// An earlier row in this batch just invited this email, so
			// a pending invite now exists: report it as such instead of
			// sending (and killing) a second token for the same address.
			// Only sent rows mark the address. Failures and skips fall
			// through to their own outcome below.
			results = append(results, BulkInviteResult{Email: email, Role: role, Status: BulkInviteAlreadyInvited})
			continue
		}
		fail := func(err error) {
			msg := err.Error()
			var invalid *InvalidInput
			if errors.As(err, &invalid) {
				if msgs := invalid.Fields.Messages("email"); len(msgs) > 0 {
					msg = msgs[0]
				} else if msgs := invalid.Fields.Messages("role"); len(msgs) > 0 {
					msg = msgs[0]
				} else if msgs := invalid.Fields.Messages("team_id"); len(msgs) > 0 {
					msg = msgs[0]
				}
			}
			results = append(results, BulkInviteResult{Email: email, Role: role, Status: BulkInviteFailed, Message: msg})
		}
		isMember, err := emailIsMember(ctx, orgID, email)
		if err != nil {
			fail(err)
			continue
		}
		if isMember {
			results = append(results, BulkInviteResult{Email: email, Role: role, Status: BulkInviteAlreadyMember})
			continue
		}
		hasPending, err := emailHasPendingInvite(ctx, orgID, email)
		if err != nil {
			fail(err)
			continue
		}
		if hasPending {
			results = append(results, BulkInviteResult{Email: email, Role: role, Status: BulkInviteAlreadyInvited})
			continue
		}
		res, err := InviteMember(ctx, orgID, inviterID, email, role, item.TeamID)
		if err != nil {
			fail(err)
			continue
		}
		sent[email] = struct{}{}
		results = append(results, BulkInviteResult{Email: email, Role: Role(res.Invitation.Role), Status: BulkInviteSent, RawToken: res.RawToken})
	}
	return results, nil
}

// ensureBulkSeatCapacity counts the distinct rows that would need a new
// seat (not a member, no pending invite to replace) and rejects the batch
// up front when they do not fit. Invalid rows are left for the per-row
// outcome pass and do not reserve a seat.
func ensureBulkSeatCapacity(ctx context.Context, orgID int64, items []BulkInviteItem) error {
	needed := 0
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		email := strings.ToLower(strings.TrimSpace(item.Email))
		if email == "" || !strings.Contains(email, "@") {
			continue
		}
		if _, ok := seen[email]; ok {
			continue
		}
		seen[email] = struct{}{}

		isMember, err := emailIsMember(ctx, orgID, email)
		if err != nil {
			return err
		}
		if isMember {
			continue
		}
		hasPending, err := emailHasPendingInvite(ctx, orgID, email)
		if err != nil {
			return err
		}
		if hasPending {
			continue
		}
		needed++
	}
	if needed == 0 {
		return nil
	}
	remaining, err := RemainingSeats(ctx, orgID)
	if err != nil {
		return err
	}
	if remaining != subs.Unlimited && needed > remaining {
		return &SeatLimitError{Remaining: remaining}
	}
	return nil
}
