// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"context"
	"errors"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The conditions of gopherview's own that answer a request with an
// error.
var (
	// errUnknownView is a Gopher+ request for a view the item does not
	// list.
	errUnknownView = errors.New("the request names a view the item does not have")
	// errNoAttributes is a request for the attributes of a file no menu
	// lists, caps.txt or a web link's page, which has none.
	errNoAttributes = errors.New("the request asks for the attributes of a file that has none")
	// errSearchBusy is a search refused because as many as may run at
	// once are running.
	errSearchBusy = errors.New("as many searches as may run at once are running")
)

// failure returns the Failure that answers err:
//   - a view the item does not have, error 1, not available in that form;
//   - a site for members only, error 1, its one answer;
//   - something missing or hidden, or a file's attributes, error 1, not
//     found, the same for each;
//   - a render being drawn again, or the cap of searches, error 2, busy;
//   - the request's own end, error 2, busy, which no client reads;
//   - anything else, error 2, the server's fault, logged once, without
//     the request, whose selector and search words never reach the log.
func (h *Handler) failure(ctx context.Context, err error) gopher.Answer {
	fail := func(c gopher.Code, m string) gopher.Answer {
		return gopher.Failure{Code: c, Contact: h.origin.Contact, Message: m}
	}
	_, missing := errors.AsType[*app.NotFoundError](err)
	_, locked := errors.AsType[*app.LockedError](err)
	switch {
	case errors.Is(err, errUnknownView):
		return fail(gopher.CodeUnavailable, msg.GopherUnknownView(h.lang))
	case errors.Is(err, app.ErrSignInNeeded):
		return fail(gopher.CodeUnavailable, msg.GopherMembersOnly(h.lang))
	case missing, locked, errors.Is(err, errNoAttributes):
		return fail(gopher.CodeUnavailable, msg.GopherNotFound(h.lang))
	case errors.Is(err, app.ErrRenderBusy), errors.Is(err, errSearchBusy), ctx.Err() != nil:
		return fail(gopher.CodeTryLater, msg.GopherBusy(h.lang))
	}
	h.log.ErrorContext(ctx, "a gopher request could not be answered, so it was answered with error 2", "error", err)
	return fail(gopher.CodeTryLater, msg.GopherFault(h.lang))
}
