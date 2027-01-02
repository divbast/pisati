// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// WriteError answers r with the page err calls for, mapping each
// app.Error, found with errors.AsType, once:
//
//   - *app.NotFoundError: 404, marked private on a members-only site;
//   - *app.ForbiddenError: 403;
//   - *app.UnauthenticatedError: 303 See Other to /login, with the page to
//     come back to once the visitor has signed in as next (returnPage), and
//     Cache-Control: no-store;
//   - *app.StepUpRequiredError: 303 See Other to /account/confirm, with the
//     page to come back to once the visitor has confirmed it is them as
//     next (returnPage), and Cache-Control: no-store;
//   - *app.InvalidError: 400, saying which rule its Reason names, and never
//     what was sent; for CSS that can't be read, the line it stops at;
//   - *app.ConflictError: 409, saying that the blog is suspended, or that a
//     new blog is refused, for those two, and the conflict's own line for
//     any other;
//   - *app.RateLimitedError: 429, with Retry-After its whole seconds.
//
// Any other error, nil among them, is the server's fault: it is logged,
// once, at error level, unless the request has ended, and answered 500
// with a page that says nothing of it. Each page is the layout's, with the catalogue's text. Whether a
// cache may keep the answer is the site's cache policy's to decide.
func (s *Site) WriteError(w http.ResponseWriter, r *http.Request, err error) {
	s.made()
	l := msg.English
	e, ok := errors.AsType[app.Error](err)
	if !ok {
		s.serverError(w, r, err)
		return
	}
	switch e := e.(type) {
	case *app.NotFoundError:
		// A members-only site keeps all it says from strangers' caches and
		// from search engines, its 404 among it.
		if s.siteSettings(r).MembersOnly == site.On {
			markPrivate(r)
		}
		s.problem(w, r, http.StatusNotFound, msg.NotFoundTitle(l), msg.NotFoundBody(l))
	case *app.ForbiddenError:
		s.problem(w, r, http.StatusForbidden, msg.ForbiddenTitle(l), msg.ForbiddenBody(l))
	case *app.UnauthenticatedError:
		s.redirectToSignIn(w, r)
	case *app.StepUpRequiredError:
		s.redirectToConfirm(w, r)
	case *app.InvalidError:
		reason := msg.InvalidReason(l, e.Reason)
		if e.Field == app.FieldCSS && e.Reason == app.Malformed && e.Line > 0 {
			reason = msg.CSSUnreadable(l, e.Line)
		}
		s.problem(w, r, http.StatusBadRequest, msg.InvalidTitle(l), reason)
	case *app.ConflictError:
		s.problem(w, r, http.StatusConflict, msg.ConflictTitle(l), conflictBody(l, err))
	case *app.RateLimitedError:
		w.Header().Set("Retry-After", strconv.FormatInt(e.RetryAfterSeconds(), 10))
		s.problem(w, r, http.StatusTooManyRequests, msg.TooManyTitle(l), msg.TooManyBody(l))
	default:
		// Only a type outside app that embeds a variant reaches here: a
		// bug, which the server answers for.
		s.serverError(w, r, err)
	}
}

// conflictBody returns what the page of a conflict says: for a change to a
// suspended blog, and a new blog an admin's block holds off, the approved
// line of each; for any other, the conflict's own.
func conflictBody(l msg.Lang, err error) string {
	switch {
	case errors.Is(err, app.ErrBlogSuspended):
		return msg.EditingRefused(l)
	case errors.Is(err, app.ErrBlogsHeld):
		return msg.NewBlogRefused(l)
	}
	return msg.ConflictBody(l)
}

// Refuse answers r, which a middleware of httpx refused before any of the
// site's handlers, as httpx.Refuser asks: with the site's page for why's
// status, in the catalogue's words, the headers the middleware set kept.
// A Refusal web does not know is a bug, which the server answers for.
func (s *Site) Refuse(w http.ResponseWriter, r *http.Request, why httpx.Refusal) {
	s.made()
	l := msg.English
	switch why {
	case httpx.RefusedCrossOrigin:
		s.problem(w, r, why.Status(), msg.ForbiddenTitle(l), msg.ForbiddenBody(l))
	case httpx.RefusedTooLarge:
		if isAutosave(r) {
			// The pad's script reads JSON: the text is what makes its
			// body that long, so it says so, and keeps the text.
			s.refuseAutosave(w, r, why.Status(), app.FieldText, msg.PostTextTooLong(l))
			return
		}
		if isImport(r) {
			// Files are what make an import's form that large: it says
			// how much it takes.
			s.problem(w, r, why.Status(), msg.InvalidTitle(l), msg.ImportTooMuch(l, app.MaxImportFiles, importMB))
			return
		}
		s.problem(w, r, why.Status(), msg.InvalidTitle(l), msg.InvalidReason(l, app.TooLong))
	case httpx.RefusedTooMany:
		s.problem(w, r, why.Status(), msg.TooManyTitle(l), msg.TooManyBody(l))
	default:
		s.serverError(w, r, fmt.Errorf("httpx refused a request for the reason %d, which web does not know, %s", why,
			"which is a bug in Pisati"))
	}
}

// notFound answers a request for a page that does not exist.
func (s *Site) notFound(w http.ResponseWriter, r *http.Request) {
	s.WriteError(w, r, &app.NotFoundError{})
}

// serverError logs err, once, and answers 500 with a page that says
// nothing of it. Once the request has ended, as when its client left, err
// is no failure of the server's, whatever it says, and is not logged.
func (s *Site) serverError(w http.ResponseWriter, r *http.Request, err error) {
	l := msg.English
	if r.Context().Err() == nil {
		s.log.ErrorContext(r.Context(), "request answered with status 500, because Pisati could not complete it", "error", err)
	}
	s.problem(w, r, http.StatusInternalServerError, msg.ServerErrorTitle(l), msg.ServerErrorBody(l))
}

