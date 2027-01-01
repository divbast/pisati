// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"net/http"
	"testing"

	"github.com/pisati-platform/ci/harness"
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
