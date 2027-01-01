// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// htmlType is the Content-Type of every page the site renders.
const htmlType = "text/html; charset=utf-8"

// unknown are paths the app port answers with its 404 page: a PHP app's
// script by its own name, /healthz, which only the health port serves,
// and a path nothing names, not even a blog's address in another form.
var unknown = []string{"/index.php", "/healthz", "/no/such/page"}

// TestServes checks the app port, from a client outside the container,
// through the published port, on a site given a setup token, which serves
// its pages while it has no owner: GET / answers 200 with the home page,
// and every path the site has no page for answers 404 with its 404 page,
// HTML like every other page, never an empty body or another listener's
// answer.
func TestServes(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: withSetupToken(t, e, image, serving(image, stateMount(t, e))), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("GET / from the host gets an answer", false, err.Error())
		return
	}

	resp, err := s.Get(ctx, "/", nil)
	harness.Answers(t, "GET / from the host answers 200", http.StatusOK, resp, err)
	if err == nil {
		isPage(checks, "GET / from the host", resp)
	}

	for _, path := range unknown {
		what := "GET " + path + " from the host"
		resp, err = s.Get(ctx, path, nil)
		harness.Answers(t, what+" answers 404", http.StatusNotFound, resp, err)
		if err == nil {
			isPage(checks, what, resp)
		}
	}

	// The token is given as an operator gives one, the container user's
	// alone, so serve takes it and warns of nothing.
	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	harness.Lacks(t, "serve's log warns of no setup token file", "setup token file", logs)
	harness.Lacks(t, "serve's log says nothing of the site not set up", "site not set up", logs)
}

// notSetUpTitle heads the page every page of a site not set up answers
// with.
const notSetUpTitle = "This site isn't set up yet"

// TestNotSetUp serves with the base URL alone, as the contract does: with
// no owner and no setup token, the site's pages answer 503 with the page
// that says it is not set up yet, which no cache keeps, and serve's log
// says how to set it up; every path the site has no page for still
// answers its 404 page. The owner pisati user create makes, run beside the
// serve, gets a link whose page is served all the same, so that it can set
// itself up.
func TestNotSetUp(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("GET / from the host gets an answer", false, err.Error())
		return
	}

	for _, path := range []string{"/", "/login"} {
		what := "GET " + path + " on a site not set up"
		resp, err := s.Get(ctx, path, nil)
		harness.Answers(t, what+" answers 503", http.StatusServiceUnavailable, resp, err)
		if err != nil {
			continue
		}
		isPage(checks, what, resp)
		harness.Contains(t, what+" says the site is not set up", notSetUpTitle, html.UnescapeString(string(resp.Body)))
		harness.Equal(checks, what+" is stored by no cache", "no-store", resp.Header.Get("Cache-Control"))
	}
	for _, path := range unknown {
		what := "GET " + path + " on a site not set up"
		resp, err := s.Get(ctx, path, nil)
		harness.Answers(t, what+" answers 404", http.StatusNotFound, resp, err)
		if err == nil {
			isPage(checks, what, resp)
		}
	}

	link, err := cliCreate(ctx, t, s, "olga", "owner")
	if err != nil {
		checks.True("pisati user create makes the owner beside the serve", false, err.Error())
		return
	}
	resp, err := s.Get(ctx, link, nil)
	harness.Answers(t, "the owner's one-time link answers 200 on a site not set up", http.StatusOK, resp, err)
	if err == nil {
		harness.Contains(t, "the owner's one-time link's page names it", "Set up sign-in for olga", string(resp.Body))
	}

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	harness.Contains(t, "serve's log says the site is not set up", `"msg":"site not set up"`, logs)
	harness.Contains(t, "serve's log names the setting and the command that set it up",
		"set setup.token_file (PISATI_SETUP_TOKEN_FILE), or run pisati user create <name> --role owner", logs)
}

// isPage checks that resp, the answer to what, is one of the site's HTML
// pages: its Content-Type, and a body that is an HTML document.
func isPage(checks *harness.Checks, what string, resp harness.Response) {
	harness.Equal(checks, what+" is HTML", htmlType, resp.Header.Get("Content-Type"))
	body := string(resp.Body)
	checks.True(what+" is an HTML document", strings.HasPrefix(strings.ToLower(body), "<!doctype html>"), harness.Clip(body))
}