// problem answers with status and the page that says heading and body,
// with a link home. A 404 to a visitor with no session is a reading page,
// which any cache may keep, so it loads no script (readingPage), and so
// is a 503. A response whose policy already forbids scripts, as on a
// static file miss (httpx.CSP.NoScript), also uses that layout.
// Every other is the site's layout.
func (s *Site) problem(w http.ResponseWriter, r *http.Request, status int, heading, body string) {
	l := msg.English
	_, signedIn := SessionFrom(r.Context())
	_, scripted := httpx.Nonce(r.Context())
	var p page
	if (status == http.StatusNotFound && !signedIn) || status == http.StatusServiceUnavailable || !scripted {
		p = s.readingPage(r, heading)
	} else {
		p = s.page(r, heading)
	}
	s.renderPage(w, r, status, p, problemContent(l, heading, body))
}

// redirectToSignIn sends r to sign in: 303 See Other to the sign-in page,
// with the page returnPage gives as next, as a step-up's redirect does, and
// no cache keeping the answer, which depends on the Referer.
func (s *Site) redirectToSignIn(w http.ResponseWriter, r *http.Request) {
	next := s.returnPage(r, localPath{path: accountPath})
	redirectTo(w, signInPath+"?"+url.Values{string(nextField): {next.String()}}.Encode())
}

// The account pages that the sign-in and step-up redirects name.
const (
	// confirmPath is the page where a visitor confirms it is them.
	confirmPath = "/account/confirm"
	// accountPath is the account's own page, the sign-in and security
	// page, where a sign-in or a step-up comes back to when it has no page
	// of its own to go back to.
	accountPath = "/account"
	// signOutPath is where the sign-out form posts.
	signOutPath = "/logout"
)

// redirectToConfirm sends r to confirm that it is the account's own user:
// 303 See Other to the confirm page, with the page returnPage gives as
// next, and no cache keeping the answer, which depends on the Referer.
func (s *Site) redirectToConfirm(w http.ResponseWriter, r *http.Request) {
	next := s.returnPage(r, localPath{path: accountPath})
	redirectTo(w, confirmPath+"?"+url.Values{string(nextField): {next.String()}}.Encode())
}

// returnPage returns the page r comes back to once the visitor has signed
// in, or confirmed it is them, or fallback when it has none to go back to:
// the one rule of both redirects.
// For a GET or a HEAD, that is the path r asked for. For any other method,
// such as a form's POST, it is the page that sent r: its Referer's path,
// when the Referer is a URL of this site, and its path a page (isPage).
// It is never the path a POST was sent to, which may take no GET. Either
// way the path alone, never a query, which may hold what no next may
// carry, such as a token; and the path must be one that pagePath and
// pageNext take, or it is fallback.
func (s *Site) returnPage(r *http.Request, fallback localPath) localPath {
	var path string
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		p, ok := pagePath(r.URL)
		if !ok {
			return fallback
		}
		path = p
	} else {
		p, ok := refererPath(s.origin, r.Referer())
		if !ok || !s.isPage(p) {
			return fallback
		}
		path = p
	}
	if next, ok := pageNext(path); ok {
		return next
	}
	return fallback
}

// refererPath returns the path of referer, a Referer header's value, as
// pagePath gives it, when referer is a URL of the site at origin, which is
// a BaseURL's String: of the same scheme, host and port, with no user
// information.
func refererPath(origin, referer string) (string, bool) {
	u, err := url.Parse(referer)
	if err != nil || u.User != nil || u.Opaque != "" || u.Scheme+"://"+u.Host != origin {
		return "", false
	}
	return pagePath(u)
}

// pagePath returns u's path in the form it was sent in, its escapes kept,
// when it starts with / and holds no //, no \ and no control character,
// either as sent or once its escapes are decoded. Its query and fragment
// are left out.
func pagePath(u *url.URL) (string, bool) {
	path := u.EscapedPath()
	if !strings.HasPrefix(path, "/") || unsafePath(path) || unsafePath(u.Path) {
		return "", false
	}
	return path, true
}

// unsafePath reports whether p holds // or \, which a browser may read
// as the start of another host, or a control character, which a browser
// may drop before it reads a URL.
func unsafePath(p string) bool {
	return strings.Contains(p, "//") || strings.Contains(p, `\`) || strings.ContainsFunc(p, unicode.IsControl)
}

// pageNext returns p as the next of a sign-in or a step-up, or false
// unless parseLocalPath takes it and unsafePath does not: stricter than
// the theme switch's next, as it comes from a request's path or a header
// that no page of the site chose.
func pageNext(p string) (localPath, bool) {
	if unsafePath(p) {
		return localPath{}, false
	}
	return parseLocalPath(p)
}

// isPage reports whether a GET of path, a path of this site, shows a page
// to come back to: any path but the static files', blogs' CSS files' and
// the maths files', and but a route that
// takes another method and no GET, as a form's target does, whose answer
// the browser may be showing. A path no route takes is the 404 page, and
// counts as one.
func (s *Site) isPage(path string) bool {
	u := &url.URL{Path: path}
	if unescaped, err := url.PathUnescape(path); err == nil {
		u.Path, u.RawPath = unescaped, path
	}
	// No route names a host, so the request needs none.
	_, get := s.mux.Handler(&http.Request{Method: http.MethodGet, URL: u})
	switch get {
	case staticRoute, blogCSSRoute, mathsRoute, consentGet:
		return false
	case pagesMissing:
		_, post := s.mux.Handler(&http.Request{Method: http.MethodPost, URL: u})
		return post == ""
	}
	return get != ""
}
