// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/ogen-go/ogen/ogenerrors"
	"github.com/ogen-go/ogen/validate"

	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// lang is the language the API's problems are written in.
const lang = msg.English

// problem returns the problem of status titled title.
func problem(status int, title string) *apigen.ProblemStatusCode {
	return &apigen.ProblemStatusCode{
		StatusCode: status,
		Response:   apigen.Problem{Type: "about:blank", Title: title, Status: status},
	}
}

// titled returns the problem of status, with the one title it has; or the
// server's problem for a status the API never answers on its own, or that
// has more than one.
func titled(status int) *apigen.ProblemStatusCode {
	title, ok := map[int]func(msg.Lang) string{
		http.StatusBadRequest:            msg.ProblemInvalid,
		http.StatusUnauthorized:          msg.ProblemUnauthenticated,
		http.StatusForbidden:             msg.ProblemForbidden,
		http.StatusNotFound:              msg.ProblemNotFound,
		http.StatusMethodNotAllowed:      msg.ProblemMethod,
		http.StatusRequestEntityTooLarge: msg.ProblemTooLarge,
		http.StatusUnsupportedMediaType:  msg.ProblemNotJSON,
		http.StatusUnprocessableEntity:   msg.ProblemRefused,
		http.StatusTooManyRequests:       msg.ProblemTooMany,
	}[status]
	if !ok {
		return serverProblem()
	}
	return problem(status, title(lang))
}

// serverProblem returns the problem of a call the server failed, which
// says nothing of why.
func serverProblem() *apigen.ProblemStatusCode {
	return problem(http.StatusInternalServerError, msg.ProblemServer(lang))
}

// invalid returns the 400 problem whose detail is detail.
func invalid(detail string) *apigen.ProblemStatusCode {
	p := titled(http.StatusBadRequest)
	p.Response.Detail = apigen.NewOptString(detail)
	return p
}

// writeProblem answers w with p, as the generated server answers one.
func writeProblem(w http.ResponseWriter, p *apigen.ProblemStatusCode) {
	body, err := p.Response.MarshalJSON()
	if err != nil {
		// A Problem the API builds always encodes.
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.StatusCode)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(body)
}

// NewError returns the problem the generated server answers err with:
// an error of a use case, of decoding the call, or of its token.
func (s *service) NewError(ctx context.Context, err error) *apigen.ProblemStatusCode {
	return s.problemOf(ctx, err)
}

// errorHandler answers an error the generated server meets outside
// NewError, as in writing an answer, as NewError does.
func (s *service) errorHandler(ctx context.Context, w http.ResponseWriter, _ *http.Request, err error) {
	writeProblem(w, s.problemOf(ctx, err))
}

// problemOf returns the problem err is answered with, and sets on the
// call's writer the headers it needs: WWW-Authenticate on a 401, and
// Retry-After on a 429. A problem of the server is logged, with the
// request's ID and the error, whose message holds nothing of the call's
// body or token.
func (s *service) problemOf(ctx context.Context, err error) *apigen.ProblemStatusCode {
	if ae, ok := errors.AsType[app.Error](err); ok {
		return s.appProblem(ctx, err, ae)
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return titled(http.StatusRequestEntityTooLarge)
	}
	if _, ok := errors.AsType[*validate.InvalidContentTypeError](err); ok {
		return titled(http.StatusUnsupportedMediaType)
	}
	if se, ok := errors.AsType[*ogenerrors.SecurityError](err); ok &&
		errors.Is(se.Err, ogenerrors.ErrSecurityRequirementIsNotSatisfied) {
		bad := s.badToken(callOf(ctx))
		return s.appProblem(ctx, bad, bad)
	}
	if dp, ok := errors.AsType[*ogenerrors.DecodeParamError](err); ok {
		return invalid(fmt.Sprintf("%s: %q", dp.In, dp.Name))
	}
	if _, ok := errors.AsType[*ogenerrors.DecodeRequestError](err); ok {
		return invalid(bodyDetail(err))
	}
	return s.serverError(ctx, err)
}

// serverError logs err, with the request's ID, and returns the server's
// problem.
func (s *service) serverError(ctx context.Context, err error) *apigen.ProblemStatusCode {
	s.d.Log.ErrorContext(ctx, "an API call failed on the server", "request_id", requestID(ctx), "error", err)
	return serverProblem()
}

// bodyDetail returns what a 400 says of a body the generated server could
// not decode, err: what went wrong, and the fields it names, never a
// value the body holds.
func bodyDetail(err error) string {
	if errors.Is(err, validate.ErrBodyRequired) {
		return "the body is missing"
	}
	if ve, ok := errors.AsType[*validate.Error](err); ok {
		names := make([]string, 0, len(ve.Fields))
		for _, f := range ve.Fields {
			names = append(names, strconv.Quote(f.Name))
		}
		return "these fields have values outside their limits: " + strings.Join(names, ", ")
	}
	return "the body is not JSON of this operation's shape, as api/openapi.yaml gives it"
}

