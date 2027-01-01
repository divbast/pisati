// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// wantAtFault fails the test unless each field of doc whose id is in ids
// is marked as at fault, as WCAG 2.2's SC 3.3.1 asks: aria-invalid
// "true", and aria-describedby naming first the alert that says problem,
// which sits beside it: in the same element as the field, for one field,
// or, for an error about more than one, in the form that holds them, as
// the form's own. The page has that one alert, and no other.
func wantAtFault(t *testing.T, doc *html.Node, problem string, ids ...string) {
	t.Helper()
	alerts := byAttr(doc, "p", "role", "alert")
	if len(alerts) != 1 || text(alerts[0]) != problem {
		got := make([]string, 0, len(alerts))
		for _, a := range alerts {
			got = append(got, text(a))
		}
		t.Fatalf("the page's alerts are %q, want one, %q", got, problem)
	}
	alert := alerts[0]
	errorID, _ := attr(alert, "id")
	if errorID == "" {
		t.Fatalf("the alert %q has no id that a field could be described by", problem)
	}
	for _, id := range ids {
		field := one(t, fieldsWithID(doc, id), "the field "+id)
		if invalid, _ := attr(field, "aria-invalid"); invalid != "true" {
			t.Errorf("the field %s is aria-invalid %q, want true", id, invalid)
		}
		described, _ := attr(field, "aria-describedby")
		if first := strings.Fields(described); len(first) == 0 || first[0] != errorID {
			t.Errorf("the field %s is described by %q, want its error, %s, first", id, described, errorID)
		}
		beside := field.Parent
		if len(ids) > 1 {
			beside = formOf(field)
		}
		if alert.Parent != beside {
			t.Errorf("the alert %q is not beside the field %s", problem, id)
		}
	}
}

// wantNotAtFault fails the test unless no field of doc whose id is in ids
// is marked as at fault, nor described by an alert.
func wantNotAtFault(t *testing.T, doc *html.Node, ids ...string) {
	t.Helper()
	alertIDs := map[string]bool{}
	for _, a := range byAttr(doc, "p", "role", "alert") {
		if id, ok := attr(a, "id"); ok {
			alertIDs[id] = true
		}
	}
	for _, id := range ids {
		field := one(t, fieldsWithID(doc, id), "the field "+id)
		invalid, _ := attr(field, "aria-invalid")
		described, _ := attr(field, "aria-describedby")
		for d := range strings.FieldsSeq(described) {
			if alertIDs[d] {
				t.Errorf("the field %s is described by the alert %s", id, d)
			}
		}
		if invalid != "" {
			t.Errorf("the field %s is aria-invalid %q, want it unmarked", id, invalid)
		}
	}
}

// fieldsWithID returns the input elements of doc whose id is id.
func fieldsWithID(doc *html.Node, id string) []*html.Node {
	return append(byAttr(doc, "input", "id", id), byAttr(doc, "textarea", "id", id)...)
}

// formOf returns the form n is in, or nil.
func formOf(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "form" {
			return p
		}
	}
	return nil
}

// TestSignInErrorsAtTheirFields: a wrong username or password marks both
// fields, described by the one alert in their form; a code of no code's
// form, and a wrong one, mark the second step's code; a sign-in held back
// marks no field, as no field is wrong.
func TestSignInErrorsAtTheirFields(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, key := p.withCode("alice")
	wantAtFault(t, parse(t, p.post("/login", fields("alice", phrase+"!", ""))), "The username or password is wrong.",
		"username", "password")

	c := p.toCode("alice", "")
	wantAtFault(t, parse(t, p.submitCode("12345", "", c)), "Something you entered isn't in the right form.", "code")
	wantAtFault(t, parse(t, p.submitCode(codeAt(t, key, p.clock().Add(time.Hour)), "", c)),
		"That code is wrong. You have 4 more tries.", "code")

	for range 6 {
		p.post("/login", fields("alice", phrase+"!", ""))
	}
	held := parse(t, p.post("/login", fields("alice", phrase+"!", "")))
	if !strings.HasPrefix(alert(held), "Too many tries.") {
		t.Fatalf("the sign-in was not held back: alert %q", alert(held))
	}
	wantNotAtFault(t, held, "username", "password")
}

// TestStepUpErrorsAtTheirFields: a wrong password or code marks both of
// the confirm form's fields, described by the one alert in the form.
func TestStepUpErrorsAtTheirFields(t *testing.T) {
	t.Parallel()

	p, clock, _, key, _, b := managed(t)
	clock.set(manageAt.Add(10 * time.Minute))
	w := b.post("/account/confirm", confirmForm(phrase+"!", p.code(key), "/account"))
	wantAtFault(t, parse(t, w), "That password or code is wrong.", "confirm-password", "confirm-code")
}

