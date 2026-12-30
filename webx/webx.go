// Package webx holds the HTTP helpers shared by every handler package:
// mapping domain errors to responses. The nav Page() builder deliberately
// lives in the app, not here, because it composes app-owned user display data,
// and this library never names the app's User type (see docs/spec.md §1).
package webx

import (
	"errors"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"github.com/antostryniu/orgstack/orgs"
)

// Expected maps one domain sentinel to its user-facing outcome.
// Build values with Toast, NotFound, or Deny and pass them to Fail.
type Expected struct {
	target   error
	message  string
	behavior expectedBehavior
}

type expectedBehavior int

const (
	expectFlash expectedBehavior = iota
	expectNotFound
	expectDeny
)

// Toast stays on the page with a red toast (302 + Back).
// Use for expected outcomes the user can act on.
func Toast(target error, message string) Expected {
	return Expected{target: target, message: message, behavior: expectFlash}
}

// NotFound renders a 404. Use when the client probed an ID
// it must not know exists (cross-tenant mismatch, stale token).
func NotFound(target error) Expected {
	return Expected{target: target, behavior: expectNotFound}
}

// Deny renders a 403 page carrying message. Use for direct visits
// (email links, disabled features) with no form to return to.
func Deny(target error, message string) Expected {
	return Expected{target: target, message: message, behavior: expectDeny}
}

// Fail maps a domain error returned by an action to its HTTP
// response: expected sentinels go to their mapped outcome, field problems
// go back to the form (422), everything else renders by status
// (deny → 403/404, bug → 500).
func Fail(r *web.Request, err error, expected ...Expected) *web.Response {
	for _, e := range expected {
		if errors.Is(err, e.target) {
			switch e.behavior {
			case expectFlash:
				inertia.Flash(r, "error", e.message)
				return web.Back()
			case expectNotFound:
				return web.Fail(auth.DenyAsNotFound())
			case expectDeny:
				return web.Fail(auth.Deny(e.message))
			}
		}
	}
	var invalid *orgs.InvalidInput
	if errors.As(err, &invalid) {
		return web.InvalidErrors(invalid.Fields)
	}
	return web.Fail(err)
}
