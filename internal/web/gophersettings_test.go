// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// gopherOrigin is where the Gopher tests' sites serve Gopher.
var gopherOrigin = gophersite.Origin{Host: "gopher.example", Port: 7070, Contact: "me@example.org"}

// TestSaveGopherSwitch: a new blog's settings have the Gopher box ticked,
// labelled and described by its hint; a form sent without the box turns
// it off, one with it ticked turns it on again, and any value but a
// ticked box's is the site's 400 page.
func TestSaveGopherSwitch(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{gopher: gopherOrigin})
	uma := p.writer("uma", account.RoleUser)
	settings := blogPath(uma.blog.PublicID, "/settings")

	_, doc := p.page(settings, http.StatusOK, uma.cookie)
	box := field(t, doc, "gopher")
	if attrOr(box, "type") != "checkbox" || attrOr(box, "name") != "gopher" || !checked(t, doc, "gopher") {
		t.Error("a new blog's settings have no ticked gopher checkbox")
	}
	if got := text(one(t, labelsFor(doc, "gopher"), "the gopher box's label")); got != msg.GopherLabel(l) {
		t.Errorf("the gopher box is labelled %q, want %q", got, msg.GopherLabel(l))
	}
	if d := attrOr(box, "aria-describedby"); !strings.Contains(d, "gopher-hint") {
		t.Errorf("the gopher box is described by %q, want its hint", d)
	}
	page := text(doc)
	for _, want := range []string{msg.GopherHeading(l), msg.GopherHint(l)} {
		if !strings.Contains(page, want) {
			t.Errorf("the settings page does not say %q", want)
		}
	}

	form := with(settingsForm(), "visibility", "public")
	form.Del("gopher")
	if w := p.post(settings, form, uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST settings without the gopher box = %d, want 200", w.Code)
	}
	if _, doc = p.page(settings, http.StatusOK, uma.cookie); checked(t, doc, "gopher") {
		t.Error("the gopher box is ticked after a form sent without it")
	}
	if w := p.post(settings, with(form, "gopher", "on"), uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST settings with the gopher box = %d, want 200", w.Code)
	}
	if _, doc = p.page(settings, http.StatusOK, uma.cookie); !checked(t, doc, "gopher") {
		t.Error("the gopher box is not ticked after a form sent with it")
	}
	if w := p.post(settings, with(form, "gopher", "yes"), uma.cookie); w.Code != http.StatusBadRequest {
		t.Errorf("POST settings with gopher=yes = %d, want 400", w.Code)
	}
}

// TestSettingsPageGopher: the settings page gives the blog's gopher://
// address when Gopher is set up and the read rule lets it serve the
// blog, with the switch on or off; says Gopher is not set up, with no
// address, on a site without it; and says the blog is not available over
// Gopher for a password or private blog and on a members-only site.
func TestSettingsPageGopher(t *testing.T) {
	t.Parallel()
	l := msg.English
	const address = "gopher://gopher.example:7070/1/uma/"
	notSetUp, notServed := msg.GopherNotSetUp(l), msg.GopherNotServed(l)
	says := func(t *testing.T, p *pisati, uma blogWriter, want string, not ...string) {
		t.Helper()
		_, doc := p.page(blogPath(uma.blog.PublicID, "/settings"), http.StatusOK, uma.cookie)
		page := text(doc)
		if !strings.Contains(page, want) {
			t.Errorf("the settings page does not say %q", want)
		}
		for _, n := range not {
			if strings.Contains(page, n) {
				t.Errorf("the settings page says %q", n)
			}
		}
	}
	save := func(t *testing.T, p *pisati, uma blogWriter, visibility string, gopher bool) {
		t.Helper()
		form := with(settingsForm(), "visibility", visibility)
		if !gopher {
			form.Del("gopher")
		} else {
			form.Set("gopher", "on")
		}
		if w := p.post(blogPath(uma.blog.PublicID, "/settings"), form, uma.cookie); w.Code != http.StatusOK {
			t.Fatalf("POST settings = %d, want 200", w.Code)
		}
	}

	p := newPisati(t, options{gopher: gopherOrigin})
	uma := p.writer("uma", account.RoleUser)
	says(t, p, uma, msg.GopherAddress(l, address), notSetUp, notServed)
	save(t, p, uma, "public", false)
	says(t, p, uma, msg.GopherAddress(l, address), notSetUp, notServed)
	for _, v := range []string{"password", "private"} {
		save(t, p, uma, v, true)
		says(t, p, uma, notServed, address, notSetUp)
	}
	save(t, p, uma, "public", true)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	says(t, p, uma, notServed, address, notSetUp)

	off := newPisati(t, options{})
	tess := off.writer("tess", account.RoleUser)
	says(t, off, tess, notSetUp, "gopher://", notServed)
}
