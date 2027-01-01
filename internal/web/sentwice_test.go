// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// beforeRead runs before once, as the handler first reads the body: after
// the site has loaded the request's session, before the form is read.
type beforeRead struct {
	r      io.Reader
	before func()
}

func (b *beforeRead) Read(p []byte) (int, error) {
	if b.before != nil {
		f := b.before
		b.before = nil
		f()
	}
	return b.r.Read(p)
}

// postAsTheOtherCommits posts form to target with cookies, as the second
// of a form sent twice at once: the session the request came with is
// given a new ID, as the first submit's commit gives it, once the site
// has loaded it for this request, and before this request's form is read.
func (p *pisati) postAsTheOtherCommits(target string, form url.Values, session *http.Cookie, m auth.Method,
	cookies ...*http.Cookie,
) *httptest.ResponseRecorder {
	p.t.Helper()
	tok, ok := auth.ParseToken(session.Value)
	if !ok {
		p.t.Fatal("the session cookie spells no token")
	}
	body := &beforeRead{r: strings.NewReader(form.Encode()), before: func() {
		sess, live, err := p.sessions.Load(p.t.Context(), tok)
		if err != nil || !live {
			p.t.Fatalf("the session loads %t, %v; want it live", live, err)
		}
		if _, err := p.sessions.Rotate(p.t.Context(), sess, m, app.StepUpNow); err != nil {
			p.t.Fatalf("Rotate: %v", err)
		}
	}}
	r := httptest.NewRequestWithContext(p.t.Context(), http.MethodPost, target, body)
	r.Host = host
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(session)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	return w
}

// TestStepUpSentTwiceAtOnce: of a step-up's form sent twice at once, the
// submit that commits second goes where the first went, and is not the
// confirm page saying the code is wrong.
func TestStepUpSentTwiceAtOnce(t *testing.T) {
	t.Parallel()
	p, clock, _, key, _, b := managed(t)
	clock.set(manageAt.Add(auth.StepUpWindow + time.Minute))
	session := b.cookies["__Host-sid"]
	w := p.postAsTheOtherCommits(confirmPage, confirmForm(phrase, p.code(key), "/account"), session,
		auth.MethodPasswordTOTP)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		t.Errorf("the second submit = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
}

// TestProveSentTwiceAtOnce: of an enrolment's proof sent twice at once,
// the submit that commits second goes to the account's page, as the
// first does, and is not the page saying the code is wrong.
func TestProveSentTwiceAtOnce(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	rae := p.account("rae", account.RoleUser)
	key := p.totp(rae)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
	b := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol", "the password")
	w := p.postAsTheOtherCommits("/enrol/prove", url.Values{"code": {p.code(key)}}, b.cookies["__Host-sid"],
		auth.MethodPasswordTOTP)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		t.Errorf("the second submit = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
}