// appProblem returns the problem of ae, one of the errors err wraps.
func (s *service) appProblem(ctx context.Context, err error, ae app.Error) *apigen.ProblemStatusCode {
	c := callOf(ctx)
	switch ae := ae.(type) {
	case *app.UnauthenticatedError:
		if c != nil {
			c.w.Header().Set("WWW-Authenticate", "Bearer")
		}
		return titled(http.StatusUnauthorized)
	case *app.ForbiddenError:
		if attrs, ok := s.refusalAttrs(ctx, c); ok {
			s.d.Log.WarnContext(ctx, refusedScopeMsg, attrs...)
		}
		return titled(http.StatusForbidden)
	case *app.NotFoundError:
		if attrs, ok := s.refusalAttrs(ctx, c); ok {
			s.d.Log.InfoContext(ctx, refusedReachMsg, attrs...)
		}
		return titled(http.StatusNotFound)
	case *app.InvalidError:
		return refused(err, ae)
	case *app.ConflictError:
		return s.conflict(ctx, err)
	case *app.RateLimitedError:
		if c != nil {
			c.w.Header().Set("Retry-After", strconv.FormatInt(ae.RetryAfterSeconds(), 10))
		}
		return titled(http.StatusTooManyRequests)
	case *app.StepUpRequiredError:
		return s.serverError(ctx, fmt.Errorf("a use case asked for a fresh sign-in, which no API call has: %w", err))
	}
	return s.serverError(ctx, fmt.Errorf("a use case answered an error of a kind the API does not know: %w", err))
}

// What the operator's log is told of a call made with a token that works
// and refused what it asked: a 403 at WARN, a 404 at INFO, as an honest
// program gets one for a post deleted meanwhile.
const (
	refusedScopeMsg = "a call was refused, as its token may not do that"
	refusedReachMsg = "a call was refused, as its token reaches no such blog or post"
)

// refusalAttrs returns what the operator's log says of the call c, of
// ctx, when it was made with a token that works and was refused: the
// token's public ID, never the token, the route and the request's ID. It
// is false for a call with no such token, whose refusal is logged where
// its token was found unusable.
func (s *service) refusalAttrs(ctx context.Context, c *call) ([]any, bool) {
	if c == nil || !c.authed {
		return nil, false
	}
	return []any{
		"token", s.d.Tokens.Info(c.caller).PublicID.String(), "route", c.route, "request_id", requestID(ctx),
	}, true
}

// conflict returns the 409 of err, by what the conflict is.
func (s *service) conflict(ctx context.Context, err error) *apigen.ProblemStatusCode {
	switch {
	case errors.Is(err, post.ErrPageLimit):
		return problem(http.StatusConflict, msg.ProblemPagesLimit(lang))
	case errors.Is(err, post.ErrPostLimit):
		return problem(http.StatusConflict, msg.ProblemPostsLimit(lang))
	case errors.Is(err, app.ErrBlogSuspended):
		return problem(http.StatusConflict, msg.ProblemSuspended(lang))
	case errors.Is(err, post.ErrIsDraft):
		return problem(http.StatusConflict, msg.ProblemDraftAlready(lang))
	}
	return s.serverError(ctx, fmt.Errorf("a use case answered a conflict the API has no title for: %w", err))
}

// stale returns the 409 of a save on a version the post has moved past,
// with the version it is at.
func stale(theirs post.Version) *apigen.ProblemStatusCode {
	p := problem(http.StatusConflict, msg.ProblemStale(lang))
	if theirs <= math.MaxInt32 {
		p.Response.Version = apigen.NewOptInt(int(theirs))
	}
	return p
}

// refused returns the problem of err, which first refuses inv: a 400 for
// a cursor or a limit, which the document checks, and otherwise a 422
// with each field err refuses beside the editor's line for it.
func refused(err error, inv *app.InvalidError) *apigen.ProblemStatusCode {
	if inv.Field == app.FieldCursor || inv.Field == app.FieldLimit {
		return invalid(fmt.Sprintf("query: %q", string(inv.Field)))
	}
	p := titled(http.StatusUnprocessableEntity)
	for _, each := range invalidsOf(err) {
		line, ok := msg.PadProblem(lang, err, each, "UTC")
		if !ok {
			line = msg.InvalidReason(lang, each.Reason)
		}
		p.Response.Errors = append(p.Response.Errors, apigen.ProblemErrorsItem{Field: fieldName(each.Field), Message: line})
	}
	return p
}

// joinedError is an error that wraps more than one, as errors.Join and a
// fmt.Errorf with two %w make.
type joinedError interface {
	error
	Unwrap() []error
}

// invalidsOf returns every *app.InvalidError err holds, in order.
func invalidsOf(err error) []*app.InvalidError {
	if j, ok := errors.AsType[joinedError](err); ok {
		var out []*app.InvalidError
		for _, part := range j.Unwrap() {
			out = append(out, invalidsOf(part)...)
		}
		return out
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok {
		return []*app.InvalidError{inv}
	}
	return nil
}

// fieldName returns f as the document names the field of a post.
func fieldName(f app.Field) string {
	if f == app.FieldPostTitle {
		return "title"
	}
	return string(f)
}
