// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// settingsOf returns the settings of p as the use case reads them.
func (p *pisati) settingsOf() map[string]string {
	p.t.Helper()
	values, err := p.settings.Values(p.t.Context())
	if err != nil {
		p.t.Fatalf("Values: %v", err)
	}
	return values
}

// TestSettingsPageListsSiteKeys: the settings page has one field for each
// of the settings app.SiteKeys lists, holding its value now, and nothing
// that only the file or the environment sets; the embed hosts are
// listed, added to and removed from, a host that is none refused with
// what was typed kept.
func TestSettingsPageListsSiteKeys(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	w, doc := p.page("/admin/settings", http.StatusOK, olive)
	wantCache(t, w, noStore, "the settings page")

	values := p.settingsOf()
	form := one(t, byAttr(doc, "form", "action", "/admin/settings"), "the settings form")
	page := text(form)
	texts := len(byAttr(form, "input", "type", "text"))
	for _, k := range app.SiteKeys() {
		if got := settingValue(form, k.Name); got != values[k.Name] {
			t.Errorf("the field %s holds %q, want %q", k.Name, got, values[k.Name])
		}
		label := msg.AdminSettingLabel(msg.English, k.Name) + " " + k.Name
		if !strings.Contains(page, label) {
			t.Errorf("the form does not label %s as %q", k.Name, label)
		}
		choices := msg.AdminSettingChoices(msg.English, k.Name)
		if len(choices) == 0 {
			texts--
			if want := msg.AdminSettingTextHint(msg.English, k.Name); !strings.Contains(page, want) {
				t.Errorf("the form does not say %q", want)
			}
		}
		for _, c := range choices {
			radio := one(t, byAttr(form, "input", "id", k.Name+"-"+c.Value), "the radio button "+k.Name+"-"+c.Value)
			if attrOr(radio, "type") != "radio" || attrOr(radio, "name") != k.Name || attrOr(radio, "value") != c.Value {
				t.Errorf("%s-%s is not a radio button of %s sending %s", k.Name, c.Value, k.Name, c.Value)
			}
		}
		if k.Help != "" && !strings.Contains(page, k.Help) {
			t.Errorf("the form does not say %q", k.Help)
		}
	}
	if texts != 0 {
		t.Errorf("the settings form has %d text fields more than its settings typed as text", texts)
	}
	for _, fromFile := range []string{"site.mode", "smtp", "gopher", "server.base_url"} {
		if strings.Contains(text(doc), fromFile) {
			t.Errorf("the page shows %q, which the file or the environment sets", fromFile)
		}
	}

	added := "media.example.net"
	wantRedirect(t, p.adminPost("/admin/settings/embed-hosts/add", "/admin/settings", url.Values{"host": {added}}, olive),
		"/admin/settings?done=embed-added", "adding a host")
	_, doc = p.page("/admin/settings", http.StatusOK, olive)
	if !strings.Contains(text(doc), added) {
		t.Errorf("the list does not hold %s after it was added:\n%s", added, text(doc))
	}
	wantRedirect(t, p.adminPost("/admin/settings/embed-hosts/add", "/admin/settings", url.Values{"host": {added}}, olive),
		"/admin/settings?done=embed-held", "adding it again")
	bad := "https://nope.example/x"
	w = p.adminPost("/admin/settings/embed-hosts/add", "/admin/settings", url.Values{"host": {bad}}, olive)
	if w.Code != http.StatusOK {
		t.Fatalf("a host that is none = %d, want the page again", w.Code)
	}
	if got := valueOf(t, parse(t, w), "host"); got != bad {
		t.Errorf("the host field holds %q, want what was typed, %q", got, bad)
	}
	wantRedirect(t, p.adminPost("/admin/settings/embed-hosts/remove", "/admin/settings", url.Values{"host": {added}}, olive),
		"/admin/settings?done=embed-removed", "removing it")
	_, doc = p.page("/admin/settings", http.StatusOK, olive)
	if strings.Contains(text(doc), added) {
		t.Errorf("the list holds %s after it was removed", added)
	}
	wantRedirect(t, p.adminPost("/admin/settings/embed-hosts/remove", "/admin/settings", url.Values{"host": {added}}, olive),
		"/admin/settings?done=embed-not-held", "removing it again")
}

// settingValue returns the value the settings form in doc holds for the
// setting named name: its text field's, or its checked radio button's, ""
// for none.
func settingValue(doc *html.Node, name string) string {
	for _, in := range byAttr(doc, "input", "name", name) {
		if _, on := attr(in, "checked"); on || attrOr(in, "type") == "text" {
			return attrOr(in, "value")
		}
	}
	return ""
}

// TestSettingsRefusalsKeepValues: a value a setting does not take, and a
// rule the new settings break, come back as the page again, every value as
// typed and each refusal said; nothing is saved, not even the settings
// that were right.
func TestSettingsRefusalsKeepValues(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	before := p.settingsOf()

	w := p.adminPost("/admin/settings", "/admin/settings", url.Values{
		"signup-mode": {"bogus"}, "invites": {"everyone"},
	}, olive)
	if w.Code != http.StatusOK {
		t.Fatalf("a refused setting = %d, want the page again", w.Code)
	}
	doc := parse(t, w)
	if got := settingValue(doc, "signup-mode"); got != "" {
		t.Errorf("signup-mode has %q chosen, want none of its choices", got)
	}
	if got := settingValue(doc, "invites"); got != "everyone" {
		t.Errorf("invites holds %q, want what was typed", got)
	}
	want := "\u201cbogus\u201d is not one of the choices for Who can sign up."
	if !strings.Contains(text(doc), want) {
		t.Errorf("the page does not say %q:\n%s", want, text(doc))
	}
	if got := p.settingsOf(); got["invites"] != before["invites"] || got["signup-mode"] != before["signup-mode"] {
		t.Errorf("a refused form saved: invites %q, signup-mode %q", got["invites"], got["signup-mode"])
	}

	w = p.adminPost("/admin/settings", "/admin/settings", url.Values{"chorus": {"on"}}, olive)
	if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.AdminRuleChorusNeedsReader(msg.English)) {
		t.Errorf("chorus on with the reader off = %d, want the page again saying Chorus needs the reader:\n%s", w.Code, w.Body)
	}
	if p.settingsOf()["chorus"] != before["chorus"] {
		t.Error("a refused rule saved Chorus")
	}

	wantRedirect(t, p.adminPost("/admin/settings", "/admin/settings", url.Values{"invites": {"everyone"}}, olive),
		"/admin/settings?done=settings", "a good value")
	if p.settingsOf()["invites"] != "everyone" {
		t.Error("a good value was not saved")
	}
}
