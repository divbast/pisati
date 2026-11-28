// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/rand"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// chainBroken begins the operator's record of an account's security log
// that no longer holds what Pisati wrote. Every account here is made by
// Pisati alone, so none may have it.
const chainBroken = "security log no longer matches"

// createdLine is all pisati user create alice --role owner prints on
// stdout: one line, which gives alice's one-time link; and linkGiven is
// the link, wherever it is, whose token it holds.
var (
	createdLine = regexp.MustCompile(`^Created the account alice \(owner\)\. Give this link to its user\. ` +
		`It works once, until \d{1,2} [A-Z][a-z]+ \d{4}, \d{2}:\d{2} UTC: ` + regexp.QuoteMeta(baseURL) +
		`/link/[A-Za-z0-9_-]{43}\n\z`)
	linkGiven = regexp.MustCompile(regexp.QuoteMeta(baseURL) + `/link/([A-Za-z0-9_-]{43})`)
)

// TestCLIBesideServe serves on a volume, and runs pisati user create
// alice --role owner in a second container on that volume, as an operator
// runs a command beside the serve: it exits 0, and prints on stdout the
// one line that gives the link, and nothing else, while its records go to
// stderr, none of them holding the link's token. The serve that runs
// answers the link with the page that sets alice up, and pisati user
// list, in another container on the volume, lists alice as the owner.
// The serve's log holds neither the token nor a security log that no
// longer matches.
func TestCLIBesideServe(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	state := stateMount(t, e)

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, state), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}

	made, err := beside(ctx, t, e, image, state, "user", "create", "alice", "--role", "owner")
	if err != nil {
		checks.True("pisati user create runs in a second container", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati user create alice --role owner, beside the serve, exits 0", 0, made.Code)
	stdout, stderr := string(made.Stdout), string(made.Stderr)
	checks.True("its stdout is the one line that gives alice's link", createdLine.MatchString(stdout), harness.Clip(stdout))
	harness.Contains(t, "its stderr holds its record of the account made", "account made with pisati user create", stderr)
	m := linkGiven.FindStringSubmatch(stdout)
	if m == nil {
		checks.True("its stdout gives alice's link", false, harness.Clip(stdout))
		return
	}
	token := m[1]
	lacksSecret(checks, "its stderr holds no link's token", token, stderr)

	resp, err := s.Get(ctx, "/link/"+token, nil)
	if shown(t, checks, "the link, from the serve that runs", resp, err) {
		harness.Contains(t, "the link's page sets alice up", "Set up sign-in for alice", string(resp.Body))
	}

	listed, err := beside(ctx, t, e, image, state, "user", "list")
	if err != nil {
		checks.True("pisati user list runs in another container", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati user list, beside the serve, exits 0", 0, listed.Code)
	checks.True("pisati user list lists alice as the owner", lists(string(listed.Stdout), "alice", "owner"),
		harness.Clip(string(listed.Stdout)))

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	lacksSecret(checks, "serve's log holds no link's token", token, logs)
	harness.Lacks(t, "serve's log finds every security log as Pisati wrote it", chainBroken, logs)
}

// beside runs pisati with args in a container of its own, on state, the
// volume a serve uses, as an operator runs a command beside the serve:
// under the contract, with the base URL, and with no network, which no
// command but serve needs.
func beside(ctx context.Context, tb testing.TB, e harness.Engine, image string, state harness.Mount, args ...string,
) (harness.Result, error) {
	tb.Helper()
	return runToExit(ctx, tb, e, &harness.RunSpec{
		Image: image, Network: "none", Confine: harness.Contract(tmpfsSize), Env: pisatiEnv(),
		Mounts: []harness.Mount{state}, Entrypoint: slices.Concat([]string{binary}, args),
	})
}

// lists reports whether listing, what pisati user list printed, has a
// line for the account name with role.
func lists(listing, name, role string) bool {
	for line := range strings.Lines(listing) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == name && f[1] == role {
			return true
		}
	}
	return false
}

// TestEnrolAndSignIn makes the owner alice with pisati user create,
// beside the serve, and walks through the site as alice's browser does,
// over HTTP, from the link: the link's page; its button, which sends the
// browser to set up how alice signs in; the password, typed twice; the
// TOTP key, read from the page, and a code an authenticator app gives
// with it; the recovery codes, saved; and the finish, which sends the
// browser to sign in, since a link signs no one in. There the password
// and a code sign alice in, to the account's page; signing out clears
// the site's data in the browser, and the account's page then sends it
// to sign in; and the password and a new code sign alice in again. No
// security log ever stops matching.
func TestEnrolAndSignIn(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	link, err := cliCreate(ctx, t, s, "alice", "owner")
	if err != nil {
		checks.True("pisati user create makes alice beside the serve", false, err.Error())
		return
	}
	linkThenSignIn(ctx, t, checks, newVisitor(s), link, "alice")
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}

// account is what a flow here set up for one account: its username and
// password, its authenticator app and its recovery codes, as the site
// showed them.
type account struct {
	name, password string
	app            *authenticator
	recovery       []string
}

// newAccount returns the account name, with a new password of its own,
// long enough and holding nothing of the name or the site's.
func newAccount(name string) account {
	return account{name: name, password: "the acceptance suite's " + rand.Text()}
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
// as a browser sends them: the sign-in's username and password, the
// enrolment's new password and the same typed again, a code from an app
// or a recovery code, the box that says the recovery codes are saved, and
// the setup token.
const (
	usernameField    = "username"
	passwordField    = "password"
	newPasswordField = "password"
	againField       = "password-again"
	codeField        = "code"
	savedField       = "saved"
	tokenField       = "token"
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
	resp, err = v.post(ctx, "/enrol/password", url.Values{newPasswordField: {a.password}, againField: {a.password}})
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
