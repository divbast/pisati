// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// attemptLine matches one series of the counter of sign-in attempts in
// the Prometheus text format, with its outcome and its count.
var attemptLine = regexp.MustCompile(`^pisati_sign_in_attempts_total\{(?:[^}]*,)?outcome="([a-z_]+)"[^}]*\} (\d+)$`)

// signInCounts returns the count of each outcome that p's counter of
// sign-in attempts holds, as /metrics serves it.
func signInCounts(t *testing.T, p *pisati) map[string]int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody)
	w := httptest.NewRecorder()
	p.tel.Metrics().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", w.Code)
	}
	counts := map[string]int{}
	for line := range strings.Lines(w.Body.String()) {
		m := attemptLine.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if m == nil {
			if strings.HasPrefix(line, "pisati_sign_in_attempts_total") {
				t.Fatalf("cannot read the series %q", line)
			}
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil {
			t.Fatal(err)
		}
		counts[m[1]] = n
	}
	return counts
}

func TestSignInCountsEachAnswer(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	alice, key := p.withCode("alice")
	want := map[string]int{}
	check := func(when string) {
		t.Helper()
		if got := signInCounts(t, p); !maps.Equal(got, want) {
			t.Errorf("after %s, the counts are %v, want %v", when, got, want)
		}
	}
	check("nothing")

	p.post("/login", fields("alice", "not the phrase", ""))
	want["wrong"]++
	check("a wrong password")

	flow := p.toCode("alice", "")
	check("a right password, which a second step follows")

	if w := p.submitCode(p.otherCode(), "", flow); w.Code != http.StatusOK {
		t.Fatalf("a wrong code = %d", w.Code)
	}
	want["wrong"]++
	check("a wrong code")

	p.submitCode("not a code", "", flow)
	check("a code of no form, which is no try")

	p.wantSignedIn(p.submitCode(p.code(key), "", flow), alice, "/account")
	want["signed_in"]++
	check("the right code")

	// The same submit again: the step is done already, which counts
	// nothing, as the sign-in it was done by counted.
	if w := p.submitCode(p.code(key), "", flow); w.Code != http.StatusSeeOther {
		t.Fatalf("the step done already = %d, want 303", w.Code)
	}
	check("a step done already")

	p.submitCode(p.code(key), "")
	want["start_over"]++
	check("a code with no step to give it to")

	// The last of a step's tries is a wrong code, as the others are, though
	// its answer is the page that says to start again. bob's, whose name
	// has failed nowhere yet, so that no try is held back.
	p.withCode("bob")
	flow = p.toCode("bob", "")
	for range app.SecondStepTries {
		p.submitCode(p.otherCode(), "", flow)
		want["wrong"]++
	}
	check("a step's tries used up")
	p.submitCode(p.otherCode(), "", flow)
	want["start_over"]++
	check("a code after the tries ran out")

	// A name no account has: its 5 free failures and one more, each
	// wrong, then one held back.
	for range 6 {
		p.post("/login", fields("zoe", "a guess at the phrase", ""))
		want["wrong"]++
	}
	check("six wrong passwords for zoe")
	if w := p.post("/login", fields("zoe", "a guess at the phrase", "")); w.Code != http.StatusTooManyRequests {
		t.Fatalf("the seventh = %d, want 429", w.Code)
	}
	want["throttled"]++
	check("a sign-in held back")
}

// TestStepUpCountsEachAnswer: a step-up's answers are counted as a
// sign-in's are: wrong, held back, and signed in.
func TestStepUpCountsEachAnswer(t *testing.T) {
	t.Parallel()

	p, clock, _, key, _, b := managed(t)
	clock.set(manageAt.Add(10 * time.Minute))
	for range 6 {
		b.post("/account/confirm", confirmForm(phrase+"!", "", "/account"))
	}
	b.post("/account/confirm", confirmForm(phrase, p.code(key), "/account"))
	if got, want := signInCounts(t, p), map[string]int{"wrong": 6, "throttled": 1}; !maps.Equal(got, want) {
		t.Errorf("after six wrong step-ups and one held back, the counts are %v, want %v", got, want)
	}
	clock.set(clock.now().Add(2 * time.Second))
	wantRedirect(t, b.post("/account/confirm", confirmForm(phrase, p.code(key), "/account")), "/account", "the step-up")
	if got := signInCounts(t, p)["signed_in"]; got != 1 {
		t.Errorf("%d step-ups counted as signed in, want 1", got)
	}
}

