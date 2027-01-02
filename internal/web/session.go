// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package web serves Pisati's website. Site holds every route, each
// registered with Site.Route, which declares who may use it, whether it is
// cross-origin isolated and its body limit, behind one cache policy; it
// renders the pages through templ, with text from package msg, and maps
// each app.Error to its page with WriteError. SessionMiddleware loads
// each request's session from its cookie, and SessionFrom hands it to
// the handlers. Assets gives pages the front end's stylesheets and
// scripts, each checked by its integrity value, and serves them under
// /static/.
package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// sessionKey keys the request's session in its context.
type sessionKey struct{}

// The messages SessionMiddleware logs a failure with, each answered 500.
const (
	loadFailed   = "session not read from the database, so the request was answered with status 500"
	rotateFailed = "session not given a new ID, so the request was answered with status 500"
)

// agentChanged is the message SessionMiddleware warns with of a session's
// request from another browser or system than the session signed in from.
const agentChanged = "a session's request came from another browser or system than the one it signed in from; " +
	"the session was kept"

// SessionMiddleware loads the session that each request's session cookie
// names, with sessions.Load, and hands it on in the request's context,
// for SessionFrom. It reads only the cookie of sessions.CookieName: over
// https, a pisati cookie, which another host could have set, is not
// read. A request without the cookie goes on with no session.
//
// It parses the cookie's value with auth.ParseToken, once, here at the
// edge. A cookie that names no live session, being malformed, unknown,
// destroyed or expired, is cleared with sessions.Clear's expiring cookie,
// and the request goes on with no session. A malformed one never reaches
// the database. Each such request whose ID Pisati never issued, or
// issued longer ago than its cookie lives, is counted against its client
// by bad, which warns of them as BadCookies says. A cookie of a session
// that has ended, as sessions.Ended says, as a browser comes back with
// after a sign-out or an hour away, is cleared and counted nowhere.
//
// A session whose request comes from another browser or system than the
// session signed in from, as auth.ReadAgent reads its User-Agent, is
// logged to log at warn level, with the public IDs of the session and its
// account and the two browsers and systems, and the session is kept: the
// reading is coarse, and a browser may change how it names itself, as a
// phone's desktop-site switch does. Each change is logged once: the
// session's next request from the same one logs nothing, and only a
// change to yet another, or back and then away again, logs again. The
// middleware remembers this for 65,536 sessions at most, in memory, the
// one heard from longest ago forgotten first.
//
// A session whose account's role has changed since it got its ID
// (Session.RotateDue), as the operator's CLI changes it, is given a new
// ID first, with sessions.Rotate, keeping its step-up: the answer sets
// the new cookie, and the request goes on with the session under its new
// ID, while the old one names no session any more. There is no grace
// window for the old ID. A request that loaded the session before another
// request rotated it, and finds at its own rotation that it has another ID
// or has ended, goes on with no session and leaves its cookie as it is. A
// request that comes with the old ID after the rotation finds no session,
// and clears the cookie as for any other ID that names none, which can
// overwrite the new cookie the rotating request's answer set: the browser
// then signs in once more. That is the cost of browsers that send several
// requests at once just after a role change.
//
// When the session cannot be looked up or given its new ID, the database
// failing, the failure is logged to log, once and without the cookie, and
// the request is answered 500 with Cache-Control: no-store, its handler
// never called. It is not served as signed out: a signed-in user would
// then be sent to sign in again for the server's fault, which signing in
// would not mend, and the cookie is left as it is, since it may well name
// a live session. A failed touch fails nothing: sessions.Load serves the
// session and logs it. A request whose context ends first, its client
// gone, is answered with nothing and logged nowhere.
//
// A nil sessions, bad or log, the zero Sessions, or a BadCookies that
// NewBadCookies did not make, is a bug, and SessionMiddleware panics on
// it.
func SessionMiddleware(sessions *app.Sessions, bad *BadCookies, log *slog.Logger) httpx.Middleware {
	name := sessionMiddlewareCookie(sessions, bad, log)
	changes := newAgentChanges()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// r.Cookie fails only with http.ErrNoCookie.
			c, err := r.Cookie(name)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			ctx := r.Context()
			loadErr := func(err error) {
				if sessionAnswerFailed(ctx, w) {
					log.ErrorContext(ctx, loadFailed, "error", err)
				}
			}
			signedOut := func() {
				expired := sessions.Clear()
				http.SetCookie(w, &expired)
				next.ServeHTTP(w, r)
			}
			t, ok := auth.ParseToken(c.Value)
			if !ok {
				bad.seen(r)
				signedOut()
				return
			}
			sess, ok, err := sessions.Load(ctx, t)
			if err != nil {
				loadErr(err)
				return
			}
			if !ok {
				ended, err := sessions.Ended(ctx, t)
				if err != nil {
					loadErr(err)
					return
				}
				if !ended {
					bad.seen(r)
				}
				signedOut()
				return
			}
			if sess.RotateDue() {
				if sess, ok = rotateSession(w, r, next, sessions, sess, log); !ok {
					return
				}
			}
			sessionNoteAgent(ctx, log, changes, sess, auth.ReadAgent(r.UserAgent()))
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sessionKey{}, sess)))
		})
	}
}

