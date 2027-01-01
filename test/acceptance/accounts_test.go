// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"regexp"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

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
