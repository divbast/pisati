// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/rand"
	"net/url"
	"regexp"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// account is what a flow here set up for one account: its username and
// password, the password's random part, its authenticator app and its
// recovery codes, as the site showed them.
type account struct {
	name, password, random string
	app                    *authenticator
	recovery               []string
}

// passwordStem begins every password here, which is long enough with
// the random part after it, and holds nothing of a name or the site's.
const passwordStem = "the acceptance suite's "

// newAccount returns the account name, with a new password of its own:
// passwordStem and a random part of letters and digits alone, which any
// encoding of the password, as a form's, leaves as it is.
func newAccount(name string) account {
	random := rand.Text()
	return account{name: name, password: passwordStem + random, random: random}
}

// linkThenSignIn walks v, a new browser, through the one-time link at
// link, which sets up name, as TestEnrolAndSignIn says, and returns the
// account set up, and whether every step went as it should. A step that
// does not stops the walk, as each needs the one before.
func linkThenSignIn(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, link, name string,
) (account, bool) {
	tb.Helper()
	a := newAccount(name)
	resp, err := v.get(ctx, link)
	if !shown(tb, checks, "GET of the link", resp, err) {
		return a, false
	}
	harness.Contains(tb, "the link's page sets "+name+" up", "Set up sign-in for "+name, string(resp.Body))
	resp, err = v.post(ctx, link, url.Values{})
	if !sentTo(tb, checks, "the link's button", resp, err, "/enrol") {
		return a, false
	}
	done, ok := enrol(ctx, tb, checks, v, &a)
	if !ok || !sentTo(tb, checks, "the finish of a set-up a link began", done.resp, done.err, "/login") {
		return a, false
	}
	checks.True("the finish of a set-up a link began ends its session", !v.has(sessionCookie), "")
	if !signIn(ctx, tb, checks, v, a, a.app.now) {
		return a, false
	}

	resp, err = v.post(ctx, "/logout", url.Values{})
	if !sentTo(tb, checks, "signing out", resp, err, "/") {
		return a, false
	}
	harness.Equal(checks, "signing out clears the site's data in the browser", `"cache", "storage"`,
		resp.Header.Get("Clear-Site-Data"))
	checks.True("signing out ends the session", !v.has(sessionCookie), "")
	resp, err = v.get(ctx, "/account")
	sentTo(tb, checks, "the account's page, signed out,", resp, err, "/login?next=%2Faccount")

	return a, signIn(ctx, tb, checks, v, a, a.app.now)
}

// The names of the fields of the site's forms that these tests fill in,
// as a browser sends them: the username, the password, which is also the
// enrolment's first new-password field, the new password typed again, a
// code from an app or a recovery code, the box that says the recovery
// codes are saved, and the setup token.
const (
	usernameField = "username"
	passwordField = "password"
	againField    = "password-again"
	codeField     = "code"
	savedField    = "saved"
	tokenField    = "token"
)

// answer is a request's answer, or why there was none.
type answer struct {
	resp harness.Response
	err  error
}

// The pages a TOTP set-up shows the key and the recovery codes on, as
// templ writes them: the key's element, the list of the codes, and each
// code in it.
var (
	keyShown   = regexp.MustCompile(`(?s)<dl class="totp-key">.*?<code>([A-Z2-7]+)</code>`)
	codesShown = regexp.MustCompile(`(?s)<ul class="recovery-codes">(.*?)</ul>`)
	codeShown  = regexp.MustCompile(`<code>([^<]*)</code>`)
)

// recoveryCodes is how many recovery codes a set holds.
const recoveryCodes = 10

