package tests

import (
	"errors"
	"net/http"
	"testing"

	"go.laravel.com/web"

	"github.com/antostryniu/orgstack/orgs"
	"github.com/antostryniu/orgstack/webx"
)

// TestWebxStatusMapping proves the error-to-response contract without HTTP:
// unexpected errors are 500s with their cause, sentinels map only when the
// caller opts in, field failures become input errors.
func TestWebxStatusMapping(t *testing.T) {
	t.Run("unexpected error is a 500", func(t *testing.T) {
		boom := errors.New("boom")
		res := webx.Fail(nil, boom)
		if res.Status != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", res.Status)
		}
		if !errors.Is(res.Cause(), boom) {
			t.Errorf("expected cause %v, got %v", boom, res.Cause())
		}
	})

	t.Run("unmapped sentinel falls through to 500, never toasted", func(t *testing.T) {
		res := webx.Fail(nil, orgs.ErrLastOwner)
		if res.Status != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", res.Status)
		}
	})

	t.Run("field failure becomes a field error, not a 500", func(t *testing.T) {
		res := webx.Fail(nil, orgs.Invalid("email", "Nazwa jest wymagana."))
		if res.Status == http.StatusInternalServerError {
			t.Error("field failure must not render as 500")
		}
		inputErr := new(web.InputError)
		if !errors.As(res.Cause(), &inputErr) {
			t.Fatalf("expected *web.InputError cause, got %T", res.Cause())
		}
		if len(inputErr.Fields.Messages("email")) == 0 {
			t.Error("expected an email field error")
		}
	})

	t.Run("mapped sentinel renders its status", func(t *testing.T) {
		res := webx.Fail(nil, orgs.ErrInvitationNotFound,
			webx.NotFound(orgs.ErrInvitationNotFound))
		if res.Status != http.StatusNotFound {
			t.Errorf("expected 404, got %d", res.Status)
		}

		res = webx.Fail(nil, orgs.ErrLastOwner,
			webx.Deny(orgs.ErrLastOwner, "Ta czynność nie jest dozwolona."))
		if res.Status != http.StatusForbidden {
			t.Errorf("expected 403, got %d", res.Status)
		}
	})

	t.Run("wrong sentinel does not match", func(t *testing.T) {
		res := webx.Fail(nil, orgs.ErrLastOwner,
			webx.NotFound(orgs.ErrInvitationNotFound))
		if res.Status != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", res.Status)
		}
	})
}
