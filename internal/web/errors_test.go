// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func TestWriteErrorExhaustive(t *testing.T) {
	t.Parallel()

	en := msg.English
	tests := []struct {
		name     string
		err      error
		target   string
		status   int
		heading  string
		body     string
		location string
		retry    string
		logged   bool
	}{
		{name: "NotFound", err: &app.NotFoundError{}, status: http.StatusNotFound, heading: msg.NotFoundTitle(en), body: msg.NotFoundBody(en)},
		{name: "Forbidden", err: &app.ForbiddenError{}, status: http.StatusForbidden, heading: msg.ForbiddenTitle(en), body: msg.ForbiddenBody(en)},
		{
			// The page asked for comes back after the sign-in, its path
			// alone, as a step-up's does.
			name: "Unauthenticated", err: &app.UnauthenticatedError{}, target: "/drafts?page=2",
			status: http.StatusSeeOther, location: "/login?next=%2Fdrafts",
		},
		{
			// A path the next rule refuses is not carried to the sign-in
			// page: the account's page is.
			name: "Unauthenticated from a path next refuses", err: &app.UnauthenticatedError{}, target: "//evil.example/x",
			status: http.StatusSeeOther, location: "/login?next=%2Faccount",
		},
		{
			// A path with a backslash, which a browser may read as a slash,
			// is not carried either.
			name: "Unauthenticated from a path with a backslash", err: &app.UnauthenticatedError{}, target: "/drafts%5Cx",
			status: http.StatusSeeOther, location: "/login?next=%2Faccount",
		},
		{
			name: "a type outside app that embeds a variant", err: outside{&app.NotFoundError{}},
			status: http.StatusInternalServerError, heading: msg.ServerErrorTitle(en), body: msg.ServerErrorBody(en), logged: true,
		},
		{
			name: "Invalid", err: &app.InvalidError{Field: "slug-field-name", Reason: app.Malformed},
			status: http.StatusBadRequest, heading: msg.InvalidTitle(en), body: msg.InvalidReason(en, app.Malformed),
		},
		{
			name: "Invalid with no reason", err: &app.InvalidError{Field: "slug-field-name"},
			status: http.StatusBadRequest, heading: msg.InvalidTitle(en), body: msg.InvalidReason(en, 0),
		},
		{
			// CSS that can't be read names the line it stops at.
			name: "Invalid CSS with its line", err: &app.InvalidError{Field: app.FieldCSS, Reason: app.Malformed, Line: 3},
			status: http.StatusBadRequest, heading: msg.InvalidTitle(en), body: msg.CSSUnreadable(en, 3),
		},
		{name: "Conflict", err: &app.ConflictError{}, status: http.StatusConflict, heading: msg.ConflictTitle(en), body: msg.ConflictBody(en)},
		{
			name: "RateLimited", err: &app.RateLimitedError{RetryAfter: 1500 * time.Millisecond},
			status: http.StatusTooManyRequests, heading: msg.TooManyTitle(en), body: msg.TooManyBody(en), retry: "2",
		},
		{
			name: "a wrapped Error", err: fmt.Errorf("load the post: %w", &app.NotFoundError{}),
			status: http.StatusNotFound, heading: msg.NotFoundTitle(en), body: msg.NotFoundBody(en),
		},
		{
			name: "any other error", err: errors.New("database is locked at /var/lib/pisati/pisati.db"),
			status: http.StatusInternalServerError, heading: msg.ServerErrorTitle(en), body: msg.ServerErrorBody(en), logged: true,
		},
		{
			name: "a nil error", err: nil,
			status: http.StatusInternalServerError, heading: msg.ServerErrorTitle(en), body: msg.ServerErrorBody(en), logged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := newPisati(t, options{})
			target := tt.target
			if target == "" {
				target = "/somewhere"
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			p.site.WriteError(w, r, tt.err)

			if w.Code != tt.status {
				t.Fatalf("status %d, want %d", w.Code, tt.status)
			}
			if got := w.Header().Get("Location"); got != tt.location {
				t.Errorf("Location %q, want %q", got, tt.location)
			}
			if got := w.Header().Get("Retry-After"); got != tt.retry {
				t.Errorf("Retry-After %q, want %q", got, tt.retry)
			}
			if tt.heading != "" {
				doc := parse(t, w)
				if got := text(one(t, all(doc, "h1"), "headings")); got != tt.heading {
					t.Errorf("heading %q, want %q", got, tt.heading)
				}
				if got, want := text(one(t, all(doc, "title"), "titles")), msg.PageTitle(en, tt.heading, msg.SiteName(en)); got != want {
					t.Errorf("title %q, want %q", got, want)
				}
				if !strings.Contains(text(doc), tt.body) {
					t.Errorf("the page does not say %q", tt.body)
				}
				one(t, byAttr(one(t, all(doc, "main"), "mains"), "a", "href", "/"), "links home in main")
			}
			// The page tells the visitor what happened in the catalogue's
			// words alone: never what they sent, nor what failed inside.
			for _, leak := range []string{"slug-field-name", "database", "/var/lib"} {
				if strings.Contains(w.Body.String(), leak) {
					t.Errorf("the page shows %q", leak)
				}
			}
			recs := p.records()
			switch {
			case tt.logged && len(recs) != 1:
				t.Errorf("%d records, want the failure logged once: %v", len(recs), recs)
			case tt.logged && (recs[0]["level"] != "ERROR" || recs[0]["msg"] != "request answered with status 500, because Pisati could not complete it"):
				t.Errorf("logged %v, want request failed at ERROR", recs[0])
			case !tt.logged && len(recs) != 0:
				t.Errorf("logged %v, want nothing for an error the visitor can act on", recs)
			}
		})
	}
}

