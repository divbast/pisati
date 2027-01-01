// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

func TestAccountShowsTheEditorChoice(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	c := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	_, doc := p.page("/account", http.StatusOK, c)
	section := one(t, byAttr(doc, "section", "aria-labelledby", "writing-heading"), "the Writing section")
	form := one(t, byAttr(section, "form", "action", "/account/editor"), "the editor form")
	if method, _ := attr(form, "method"); method != "post" {
		t.Errorf("editor form method = %q, want post", method)
	}
	wantEditorChoice(t, form, "pad")
}

func TestSetEditorFromTheAccountPage(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now})
	c := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	clock.set(clock.now().Add(auth.StepUpWindow + time.Second))

	const saved = "/account?editor-saved"
	wantRedirect(t, p.post("/account/editor", url.Values{"editor": {"rich"}}, c), saved, "saving with an older session")
	_, doc := p.page(saved, http.StatusOK, c)
	wantEditorChoice(t, doc, "rich")
	notice := one(t, byAttr(doc, "p", "role", "status"), "the saved notice")
	if got := text(notice); got != "Your editor choice is saved." {
		t.Errorf("saved notice = %q, want the editor confirmation", got)
	}
}

func TestSetEditorRefusesOtherValues(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	c := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	for name, form := range map[string]url.Values{
		"missing":          {},
		"empty":            {"editor": {""}},
		"unknown":          {"editor": {"other"}},
		"ambiguous":        {"editor": {"rich", "pad"}},
		"unexpected field": {"editor": {"rich"}, "other": {"value"}},
	} {
		if w := p.post("/account/editor", form, c); w.Code != http.StatusBadRequest {
			t.Errorf("%s editor = %d, want 400", name, w.Code)
		}
	}
	_, doc := p.page("/account", http.StatusOK, c)
	wantEditorChoice(t, doc, "pad")
}

func wantEditorChoice(t *testing.T, doc *html.Node, selected string) {
	t.Helper()

	inputs := byAttr(doc, "input", "name", "editor")
	if len(inputs) != 2 {
		t.Fatalf("editor inputs = %d, want two", len(inputs))
	}
	for _, value := range []string{"pad", "rich"} {
		input := one(t, byAttr(doc, "input", "id", "editor-"+value), "the "+value+" radio")
		if got, _ := attr(input, "value"); got != value {
			t.Errorf("editor %s has value %q, want %q", value, got, value)
		}
		if typ, _ := attr(input, "type"); typ != "radio" {
			t.Errorf("editor %s has type %q, want radio", value, typ)
		}
		if _, checked := attr(input, "checked"); checked != (value == selected) {
			t.Errorf("editor %s checked = %t, want %s selected", value, checked, selected)
		}
	}
}
