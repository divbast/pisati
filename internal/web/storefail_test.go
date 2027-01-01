// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// refuse is a trigger that refuses every write of kind, INSERT, UPDATE or
// DELETE, to table, as a database that cannot write would.
func refuse(kind, table string) string {
	return `CREATE TRIGGER refuse_` + strings.ToLower(kind) + `_` + table + ` BEFORE ` + kind + ` ON ` + table +
		` BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`
}

// hide renames table, so that every read of it fails, as a database that
// cannot read would.
func hide(table string) string {
	return `ALTER TABLE ` + table + ` RENAME TO ` + table + `_hidden`
}

// TestStoreFailuresAnswer500: a step whose database fails, as a table
// hidden or a write refused makes it, answers with the server error page
// and 500, logged, and never with the step's own page as though it had
// worked.
func TestStoreFailuresAnswer500(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		// ready readies p for the step, and returns the step, sent by a
		// browser ready for it.
		ready func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder
		// breaks is the statement that makes the step's database fail.
		breaks string
	}{
		{
			name: "the sign-in's password", breaks: hide("name_failures"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				p.password(p.account("alice", account.RoleUser), newPhrase)
				b := p.newBrowser(t, nil)
				return func() *httptest.ResponseRecorder { return b.post("/login", fields("alice", wrongPhrase, "")) }
			},
		},
		{
			name: "the second step's page", breaks: hide("flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b, _ := secondStep(t, p)
				return func() *httptest.ResponseRecorder { return b.get("/login/code") }
			},
		},
		{
			name: "the second step's code", breaks: hide("flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b, key := secondStep(t, p)
				return func() *httptest.ResponseRecorder {
					return b.post("/login/code", url.Values{"code": {codeAt(t, key, p.clock())}})
				}
			},
		},
		{
			name: "the second step's sign-in", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b, key := secondStep(t, p)
				return func() *httptest.ResponseRecorder {
					return b.post("/login/code", url.Values{"code": {codeAt(t, key, p.clock())}})
				}
			},
		},
		{
			name: "the account's page", breaks: hide("notices"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := p.newBrowser(t, p.signIn(p.account("alice", account.RoleUser), auth.MethodPasswordTOTP, firefoxOnMac))
				return func() *httptest.ResponseRecorder { return b.get("/account") }
			},
		},
		{
			name: "the sign-out", breaks: refuse("DELETE", "sessions"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := p.newBrowser(t, p.signIn(p.account("alice", account.RoleUser), auth.MethodPasswordTOTP, firefoxOnMac))
				return func() *httptest.ResponseRecorder { return b.post("/logout", url.Values{}) }
			},
		},
		{
			name: "the new password", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := enrolling(t, p)
				return func() *httptest.ResponseRecorder {
					return b.post("/enrol/password", passwordForm(newPhrase, newPhrase))
				}
			},
		},
		{
			name: "the app's page", breaks: hide("flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := withPassword(t, p)
				return func() *httptest.ResponseRecorder { return b.get("/enrol/totp") }
			},
		},
		{
			name: "the app's code", breaks: refuse("UPDATE", "flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := withPassword(t, p)
				key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
				return func() *httptest.ResponseRecorder {
					return b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}})
				}
			},
		},
		{
			name: "the codes page", breaks: hide("flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := withPassword(t, p)
				enrolTOTP(t, b)
				return func() *httptest.ResponseRecorder { return b.get("/enrol/recovery-codes") }
			},
		},
		{
			name: "the codes saved", breaks: refuse("INSERT", "recovery_codes"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				b := withPassword(t, p)
				enrolTOTP(t, b)
				return func() *httptest.ResponseRecorder {
					return b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}})
				}
			},
		},
		{
			name: "the provider account's finish", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				pia := p.account("pia", account.RoleUser)
				p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at)
					VALUES (?, 'https://id.example', 'pia', 1)`, pia.ID)
				b := p.newBrowser(t, p.signIn(pia, auth.MethodProvider, firefoxOnMac))
				key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
				return func() *httptest.ResponseRecorder {
					return b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}})
				}
			},
		},
		{
			name: "the app's proof", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				rae := p.account("rae", account.RoleUser)
				key := p.totp(rae)
				p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
				b := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
				wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol", "the password")
				return func() *httptest.ResponseRecorder {
					return b.post("/enrol/prove", url.Values{"code": {codeAt(t, key, p.clock())}})
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The provider at id.example, which a case links an account to.
			p := newPisati(t, options{linked: idExample(t)})
			send := tt.ready(t, p)
			p.exec(tt.breaks)
			w := send()
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; body:\n%s", w.Code, w.Body.String())
			}
			if h := heading(t, parse(t, w)); h != msg.ServerErrorTitle(msg.English) {
				t.Errorf("the page's heading is %q, want the server error's", h)
			}
			wantCache(t, w, noStore, tt.name)
			if !loggedError(p) {
				t.Error("the failure was not logged as an error")
			}
		})
	}
}

// TestEndedCheckFailureAnswers500: a session cookie that names no session
// whose check for an ended one fails is answered 500, logged, and goes no
// further.
func TestEndedCheckFailureAnswers500(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	tok, err := auth.NewToken([32]byte(randomBytes(t, 32)))
	if err != nil {
		t.Fatal(err)
	}
	p.exec(hide("ended_sessions"))
	w := p.do(request{target: "/", cookies: []*http.Cookie{requestCookie("__Host-sid", tok.Reveal())}})
	if w.Code != http.StatusInternalServerError || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("status %d, Cache-Control %q; want 500, no-store", w.Code, w.Header().Get("Cache-Control"))
	}
	if !loggedError(p) {
		t.Error("the failure was not logged as an error")
	}
}

// loggedError reports whether p's log holds a record at level ERROR.
func loggedError(p *pisati) bool {
	for _, rec := range p.records() {
		if rec["level"] == "ERROR" {
			return true
		}
	}
	return false
}

// randomBytes returns n random bytes.
func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// secondStep gives p alice, with a password and an app, and returns a
// browser at her sign-in's second step, and her app's key.
func secondStep(t *testing.T, p *pisati) (*browser, auth.TOTPKey) {
	t.Helper()
	alice := p.account("alice", account.RoleUser)
	p.password(alice, newPhrase)
	key := p.totp(alice)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, alice.ID)
	b := p.newBrowser(t, nil)
	wantRedirect(t, b.post("/login", fields("alice", newPhrase, "")), "/login/code", "the password")
	return b, key
}

// enrolling gives p nina, an account not yet set up, and returns a
// browser holding a session of hers that may only enrol.
func enrolling(t *testing.T, p *pisati) *browser {
	t.Helper()
	return p.newBrowser(t, p.signIn(p.account("nina", account.RoleUser), auth.MethodEnrolment, firefoxOnMac))
}

// withPassword is enrolling, once the browser has set nina's password.
func withPassword(t *testing.T, p *pisati) *browser {
	t.Helper()
	b := enrolling(t, p)
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	return b
}

// fullAlice gives p alice, with newPhrase and an app, set up, and returns
// her, the app's key and a browser signed in as her with both, stepped up
// now.
func fullAlice(t *testing.T, p *pisati) (account.Account, auth.TOTPKey, *browser) {
	t.Helper()
	alice := p.account("alice", account.RoleUser)
	p.password(alice, newPhrase)
	key := p.totp(alice)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, alice.ID)
	return alice, key, p.newBrowser(t, p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac))
}

// TestManageStoreFailuresAnswer500: the step-up's and the account page's
// steps answer a database that fails as every other step does: 500,
// with the server error page, logged.
func TestManageStoreFailuresAnswer500(t *testing.T) {
	t.Parallel()

	withCurrent := func(more ...string) url.Values { return current(newPhrase, more...) }
	for _, tt := range []struct {
		name   string
		ready  func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder
		breaks string
	}{
		{
			name: "the account's page, its codes", breaks: hide("recovery_codes"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder { return b.get("/account") }
			},
		},
		{
			name: "the step-up", breaks: refuse("UPDATE", "sessions"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, key, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder {
					return b.post("/account/confirm", confirmForm(newPhrase, codeAt(t, key, p.clock()), "/account"))
				}
			},
		},
		{
			name: "the password's change", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder {
					return b.post("/account/password", withCurrent("password", phrase, "password-again", phrase))
				}
			},
		},
		{
			name: "the password's removal", breaks: refuse("UPDATE", "users"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				a, _, b := fullAlice(t, p)
				p.passkey(a)
				return func() *httptest.ResponseRecorder { return b.post("/account/password/remove", withCurrent()) }
			},
		},
		{
			name: "the app's removal", breaks: refuse("UPDATE", "users"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				bob := p.account("bob", account.RoleUser)
				p.passkey(bob)
				key := p.totp(bob)
				b := p.newBrowser(t, p.signIn(bob, auth.MethodPasskey, firefoxOnMac))
				return func() *httptest.ResponseRecorder {
					v := url.Values{}
					v.Set("current-code", codeAt(t, key, p.clock()))
					return b.post("/account/totp/remove", v)
				}
			},
		},
		{
			name: "the app's set-up", breaks: refuse("INSERT", "flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder { return b.post("/account/totp", withCurrent()) }
			},
		},
		{
			name: "the new codes", breaks: refuse("INSERT", "flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder { return b.post("/account/recovery-codes", withCurrent()) }
			},
		},
		{
			name: "the new codes' page", breaks: hide("flows"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				wantRedirect(t, b.post("/account/recovery-codes", withCurrent()), "/account/recovery-codes", "new codes")
				return func() *httptest.ResponseRecorder { return b.get("/account/recovery-codes") }
			},
		},
		{
			name: "the new codes' save", breaks: refuse("INSERT", "recovery_codes"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				wantRedirect(t, b.post("/account/recovery-codes", withCurrent()), "/account/recovery-codes", "new codes")
				return func() *httptest.ResponseRecorder {
					return b.post("/account/recovery-codes/save", url.Values{"saved": {"yes"}})
				}
			},
		},
		{
			name: "a session's revoke", breaks: refuse("DELETE", "sessions"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				a, _, b := fullAlice(t, p)
				id := loadedID(t, p, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
				return func() *httptest.ResponseRecorder {
					return b.post("/account/sessions/"+id+"/revoke", url.Values{})
				}
			},
		},
		{
			name: "signing out everywhere else", breaks: refuse("INSERT", "security_events"),
			ready: func(t *testing.T, p *pisati) func() *httptest.ResponseRecorder {
				_, _, b := fullAlice(t, p)
				return func() *httptest.ResponseRecorder { return b.post("/account/sessions/revoke-others", url.Values{}) }
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := newPisati(t, options{})
			send := tt.ready(t, p)
			p.exec(tt.breaks)
			w := send()
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; body:\n%s", w.Code, w.Body.String())
			}
			if h := heading(t, parse(t, w)); h != msg.ServerErrorTitle(msg.English) {
				t.Errorf("the page's heading is %q, want the server error's", h)
			}
			wantCache(t, w, noStore, tt.name)
			if !loggedError(p) {
				t.Error("the failure was not logged as an error")
			}
		})
	}
}