// rotateSession gives sess its new ID, as SessionMiddleware says, and
// sets its cookie on w. It returns the session under its new ID and true
// when the request goes on with it. Otherwise it has served r through
// next with no session, or answered it, and returns false.
func rotateSession(w http.ResponseWriter, r *http.Request, next http.Handler, sessions *app.Sessions, sess app.Session,
	log *slog.Logger,
) (app.Session, bool) {
	ctx := r.Context()
	rotated, err := sessions.Rotate(ctx, sess, sess.Method(), app.StepUpKept)
	if errors.Is(err, app.ErrSessionGone) {
		// The ID names no session any more; its cookie is the other
		// request's answer's to set.
		next.ServeHTTP(w, r)
		return app.Session{}, false
	}
	if err != nil {
		if sessionAnswerFailed(ctx, w) {
			log.ErrorContext(ctx, rotateFailed, "error", err)
		}
		return app.Session{}, false
	}
	http.SetCookie(w, &rotated)
	// Our own cookie's value: it always parses.
	t, _ := auth.ParseToken(rotated.Value)
	sess, ok, err := sessions.Load(ctx, t)
	if err != nil {
		if sessionAnswerFailed(ctx, w) {
			log.ErrorContext(ctx, loadFailed, "error", err)
		}
		return app.Session{}, false
	}
	if !ok {
		next.ServeHTTP(w, r)
		return app.Session{}, false
	}
	return sess, true
}

// sessionMiddlewareCookie returns the name of the session cookie of
// sessions, and panics, as SessionMiddleware says, on a nil sessions, bad
// or log, the zero Sessions, or a BadCookies that NewBadCookies did not
// make.
func sessionMiddlewareCookie(sessions *app.Sessions, bad *BadCookies, log *slog.Logger) string {
	name := sessions.CookieName()
	if name == "" {
		panic("web.SessionMiddleware was given Sessions that app.NewSessions did not make, which is a bug in Pisati")
	}
	if !bad.made() {
		panic("web.SessionMiddleware was given no BadCookies that web.NewBadCookies made, which is a bug in Pisati")
	}
	if log == nil {
		panic("web.SessionMiddleware was given no logger, which is a bug in Pisati")
	}
	return name
}

// sessionAnswerFailed answers 500, and reports whether it did, for the
// caller to log: not when ctx, the request's, has ended, as there is no
// one to answer then, and nothing went wrong to log. It asks ctx, not the
// error: a statement cut off with its request fails with SQLite's own.
func sessionAnswerFailed(ctx context.Context, w http.ResponseWriter) bool {
	if ctx.Err() != nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	return true
}

// sessionNoteAgent compares now, the browser and system of a request, with
// those sess signed in with: it forgets a change when they are the same
// again, and logs one the first time they differ.
func sessionNoteAgent(ctx context.Context, log *slog.Logger, changes *agentChanges, sess app.Session, now auth.Agent) {
	switch {
	case now == sess.Agent():
		changes.back(sess.PublicID())
	case changes.changed(sess.PublicID(), now):
		signedIn := sess.Agent()
		log.WarnContext(ctx, agentChanged, "account", sess.Account().PublicID.String(),
			"session", sess.PublicID().String(), "signed_in_browser", signedIn.Browser.String(),
			"signed_in_system", signedIn.System.String(), "browser", now.Browser.String(), "system",
			now.System.String())
	}
}

// SessionFrom returns the session SessionMiddleware loaded for the request
// whose context is ctx, or false when it has none: it had no session
// cookie, or one that named no live session.
func SessionFrom(ctx context.Context) (app.Session, bool) {
	sess, ok := ctx.Value(sessionKey{}).(app.Session)
	return sess, ok
}
