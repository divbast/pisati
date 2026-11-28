// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/divbast/ci/harness"
)

// TestSecretsNeverLogged serves with a setup token and runs every flow
// here in the one container, so that the site is given, and gives, every
// kind of secret it has: the owner owen is made through the setup page
// and set up, as TestSetupWithToken does; alice is made with pisati user
// create, beside the serve, then set up from her link, signed in, out and
// in again, as TestEnrolAndSignIn does; and owen signs in once more, in a
// new browser, with a recovery code in place of the app's, and is asked to
// set up a new second step before anything else. The container's
// log, stdout and stderr, then holds none of the setup token, the link's
// token, either password, either TOTP key, any code an app gave, any
// recovery code, in any of the spellings the site takes, nor any value of
// the session's, the flow's or the device's cookie; and no security log
// has stopped matching.
func TestSecretsNeverLogged(t *testing.T) {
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
	setup, browser, again := newVisitor(s), newVisitor(s), newVisitor(s)
	owen, ok := setUpOwner(ctx, t, checks, setup, token, "owen")
	if !ok {
		return
	}
	link, err := cliCreate(ctx, t, s, "alice", "user")
	if err != nil {
		checks.True("pisati user create makes alice beside the serve", false, err.Error())
		return
	}
	alice, ok := linkThenSignIn(ctx, t, checks, browser, link, "alice")
	if !ok {
		return
	}
	if len(owen.recovery) == 0 {
		return
	}
	recovery := owen.recovery[0]
	if !passBothSteps(ctx, t, checks, again, owen, func(context.Context) (string, error) { return recovery, nil }) {
		return
	}
	resp, err := again.get(ctx, "/account")
	if !sentTo(t, checks, "the account's page, signed in with a recovery code,", resp, err, "/enrol") {
		return
	}
	resp, err = again.get(ctx, "/enrol")
	if shown(t, checks, "GET /enrol, signed in with a recovery code,", resp, err) {
		harness.Contains(t, "it asks for a new second step first", "Set up a new second step", string(resp.Body))
	}

	logs, err := s.C.Logs(ctx)
	if err != nil {
		checks.True("the container's log can be read", false, err.Error())
		return
	}
	secrets := []secret{
		{"the setup token", token},
		{"the link's token", strings.TrimPrefix(link, "/link/")},
	}
	for _, a := range []account{owen, alice} {
		secrets = append(secrets, accountSecrets(a)...)
	}
	for _, b := range []struct {
		what string
		v    *visitor
	}{{"owen's setup browser", setup}, {"alice's browser", browser}, {"owen's second browser", again}} {
		for _, name := range secretCookies {
			checks.True(b.what+" was given a cookie "+name, len(b.v.held[name]) > 0, "")
			for i, value := range b.v.held[name] {
				secrets = append(secrets, secret{fmt.Sprintf("value %d of %s's cookie %s", i+1, b.what, name), value})
			}
		}
	}
	for _, sec := range secrets {
		lacksSecret(checks, "serve's log never holds "+sec.what, sec.value, logs)
	}
	harness.Lacks(t, "serve's log finds every security log as Pisati wrote it", chainBroken, logs)
}

// secret is a value a flow here gave the site, or the site gave its
// browser, which the site's log must never hold, and what it is.
type secret struct{ what, value string }

// accountSecrets returns the secrets of a: its password, its TOTP key as
// the page showed it and in lower case, every code its app gave, and each
// recovery code as the page showed it, without its hyphens, and so in
// lower case too, as the site takes each of them.
func accountSecrets(a account) []secret {
	s := []secret{
		{a.name + "'s password", a.password},
		{a.name + "'s TOTP key", a.app.shown},
		{a.name + "'s TOTP key, in lower case", strings.ToLower(a.app.shown)},
	}
	for i, code := range a.app.given {
		s = append(s, secret{fmt.Sprintf("code %d of %s's app", i+1, a.name), code})
	}
	for i, code := range a.recovery {
		bare := strings.ReplaceAll(code, "-", "")
		what := fmt.Sprintf("recovery code %d of %s", i+1, a.name)
		s = append(s, secret{what, code}, secret{what + ", without hyphens", bare},
			secret{what + ", without hyphens, in lower case", strings.ToLower(bare)})
	}
	return s
}

// lacksSecret checks that text does not hold secret, as [harness.Lacks]
// does, but never shows the secret, nor any of the text around it, which
// may hold another: where text holds it, it names the line, and that
// line's msg, when the line is a JSON record, as Pisati's records are,
// whose msg is never anything but a fixed text. A secret of digits
// alone, a TOTP code, is looked for as a value of its own, between
// characters that are neither letters, digits nor a point, as in "code":
// "123456" or code=123456: six digits are often part of a longer value,
// such as the fraction of a record's time or duration, or a request's
// hexadecimal ID, which would otherwise match a code by chance. An empty
// secret or text shows nothing, and fails.
func lacksSecret(checks *harness.Checks, what, secret, text string) {
	var at int
	switch {
	case secret == "":
		checks.True(what, false, "there is nothing to look for")
		return
	case text == "":
		checks.True(what, false, "there is nothing to look through")
		return
	case strings.Trim(secret, "0123456789") == "":
		at = -1
		if loc := regexp.MustCompile(`(?:^|[^0-9A-Za-z.])` + secret + `(?:[^0-9A-Za-z.]|$)`).FindStringIndex(text); loc != nil {
			at = loc[0]
		}
	default:
		at = strings.Index(text, secret)
	}
	if at >= 0 {
		checks.True(what, false, where(text, secret, at))
		return
	}
	checks.True(what, true, fmt.Sprintf("not in %d bytes", len(text)))
}

// where says where in text byte at, where secret is, is, without showing
// any of text: its line, and the msg of that line, when the line is a
// JSON record and its msg is not where secret is.
func where(text, secret string, at int) string {
	start := strings.LastIndexByte(text[:at], '\n') + 1
	end := len(text)
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		end = at + i
	}
	said := "a line that is no JSON record"
	var rec struct {
		Msg string `json:"msg"`
	}
	switch {
	case json.Unmarshal([]byte(text[start:end]), &rec) != nil:
	case strings.Contains(rec.Msg, secret):
		said = "the msg of a record"
	default:
		said = fmt.Sprintf("the record %q", rec.Msg)
	}
	return fmt.Sprintf("it is on line %d of %d, %s", strings.Count(text[:at], "\n")+1, strings.Count(text, "\n")+1, said)
}
