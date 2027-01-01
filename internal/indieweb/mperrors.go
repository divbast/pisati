// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/micropub"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func invalid(line string) error {
	return micropub.Error{Code: micropub.ErrInvalidRequest, Description: line}
}

func (s *server) mpFailure(w http.ResponseWriter, r *http.Request, err error, zone string) {
	if e, ok := errors.AsType[micropub.Error](err); ok {
		mpError(w, e.Code.Status(), e.Code, e.Description)
		return
	}
	cause, _ := errors.AsType[app.Error](err)
	switch e := cause.(type) {
	case *app.UnauthenticatedError:
		w.Header().Set("WWW-Authenticate", "Bearer")
		mpError(w, http.StatusUnauthorized, micropub.ErrUnauthorized, "A valid token is needed")
	case *app.ForbiddenError:
		mpError(w, http.StatusUnauthorized, micropub.ErrInsufficientScope, "This token may not do that")
	case *app.NotFoundError:
		mpError(w, http.StatusBadRequest, micropub.ErrInvalidRequest, "No such post")
	case *app.InvalidError:
		mpError(w, http.StatusBadRequest, micropub.ErrInvalidRequest, mpLine(err, e, zone))
	case *app.ConflictError:
		line := "The post changed while it was being saved. Try again."
		switch {
		case errors.Is(err, app.ErrBlogSuspended):
			line = "This blog is suspended, so it can't be changed"
		case errors.Is(err, post.ErrPostLimit):
			line = "This blog has as many posts as it may have"
		case errors.Is(err, errUnpublished):
			line = "This post has changes on the website that aren't public yet. Publish them there, or restore an earlier version, then try again."
		}
		mpError(w, http.StatusConflict, micropub.ErrInvalidRequest, line)
	case *app.RateLimitedError:
		httpx.RefuseTooMany(w, r, e.RetryAfter, Refuser{})
	case *app.StepUpRequiredError, nil:
		s.failed(w, r, err)
	}
}

func mpLine(err error, e *app.InvalidError, zone string) string {
	field := map[app.Field]string{app.FieldPostTitle: "name", app.FieldText: "content", app.FieldDate: "published", app.FieldSlug: "mp-slug"}[e.Field]
	line, ok := msg.PadProblem(msg.English, err, e, zone)
	if !ok {
		line = msg.InvalidReason(msg.English, e.Reason)
	}
	if field == "" {
		return line
	}
	return field + ": " + line
}