// TestRefusalsArePages: a request refused before any handler, as from
// another site, with a body past its route's limit, or past the sign-in
// limiter's budget for its client, is answered with the site's page for
// its status, in the catalogue's words, and not net/http's plain text;
// the limiter's refusal still says how long to wait.
func TestRefusalsArePages(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	tooMany := func() *httptest.ResponseRecorder {
		// A name of its own each time, so that no name's counter holds it
		// back before the client's budget runs out.
		for i := range 100 {
			w := p.post("/login", fields("nobody"+strconv.Itoa(i), "not the password", ""))
			if w.Code == http.StatusTooManyRequests {
				return w
			}
		}
		t.Fatal("100 sign-ins from one client were never refused")
		return nil
	}
	for _, tt := range []struct {
		name          string
		send          func() *httptest.ResponseRecorder
		status        int
		heading, body string
	}{
		{
			name: "from another site",
			send: func() *httptest.ResponseRecorder {
				return p.do(request{
					method: http.MethodPost, target: "/login", body: fields("nobody", "x", "").Encode(),
					header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"},
				})
			},
			status: http.StatusForbidden, heading: msg.ForbiddenTitle(en), body: msg.ForbiddenBody(en),
		},
		{
			name:   "past the body's limit",
			send:   func() *httptest.ResponseRecorder { return p.do(request{target: "/", body: "x", length: 1}) },
			status: http.StatusRequestEntityTooLarge, heading: msg.InvalidTitle(en), body: msg.InvalidReason(en, app.TooLong),
		},
		{
			name: "past the sign-in limiter", send: tooMany,
			status: http.StatusTooManyRequests, heading: msg.TooManyTitle(en), body: msg.TooManyBody(en),
		},
	} {
		w := tt.send()
		if w.Code != tt.status {
			t.Errorf("%s: %d, want %d", tt.name, w.Code, tt.status)
			continue
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: answered as %q, want the site's page", tt.name, ct)
			continue
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", tt.name, cc)
		}
		doc := parse(t, w)
		if got := text(one(t, all(doc, "h1"), "headings")); got != tt.heading {
			t.Errorf("%s: heading %q, want %q", tt.name, got, tt.heading)
		}
		if !strings.Contains(text(doc), tt.body) {
			t.Errorf("%s: the page does not say %q", tt.name, tt.body)
		}
		if retry := w.Header().Get("Retry-After"); tt.status == http.StatusTooManyRequests && retry == "" {
			t.Errorf("%s: no Retry-After", tt.name)
		}
	}
}

// TestRefusalUnknown: a refusal httpx names that the site does not know
// is a bug, answered as the server's fault, and logged once.
func TestRefusalUnknown(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	w := httptest.NewRecorder()
	p.site.Refuse(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), httpx.RefusedTooMany+1)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("an unknown refusal = %d, want 500", w.Code)
	}
	if recs := p.records(); len(recs) != 1 || recs[0]["level"] != "ERROR" {
		t.Errorf("logged %v, want the bug once, at ERROR", recs)
	}
}

// TestServerErrorQuietWhenTheClientIsGone: a page that cannot be read
// because its visitor left is no error of the server's, whatever the read
// fails with, and is logged nowhere.
func TestServerErrorQuietWhenTheClientIsGone(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequestWithContext(gone, http.MethodGet, "/", nil)
	p.site.WriteError(httptest.NewRecorder(), r, errors.New("sqlite3: interrupted"))
	if recs := p.records(); len(recs) != 0 {
		t.Errorf("logged for a request whose client had gone: %v", recs)
	}
}

// outside is an error of no package but this test's that embeds one of
// app's variants, and so is an app.Error of no variant WriteError knows.
type outside struct{ *app.NotFoundError }