// TestProviderCountsSignInsOnly: a flow with the provider is counted as a
// sign-in's is when it was a sign-in, and a step-up done through it as any
// step-up is, signed in; a link, and a step-up refused, in which no one
// typed anything, are counted nowhere.
func TestProviderCountsSignInsOnly(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{oidc: true})
	cy, sid := p.linker("cy")
	p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, 'cy-at-provider', 1)`, cy.ID,
		p.fake.issuer)
	base := signInCounts(t, p)
	refused := func(target string, form url.Values, cookies ...*http.Cookie) {
		t.Helper()
		to, flow := p.startProvider(target, form, cookies...)
		callback := strings.Replace(p.fake.follow(t, to), "state=", "state=x", 1)
		if w := p.followAnswer(p.do(request{target: callback, cookies: append([]*http.Cookie{flow}, cookies...)}), cookies...); w.Code != http.StatusOK {
			t.Fatalf("a refused callback of %s = %d, want the page saying so", target, w.Code)
		}
	}
	refused("/account/oidc/link", linkForm(), sid)
	refused("/account/confirm/oidc", url.Values{}, sid)
	if got := signInCounts(t, p); !maps.Equal(got, base) {
		t.Errorf("after a link and a step-up refused, the counts are %v, want %v", got, base)
	}
	p.fake.set(map[string]any{"sub": "cy-at-provider", "amr": []string{"mfa"}, "auth_time": time.Now().Unix()})
	to, flow := p.startProvider("/account/confirm/oidc", url.Values{}, sid)
	if w := p.callback(to, flow, sid); w.Code != http.StatusSeeOther {
		t.Fatalf("the step-up through the provider = %d, want 303", w.Code)
	}
	base["signed_in"]++
	if got := signInCounts(t, p); !maps.Equal(got, base) {
		t.Errorf("after a step-up through the provider, the counts are %v, want %v, as any step-up's", got, base)
	}
	refused("/oidc/start", url.Values{})
	base["wrong"]++
	if got := signInCounts(t, p); !maps.Equal(got, base) {
		t.Errorf("after a sign-in refused, the counts are %v, want %v", got, base)
	}
}

// TestCodeBeforePasskeyCountsEachAnswer: the app's code that the
// enrolment asks for before a passkey, while password sign-in is off, is
// counted as a step-up's is: wrong, held back, and right, which counts as
// signed in.
func TestCodeBeforePasskeyCountsEachAnswer(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now, passwords: config.PasswordSignInOff})
	c := p.account("oti", account.RoleUser)
	key := p.totp(c)
	p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, c.ID)
	enrolling := p.signIn(c, auth.MethodEnrolment, firefoxOnMac)
	clock.set(clock.now().Add(time.Minute))
	for range 6 {
		p.post("/enrol/prove", url.Values{"code": {"000000"}}, enrolling)
	}
	p.post("/enrol/prove", url.Values{"code": {p.code(key)}}, enrolling)
	if got, want := signInCounts(t, p), map[string]int{"wrong": 6, "throttled": 1}; !maps.Equal(got, want) {
		t.Errorf("after six wrong codes and one held back, the counts are %v, want %v", got, want)
	}
	clock.set(clock.now().Add(2 * time.Second))
	if w := p.post("/enrol/prove", url.Values{"code": {p.code(key)}}, enrolling); w.Code != http.StatusSeeOther {
		t.Fatalf("the right code = %d, want 303", w.Code)
	}
	if got := signInCounts(t, p)["signed_in"]; got != 1 {
		t.Errorf("%d right codes counted as signed in, want 1", got)
	}
}

// TestCodeBeforePasskeySaysWhatFollows: the page that asks for the app's
// code before a passkey says that the passkey comes next, and not that the
// code finishes the set-up.
func TestCodeBeforePasskeySaysWhatFollows(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{passwords: config.PasswordSignInOff})
	oti := p.account("oti", account.RoleUser)
	p.totp(oti)
	p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, oti.ID)
	_, doc := p.page("/enrol", http.StatusOK, p.signIn(oti, auth.MethodEnrolment, firefoxOnMac))
	if got := text(doc); !strings.Contains(got, msg.ProveThenPasskeyIntro(l)) || strings.Contains(got, msg.ProveIntro(l)) {
		t.Errorf("the page says %q, want %q", got, msg.ProveThenPasskeyIntro(l))
	}
}

// TestCodeBeforePasskeyWaitSaysHowLong: the app's code that the enrolment
// asks for before a passkey, held back, gets the enrolment page again
// with 429, saying how long to wait, as the sign-in's code step does.
func TestCodeBeforePasskeyWaitSaysHowLong(t *testing.T) {
	t.Parallel()
	l := msg.English

	clock := newTestClock(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now, passwords: config.PasswordSignInOff})
	c := p.account("oti", account.RoleUser)
	key := p.totp(c)
	p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, c.ID)
	enrolling := p.signIn(c, auth.MethodEnrolment, firefoxOnMac)
	clock.set(clock.now().Add(time.Minute))
	for range 6 {
		p.post("/enrol/prove", url.Values{"code": {"000000"}}, enrolling)
	}
	w := p.post("/enrol/prove", url.Values{"code": {p.code(key)}}, enrolling)
	if want := msg.SignInTryLater(l, 2); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" ||
		!strings.Contains(text(parse(t, w)), want) {
		t.Errorf("the held-back code = %d, Retry-After %q; want 429, 2 and the page saying %q", w.Code,
			w.Header().Get("Retry-After"), want)
	}
}
