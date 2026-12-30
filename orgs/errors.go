package orgs

import (
	"errors"
)

// Domain failures without a form field. Match them with errors.Is.
// Handlers map them to responses with webx.Fail. The messages are Polish
// because they can reach users verbatim (BulkInvite row messages, CLI
// output, debug error pages), matching every other user-facing string in
// the library; errors.Is identity is unaffected.
//
// Invite failures deliberately collapse: unknown, used, and expired tokens
// all read as ErrInvitationNotFound, so probers learn nothing from error
// differences. There are no separate expired/used sentinels.
var (
	ErrUnknownRole          = errors.New("nieznana rola")
	ErrLastOwner            = errors.New("nie można usunąć ostatniego właściciela")
	ErrRemoveSelf           = errors.New("nie można usunąć samego siebie")
	ErrOrganizationNotFound = errors.New("nie znaleziono organizacji")
	ErrInvitationNotFound   = errors.New("nie znaleziono zaproszenia")
)
