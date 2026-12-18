// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/web/msg"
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
	texts := byAttr(form, "input", "type", "text")
	if len(texts) != len(app.SiteKeys()) {
		t.Errorf("the settings form has %d fields, want one for each of the %d settings", len(texts), len(app.SiteKeys()))
	}
	for _, k := range app.SiteKeys() {
		if got := valueOf(t, doc, k.Name); got != values[k.Name] {
			t.Errorf("the field %s holds %q, want %q", k.Name, got, values[k.Name])
		}
		if want := msg.AdminSettingHint(msg.English, k.Values, k.Help); !strings.Contains(text(doc), want) {
			t.Errorf("the page does not say %q", want)
		}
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
		"/admin/settings?done=embed-same", "adding it again")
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
	if got := valueOf(t, doc, "signup-mode"); got != "bogus" {
		t.Errorf("signup-mode holds %q, want what was typed", got)
	}
	if got := valueOf(t, doc, "invites"); got != "everyone" {
		t.Errorf("invites holds %q, want what was typed", got)
	}
	want := "\u201cbogus\u201d is not a value of signup-mode."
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