// TestEnrolmentErrorsAtTheirFields: the enrolment's new password, refused
// as too short, marks its first field, and as typed differently, its
// second; the app's code, wrong or of no code's form, marks the code; the
// codes' page, finished unticked, marks its box.
func TestEnrolmentErrorsAtTheirFields(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	short := parse(t, b.post("/enrol/password", passwordForm("fourteen chars", "fourteen chars")))
	wantAtFault(t, short, "Use at least 15 characters.", "new-password")
	wantNotAtFault(t, short, "new-password-again")
	differ := parse(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase+"!")))
	wantAtFault(t, differ, "The two passwords are different.", "new-password-again")
	wantNotAtFault(t, differ, "new-password")

	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
	wantAtFault(t, parse(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock().Add(time.Hour))}})),
		"That code is wrong. Check that your phone's clock is right, and try the newest code.", "code")
	wantAtFault(t, parse(t, b.post("/enrol/totp", url.Values{"code": {"12345"}})),
		"Something you entered isn't in the right form.", "code")
	wantRedirect(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}}), "/enrol/recovery-codes",
		"the right code")
	wantAtFault(t, parse(t, b.post("/enrol/recovery-codes", url.Values{})),
		"Tick the box to say you've saved the codes.", "codes-saved")
}

// TestEnrolmentCurrentAndProofAtTheirFields: the app's page of an account
// set up before marks its current password when that is wrong, and not
// the code; the proof of an account's app marks its code, wrong or of no
// code's form.
func TestEnrolmentCurrentAndProofAtTheirFields(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	sam := p.account("sam", account.RoleUser)
	p.password(sam, newPhrase)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, sam.ID)
	b := p.newBrowser(t, p.signIn(sam, auth.MethodPassword, firefoxOnMac))
	key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
	wrong := parse(t, b.post("/enrol/totp", appForm(codeAt(t, key, p.clock()), wrongPhrase)))
	wantAtFault(t, wrong, "That password or code is wrong.", "current-password")
	wantNotAtFault(t, wrong, "code")

	rae := p.account("rae", account.RoleUser)
	raeKey := p.totp(rae)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
	r := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, r.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol", "the password")
	wantAtFault(t, parse(t, r.post("/enrol/prove", url.Values{"code": {"12345"}})),
		"Something you entered isn't in the right form.", "code")
	wantAtFault(t, parse(t, r.post("/enrol/prove", url.Values{"code": {codeAt(t, raeKey, p.clock().Add(time.Hour))}})),
		"That isn't right. Check it and try again.", "code")
}

// TestSecurityPageErrorsAtTheirFields: each form of the security page
// says what was wrong beside the field of its own: a wrong current
// password beside that form's current field, and a new password refused
// beside the new password's field at fault; no other form's field is
// marked.
func TestSecurityPageErrorsAtTheirFields(t *testing.T) {
	t.Parallel()

	_, _, _, _, _, b := managed(t)
	const wrong = "That password or code is wrong."
	newPassword := func(typed, first, again string) url.Values {
		return current(typed, string(app.FieldPassword), first, string(app.FieldPasswordAgain), again)
	}
	all := []string{
		"change-password-current", "new-password", "new-password-again", "remove-password-current",
		"set-up-totp-current", "remove-totp-current", "new-codes-current",
	}
	for _, tt := range []struct {
		target  string
		form    url.Values
		problem string
		at      string
	}{
		{"/account/password", newPassword(phrase+"!", newPhrase, newPhrase), wrong, "change-password-current"},
		{
			"/account/password", newPassword(phrase, newPhrase, newPhrase+"!"), "The two passwords are different.",
			"new-password-again",
		},
		{
			"/account/password", newPassword(phrase, "fourteen chars", "fourteen chars"), "Use at least 15 characters.",
			"new-password",
		},
		{"/account/totp", current(phrase + "!"), wrong, "set-up-totp-current"},
		{"/account/recovery-codes", current(phrase + "!"), wrong, "new-codes-current"},
	} {
		doc := parse(t, b.postFrom("/account", tt.target, tt.form))
		wantAtFault(t, doc, tt.problem, tt.at)
		var others []string
		for _, id := range all {
			if id != tt.at {
				others = append(others, id)
			}
		}
		wantNotAtFault(t, doc, others...)
	}
}

// TestRemoveFormsErrorsAtTheirFields: the forms that remove the password
// and the app, which an account with a passkey reaches, say a wrong
// current password or code beside that form's current field, and mark no
// other form's.
func TestRemoveFormsErrorsAtTheirFields(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	p.passkey(a)
	doc := parse(t, b.postFrom("/account", "/account/password/remove", current(phrase+"!")))
	wantAtFault(t, doc, "That password or code is wrong.", "remove-password-current")
	wantNotAtFault(t, doc, "change-password-current", "set-up-totp-current", "remove-totp-current", "new-codes-current")

	bob := p.account("bob", account.RoleUser)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, bob.ID)
	p.passkey(bob)
	p.totp(bob)
	bobs := p.newBrowser(t, p.signIn(bob, auth.MethodPasskey, firefoxOnMac))
	doc = parse(t, bobs.postFrom("/account", "/account/totp/remove", url.Values{
		string(app.FieldCurrentCode): {p.otherCode()},
	}))
	wantAtFault(t, doc, "That password or code is wrong.", "remove-totp-current")
	wantNotAtFault(t, doc, "set-up-totp-current")
}
