// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// report makes an open report from host about the blog bw, with comment,
// naming the posts of ids, and returns its public ID.
func (p *pisati) report(bw blogWriter, host, comment string, ids ...account.PublicID) account.PublicID {
	p.t.Helper()
	id := newPublicID(p.t)
	p.exec(`INSERT INTO fed_reports (public_id, blog_id, host, comment, made_at)
		VALUES (?, (SELECT id FROM blogs WHERE public_id = ?), ?, ?, ?)`,
		id.String(), bw.blog.PublicID.String(), host, comment, p.clock().UnixMilli())
	for _, post := range ids {
		p.exec(`INSERT INTO fed_report_posts (report_id, post_id)
			SELECT r.id, p.id FROM fed_reports r, posts p WHERE r.public_id = ? AND p.public_id = ?`,
			id.String(), post.String())
	}
	return id
}

// TestReportPageShowsClaim: a report's page says what the server said as
// plain text under a heading that names the server, lists the posts it
// names with those an admin may not read said so, and offers the blog's
// hiding, its suspension, the server's block and the report's closing and
// opening again, each returning to the report.
func TestReportPageShowsClaim(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	wanda := p.writer("wanda", account.RoleUser)
	seen := p.publish(wanda, "seen", app.Edit{Date: post.NoDate{}, Title: "Seen post", Text: "Open to all."})
	draft := p.newPost(wanda, app.Edit{Date: post.NoDate{}, Title: "Draft title", Text: "Not yet.", Lang: "en"}, app.HowSave)

	_, doc := p.page("/admin/reports", http.StatusOK, olive)
	if !strings.Contains(text(doc), "There are no open reports.") {
		t.Errorf("an empty list does not say so:\n%s", text(doc))
	}

	const claim = `<script>alert(1)</script> & "more"`
	id := p.report(wanda, "social.example", claim, seen, draft)
	path := "/admin/reports/" + id.String()
	_, doc = p.page("/admin/reports", http.StatusOK, olive)
	if len(byAttr(doc, "a", "href", path)) != 1 {
		t.Errorf("the list does not link to the report:\n%s", text(doc))
	}

	w, doc := p.page(path, http.StatusOK, olive)
	wantCache(t, w, noStore, "a report")
	if body := w.Body.String(); strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("the comment is not escaped plain text:\n%s", body)
	}
	for _, want := range []string{
		"social.example says:", claim, "Posts it names:", "Seen post", "a post you can't read",
		"Hide the blog", "Suspend the blog", "Block social.example", "Close",
	} {
		if !strings.Contains(text(doc), want) {
			t.Errorf("the report's page does not say %q:\n%s", want, text(doc))
		}
	}
	if strings.Contains(text(doc), "Draft title") {
		t.Error("the page names a draft's title")
	}
	if len(byAttr(doc, "a", "href", "/admin/blogs/wanda/"+seen.String())) != 1 {
		t.Error("the page does not link to the post an admin may read")
	}
	if len(byAttr(doc, "a", "href", "/admin/blogs/wanda/"+draft.String())) != 0 {
		t.Error("the page links to a draft")
	}
	block := one(t, byAttr(doc, "form", "action", "/admin/federation/block"), "the block form")
	if m, _ := attr(block, "method"); m != "get" {
		t.Errorf("the block form's method is %q, want get, to the page that confirms it", m)
	}

	// Each change goes back to the report.
	w = p.adminPost("/admin/blogs/wanda/standing", path, url.Values{"standing": {"hidden"}, "report": {id.String()}}, olive)
	wantRedirect(t, w, path+"?done=standing", "hiding from the report")
	if st, _ := p.wandasStanding(olive); st != blog.StandingHidden {
		t.Errorf("the blog is %v, want hidden", st)
	}
	wantRedirect(t, p.adminPost(path+"/close", path, nil, olive), path+"?done=report-closed", "closing")
	_, doc = p.page(path, http.StatusOK, olive)
	if !strings.Contains(text(doc), "Open again") {
		t.Errorf("a closed report does not offer to open it again:\n%s", text(doc))
	}
	wantRedirect(t, p.adminPost(path+"/reopen", path, nil, olive), path+"?done=report-reopened", "opening again")
	if w := p.adminPost("/admin/blogs/wanda/standing", path, url.Values{"standing": {"normal"}, "report": {"x"}}, olive); w.Code != http.StatusBadRequest {
		t.Errorf("a report that is none of the IDs = %d, want 400", w.Code)
	}

	none := p.report(wanda, "quiet.example", "")
	_, doc = p.page("/admin/reports/"+none.String(), http.StatusOK, olive)
	if !strings.Contains(text(doc), "quiet.example gave no reason.") {
		t.Errorf("a report with no comment does not say so:\n%s", text(doc))
	}
	if w := p.do(request{target: "/admin/reports/" + newPublicID(t).String(), cookies: []*http.Cookie{olive}}); w.Code != http.StatusNotFound {
		t.Errorf("a report that is none = %d, want 404", w.Code)
	}
}
