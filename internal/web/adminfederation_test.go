// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// TestBlockConfirmCounts: a block asks first, saying how many followers
// of every blog it removes, those of the server's subdomains too; it
// blocks only on the form's word, and goes back to the report it came
// from; the lists show the server, and each form undoes it.
func TestBlockConfirmCounts(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	wanda := p.writer("wanda", account.RoleUser)
	p.addFollower(wanda, "amy", "social.example")
	p.addFollower(wanda, "bea", "social.example")
	p.addFollower(wanda, "cat", "deep.social.example")
	p.addFollower(wanda, "dan", "other.example")
	report := p.report(wanda, "social.example", "Spam.")

	target := "/admin/federation/block?" + url.Values{"domain": {"social.example"}, "report": {report.String()}}.Encode()
	_, doc := p.page(target, http.StatusOK, olive)
	if want := msg.AdminBlockConfirm(msg.English, "social.example", 3); !strings.Contains(text(doc), want) {
		t.Errorf("the confirm page does not say %q:\n%s", want, text(doc))
	}
	have := p.count(`SELECT count(*) FROM admin_history`)
	if got := p.count(`SELECT count(*) FROM followers`); got != 4 {
		t.Fatalf("%d followers after asking, want 4: asking blocks nothing", got)
	}
	if got := p.count(`SELECT count(*) FROM admin_history`); got != have {
		t.Errorf("%d history entries after asking, want none", got)
	}
	posted := padOf(t, doc, "/admin/federation/block")
	if posted.Get("domain") != "social.example" || posted.Get("report") != report.String() {
		t.Errorf("the confirm form holds %v, want the server and the report", posted)
	}

	wantRedirect(t, p.adminPost("/admin/federation/block", "/admin/federation/block", posted, olive),
		"/admin/reports/"+report.String()+"?done=blocked", "blocking from a report")
	if got := p.count(`SELECT count(*) FROM followers`); got != 1 {
		t.Errorf("%d followers after the block, want the one on another server", got)
	}
	if got := p.count(`SELECT count(*) FROM admin_history WHERE kind = 'server-blocked'`); got != 1 {
		t.Errorf("%d entries of a block, want 1", got)
	}
	_, doc = p.page("/admin/federation", http.StatusOK, olive)
	if !strings.Contains(text(doc), msg.AdminFedUnblock(msg.English, "social.example")) {
		t.Errorf("the federation page does not offer to lift the block:\n%s", text(doc))
	}
	wantRedirect(t, p.adminPost("/admin/federation/unblock", "/admin/federation", url.Values{"domain": {"social.example"}}, olive),
		"/admin/federation?done=unblocked", "lifting the block")
	wantRedirect(t, p.adminPost("/admin/federation/allow", "/admin/federation", url.Values{"domain": {"ok.example"}}, olive),
		"/admin/federation?done=allowed", "allowing a server")
	wantRedirect(t, p.adminPost("/admin/federation/disallow", "/admin/federation", url.Values{"domain": {"ok.example"}}, olive),
		"/admin/federation?done=disallowed", "stopping allowing it")

	for what, target := range map[string]string{
		"a domain that is none": "/admin/federation/block?domain=not+a+domain",
		"a report that is none": "/admin/federation/block?domain=social.example&report=nope",
	} {
		if w := p.do(request{target: target, cookies: []*http.Cookie{olive}}); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", what, w.Code)
		}
	}
	wantRedirect(t, p.do(request{target: "/admin/federation/block", cookies: []*http.Cookie{olive}}), "/admin/federation",
		"a block page with no server")
}