// enrol sets up a, at the enrolment page v's session is sent to, with a
// password and an authenticator app, as a person does, and keeps in a
// the app and the recovery codes the pages showed. It returns the answer
// to the finish, and whether every step before it went as it should.
func enrol(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, a *account) (answer, bool) {
	tb.Helper()
	resp, err := v.get(ctx, "/enrol")
	if !shown(tb, checks, "GET /enrol", resp, err) {
		return answer{}, false
	}
	harness.Contains(tb, "the enrolment page asks for the new password twice", `name="`+againField+`"`, string(resp.Body))
	resp, err = v.post(ctx, "/enrol/password", url.Values{passwordField: {a.password}, againField: {a.password}})
	if !sentTo(tb, checks, "the new password, typed twice", resp, err, "/enrol/totp") {
		return answer{}, false
	}

	resp, err = v.get(ctx, "/enrol/totp")
	if !shown(tb, checks, "GET /enrol/totp", resp, err) {
		return answer{}, false
	}
	m := keyShown.FindStringSubmatch(string(resp.Body))
	checks.True("the TOTP page shows its key", m != nil, harness.Clip(string(resp.Body)))
	if m == nil {
		return answer{}, false
	}
	if a.app, err = newAuthenticator(m[1]); err != nil {
		checks.True("the TOTP page's key is an authenticator app's", false, err.Error())
		return answer{}, false
	}
	code, err := a.app.previous(ctx)
	if err != nil {
		checks.True("the authenticator gives a code", false, err.Error())
		return answer{}, false
	}
	resp, err = v.post(ctx, "/enrol/totp", url.Values{codeField: {code}})
	if !sentTo(tb, checks, "the authenticator's code", resp, err, "/enrol/recovery-codes") {
		return answer{}, false
	}

	resp, err = v.get(ctx, "/enrol/recovery-codes")
	if !shown(tb, checks, "GET /enrol/recovery-codes", resp, err) {
		return answer{}, false
	}
	if list := codesShown.FindStringSubmatch(string(resp.Body)); list != nil {
		for _, c := range codeShown.FindAllStringSubmatch(list[1], -1) {
			a.recovery = append(a.recovery, c[1])
		}
	}
	harness.Equal(checks, "the recovery codes' page shows a set of codes", recoveryCodes, len(a.recovery))
	resp, err = v.post(ctx, "/enrol/recovery-codes", url.Values{savedField: {"yes"}})
	return answer{resp, err}, true
}

// signIn signs a in from the sign-in page, in v, with its password and
// the code second gives, as passBothSteps does, and checks that the
// account's page then shows. It reports whether it did.
func signIn(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, a account,
	second func(context.Context) (string, error),
) bool {
	tb.Helper()
	if !passBothSteps(ctx, tb, checks, v, a, second) {
		return false
	}
	resp, err := v.get(ctx, "/account")
	if !shown(tb, checks, "GET /account, signed in as "+a.name, resp, err) {
		return false
	}
	harness.Contains(tb, "the account's page is "+a.name+"'s sign-in and security page", "Sign-in and security",
		string(resp.Body))
	return true
}

// passBothSteps passes both steps of the sign-in page, in v, as a: its
// password, then the code second gives, once the password has been
// taken, and checks the second sends the browser to the account's page.
// It reports whether it did.
func passBothSteps(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, a account,
	second func(context.Context) (string, error),
) bool {
	tb.Helper()
	resp, err := v.get(ctx, "/login")
	if !shown(tb, checks, "GET /login", resp, err) {
		return false
	}
	resp, err = v.post(ctx, "/login", url.Values{usernameField: {a.name}, passwordField: {a.password}})
	if !sentTo(tb, checks, a.name+"'s password", resp, err, "/login/code") {
		return false
	}
	code, err := second(ctx)
	if err != nil {
		checks.True("the second step has a code to give", false, err.Error())
		return false
	}
	resp, err = v.post(ctx, "/login/code", url.Values{codeField: {code}})
	return sentTo(tb, checks, a.name+"'s code", resp, err, "/account")
}

// setUpOwner walks v, a new browser, through the setup page, with token,
// which makes name the owner, and through its enrolment, as
// TestSetupWithToken says, and returns the account set up, and whether
// every step went as it should. A step that does not stops the walk.
func setUpOwner(ctx context.Context, tb testing.TB, checks *harness.Checks, v *visitor, token, name string,
) (account, bool) {
	tb.Helper()
	a := newAccount(name)
	resp, err := v.get(ctx, "/setup")
	if !shown(tb, checks, "GET /setup, with a setup token and no owner,", resp, err) {
		return a, false
	}
	harness.Contains(tb, "the setup page asks for the setup token", "Set up this site", string(resp.Body))
	resp, err = v.post(ctx, "/setup", url.Values{tokenField: {token}, usernameField: {name}})
	if !sentTo(tb, checks, "the setup token and the owner's name", resp, err, "/enrol") {
		return a, false
	}
	done, ok := enrol(ctx, tb, checks, v, &a)
	if !ok || !sentTo(tb, checks, "the finish of the owner's set-up", done.resp, done.err, "/account") {
		return a, false
	}
	resp, err = v.get(ctx, "/account")
	return a, shown(tb, checks, "GET /account, once the owner is set up,", resp, err)
}
