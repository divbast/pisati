// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// messageForm is the messages page's form, to every account, with the
// subject and body.
func messageForm(subject, body string) url.Values {
	return url.Values{"to": {"every"}, "subject": {subject}, "body": {body}}
}

// TestMessagePreviewThenSend: a message is previewed first, as it will
// go, with the button that sends it, and nothing is stored by the
// preview; a field with something wrong comes back with what was typed;
// the send stores it once, and the page says it is queued; a message to
// one account that is none is refused.
func TestMessagePreviewThenSend(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{mail: true})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	p.giveAddress(p.account("uma", account.RoleUser), "uma@example.org")

	_, doc := p.page("/admin/messages", http.StatusOK, olive)
	if len(byAttr(doc, "form", "action", "/admin/messages/preview")) != 1 {
		t.Errorf("the page has no button that previews:\n%s", text(doc))
	}
	if strings.Contains(text(doc), msg.AdminSendToEvery(l)) {
		t.Error("the page offers to send before there is a preview")
	}

	w := p.adminPost("/admin/messages/preview", "/admin/messages", messageForm("Maintenance", "We stop at *noon*."), olive)
	if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.AdminSendToEvery(l)) {
		t.Fatalf("a preview = %d, want the page with %q:\n%s", w.Code, msg.AdminSendToEvery(l), w.Body)
	}
	if got := p.count(`SELECT count(*) FROM admin_messages`); got != 0 {
		t.Errorf("the preview stored %d messages", got)
	}

	w = p.adminPost("/admin/messages/send", "/admin/messages", messageForm("", "No subject."), olive)
	doc = parse(t, w)
	if w.Code != http.StatusOK || valueOf(t, doc, "body") != "No subject." {
		t.Errorf("a message with no subject = %d, want the page again with the body kept", w.Code)
	}
	w = p.adminPost("/admin/messages/send", "/admin/messages", url.Values{
		"to": {"one"}, "username": {"nova"}, "subject": {"Hello"}, "body": {"Hi."},
	}, olive)
	if !strings.Contains(text(parse(t, w)), msg.AdminMessageNoRecipient(l)) {
		t.Errorf("a message to an account that is none does not say so:\n%s", w.Body)
	}

	wantRedirect(t, p.adminPost("/admin/messages/send", "/admin/messages", messageForm("Maintenance", "We stop at *noon*."), olive),
		"/admin/messages?done=message", "sending")
	if got := p.count(`SELECT count(*) FROM admin_messages WHERE subject = 'Maintenance'`); got != 1 {
		t.Errorf("%d messages stored, want 1", got)
	}
	if got := p.count(`SELECT count(*) FROM admin_history WHERE kind = 'message-sent'`); got != 1 {
		t.Errorf("%d entries of a message, want 1", got)
	}
}

// TestStaleFormsKeepText: a message, and a site page, sent after 10
// minutes without confirming it is the admin come back with their text,
// and the line and link that say so; nothing is sent or saved.
func TestStaleFormsKeepText(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now, mail: true})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	p.giveAddress(p.account("uma", account.RoleUser), "uma@example.org")
	clock.set(clock.now().Add(auth.StepUpWindow + time.Second))

	for _, tc := range []struct {
		name, target, from, field string
		form                      url.Values
	}{
		{"a message", "/admin/messages/send", "/admin/messages", "body", messageForm("Subject", "My long words.")},
		{"a site page", "/admin/pages/about", "/admin/pages/about", "text", url.Values{"text": {"My long words."}, "version": {"0"}}},
	} {
		w := p.adminPost(tc.target, tc.from, tc.form, olive)
		if w.Code != http.StatusOK {
			t.Fatalf("%s sent late = %d, want the page again:\n%s", tc.name, w.Code, w.Body)
		}
		doc := parse(t, w)
		if !strings.Contains(text(doc), msg.AdminStaleForm(l)) {
			t.Errorf("%s: the page does not say %q", tc.name, msg.AdminStaleForm(l))
		}
		if got := valueOf(t, doc, tc.field); got != "My long words." {
			t.Errorf("%s: the text field holds %q, want the text kept", tc.name, got)
		}
		link := one(t, byAttr(doc, "a", "href", "/account/confirm?next="+url.QueryEscape(tc.from)),
			tc.name+"'s link to confirm")
		if target, _ := attr(link, "target"); target != "_blank" {
			t.Errorf("%s: the link's target is %q, want _blank", tc.name, target)
		}
		if rel, _ := attr(link, "rel"); rel != "noopener" {
			t.Errorf("%s: the link's rel is %q, want noopener", tc.name, rel)
		}
	}
	if got := p.count(`SELECT count(*) FROM admin_messages`); got != 0 {
		t.Errorf("%d messages stored late, want none", got)
	}
	if got := p.count(`SELECT count(*) FROM site_pages`); got != 0 {
		t.Errorf("%d pages saved late, want none", got)
	}
}
