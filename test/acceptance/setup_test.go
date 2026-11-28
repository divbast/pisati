// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// TestSetupWithToken serves with a setup token, in a file mounted
// read-only, as an operator gives one, on a site with no owner: the setup
// page answers 200, and the token and a username make that account the
// owner, whose browser then sets up how it signs in, with a password and
// an authenticator app, and is signed in, to the account's page, since
// the setup token is no one-time link. Once the owner is set up, the
// setup page answers 404, as for a page that does not exist.
func TestSetupWithToken(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	token := newSetupToken(t)

	s, err := e.Serve(ctx, t, &harness.ServeSpec{
		Run: withSetupTokenOf(t, e, image, serving(image, stateMount(t, e)), token), AppPort: appPort,
	})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	if _, ok := setUpOwner(ctx, t, checks, newVisitor(s), token, "owen"); !ok {
		return
	}
	resp, err := s.Get(ctx, "/setup", nil)
	harness.Answers(t, "GET /setup, once the owner is set up, answers 404", http.StatusNotFound, resp, err)
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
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

// setupTokenSetting is how serve names the setting of the setup token's
// file.
const setupTokenSetting = "setup.token_file (" + setupTokenVar + ")"

// TestRefusesShortSetupToken starts serve with a setup token of 16 random
// bytes, in a file mounted as an operator gives one: serve must exit 1
// before it serves, saying on stderr that the token in the file the
// setting names is too short, and how to make one, without ever showing
// the token.
func TestRefusesShortSetupToken(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	short := make([]byte, 16)
	if _, err := rand.Read(short); err != nil {
		t.Fatal(err)
	}
	token := base64.StdEncoding.EncodeToString(short)
	spec := withSetupTokenOf(t, e, image, serving(image, stateMount(t, e)), token)
	spec.Network = "none"
	stderr := refuses(t, e, &spec, setupTokenSetting)
	harness.Contains(t, "serve's stderr says the token is too short, and how to make one",
		"pisati: the setup token in the file that "+setupTokenSetting+" names is too short. It must hold at "+
			"least 32 random bytes, written in base64. Make one with: openssl rand -base64 32", stderr)
	// Without its padding, the token is in any text that holds it.
	lacksSecret(harness.NewChecks(t), "serve's stderr does not show the token", strings.TrimRight(token, "="), stderr)
}
