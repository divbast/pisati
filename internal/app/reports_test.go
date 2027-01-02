// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/fedtest"
)

// openReports returns the open reports, as the admin by reads them.
func openReports(t *testing.T, w *inboxWorld, by app.ByAdmin) []app.ReportItem {
	t.Helper()
	page, err := w.reports.Page(t.Context(), by.Session, app.ReportOpen, 0)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	return page.Reports
}

// sampleFlag returns the activitypub package's sample Flag file, sent by
// a: its comment and its objects, which name ann's blog and post.
func sampleFlag(t *testing.T, w *inboxWorld, a *fedtest.Account, file string) activity {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(filepath.Join("..", "activitypub", "testdata")), file)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.NewReplacer(
		"https://blog.example/users/b1/posts/p1/1", w.object(t), "https://blog.example/users/b1", w.blogActor(),
	).Replace(string(data))
	var act activity
	if err := json.Unmarshal([]byte(text), &act); err != nil {
		t.Fatal(err)
	}
	// The sample's server sends from its own actor, which a's stands for.
	act["actor"], act["id"] = a.ID(), w.id(a)
	return act
}

// wantSampleStored sends the sample Flag file from host, and checks that
// it is stored as one open report of ann's blog, naming its post, with
// comment, and that nothing is sent back.
func wantSampleStored(t *testing.T, file, host, comment string) {
	t.Helper()
	w := newInboxWorld(t, host)
	ada := w.panelAdmin(t, "ada")
	from := w.verse.Account(host, "reporter")
	wantAnswer(t, file, w.send(t, from, sampleFlag(t, w, from, file)), app.InboxAccepted{})
	got := openReports(t, w, ada)
	if len(got) != 1 {
		t.Fatalf("%d open reports, want 1", len(got))
	}
	r := got[0]
	if r.Host != host || r.Blog.PublicID != w.ann.blog.PublicID || r.Blog.Name != w.ann.blog.Name || r.Comment != comment ||
		!r.Open || r.Made.IsZero() {
		t.Errorf("the report is %+v", r)
	}
	if len(r.Posts) != 1 || r.Posts[0] != (app.PostRef{ID: w.post, Title: "Hello", Readable: true}) {
		t.Errorf("the report's posts are %+v, want ann's post", r.Posts)
	}
	again, err := w.reports.Get(t.Context(), ada.Session, r.ID)
	if err != nil || again.ID != r.ID || again.Comment != comment {
		t.Errorf("Get = %+v, %v", again, err)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("the report queued %d activities, want none", n)
	}
}

// TestMastodonFlagStored: Mastodon's Flag is stored for the admins.
func TestMastodonFlagStored(t *testing.T) {
	t.Parallel()
	wantSampleStored(t, "mastodon/flag.json", "mastodon.example", "Report comment")
}

// TestGoToSocialFlagStored: GoToSocial's Flag is stored for the admins.
func TestGoToSocialFlagStored(t *testing.T) {
	t.Parallel()
	wantSampleStored(t, "gotosocial/flag.json", "gts.example", "Spam links in every post")
}

// TestReportSplitPerBlog: a report naming two blogs is stored once for
// each, with that blog's posts alone, and logged on one line.
func TestReportSplitPerBlog(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	ada := w.panelAdmin(t, "ada")
	bob := w.blogOf(t, "bob", "blog")
	bobsPost := w.published(t, bob, titled("Bob's", "Bob's post."))
	alice := w.verse.Account("social.example", "alice")
	report := w.act(alice, "Flag", []any{
		w.blogActor(), w.object(t), w.addrs.Object(bob.blog.PublicID, bobsPost, one(t)),
		// ann's post, named as bob's, is no post of bob's.
		w.addrs.Object(bob.blog.PublicID, w.post, one(t)),
	})
	wantAnswer(t, "the report", w.send(t, alice, report), app.InboxAccepted{})
	posts := map[account.PublicID][]account.PublicID{}
	for _, r := range openReports(t, w, ada) {
		for _, p := range r.Posts {
			posts[r.Blog.PublicID] = append(posts[r.Blog.PublicID], p.ID)
		}
		if _, ok := posts[r.Blog.PublicID]; !ok {
			posts[r.Blog.PublicID] = nil
		}
	}
	if len(posts) != 2 || len(posts[w.ann.blog.PublicID]) != 1 || posts[w.ann.blog.PublicID][0] != w.post ||
		len(posts[bob.blog.PublicID]) != 1 || posts[bob.blog.PublicID][0] != bobsPost {
		t.Errorf("the reports' posts by blog are %v", posts)
	}
	var lines int
	for line := range strings.Lines(w.logs.String()) {
		m := fedDoc(t, []byte(line))
		if fedMember(m, "msg") != "a server reported one or more blogs" {
			continue
		}
		lines++
		if blogs, ok := m["blogs"].([]any); !ok || len(blogs) != 2 {
			t.Errorf("the report's line names %v, want both blogs", m["blogs"])
		}
	}
	if lines != 1 {
		t.Errorf("%d lines for one report, want 1", lines)
	}
}

// TestReportLimits: a comment past the inbox's size is refused; one
// within it is stored as plain text cut at admin.MaxComment; a report
// keeps admin.MaxReportPosts of 500 posts; and past
// admin.MaxOpenReportsPerServer open reports, a server's report is
// dropped, with the count in the log.
func TestReportLimits(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	ada := w.panelAdmin(t, "ada")
	alice := w.verse.Account("social.example", "alice")

	// Written by hand, as encoding 10 MB through encoding/json under the
	// race detector takes seconds.
	huge := body(t, w.act(alice, "Flag", []any{w.blogActor()}))
	huge = append(huge[:len(huge)-1], `,"content":"`+strings.Repeat("a", 10<<20)+`"}`...)
	wantAnswer(t, "a 10 MB comment", w.receive(t, inboxRequest(t, "/inbox", huge, alice), huge), app.InboxMalformed{})

	objects := []any{w.blogActor()}
	for i := range admin.MaxReportPosts + 1 {
		// Drafts written straight to the database, as a report names any
		// post that is there.
		id := newPublicID(t)
		if _, err := w.s.DB().ExecContext(t.Context(), `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir,
			created_at, updated_at) VALUES (?, ?, 'post', 'draft', ?, 'en', 'auto', 1, 1)`, id.String(), int64(w.ann.blog.ID),
			"draft-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, w.addrs.Object(w.ann.blog.PublicID, id, one(t)))
	}
	for len(objects) < 500 {
		objects = append(objects, w.addrs.Object(w.ann.blog.PublicID, newPublicID(t), one(t)))
	}
	report := w.act(alice, "Flag", objects)
	report["content"] = "<p>Spam</p>\x00\u202e<script>x</script>" + strings.Repeat("é\n", 50<<10)
	wantAnswer(t, "the report", w.send(t, alice, report), app.InboxAccepted{})
	got := openReports(t, w, ada)
	if len(got) != 1 {
		t.Fatalf("%d open reports, want 1", len(got))
	}
	c := got[0].Comment
	if !strings.HasPrefix(c, "Spam é é") || utf8.RuneCountInString(c) != admin.MaxComment ||
		strings.ContainsAny(c, "<>\n\x00\u202e") || strings.ContainsFunc(c, unicode.IsControl) {
		t.Errorf("the comment is %q", c)
	}
	if n := len(got[0].Posts); n != admin.MaxReportPosts {
		t.Errorf("the report names %d posts, want %d", n, admin.MaxReportPosts)
	}

	storetestBulk(t, w, admin.MaxOpenReportsPerServer-1)
	before := w.count(t, `SELECT count(*) FROM fed_reports`)
	wantAnswer(t, "the 51st report", w.send(t, alice, w.act(alice, "Flag", []any{w.blogActor()})), app.InboxAccepted{})
	if n := w.count(t, `SELECT count(*) FROM fed_reports`); n != before {
		t.Errorf("%d reports after the 51st, want %d", n, before)
	}
	var dropped bool
	for line := range strings.Lines(w.logs.String()) {
		m := fedDoc(t, []byte(line))
		if fedMember(m, "msg") == "a report was dropped for some or all of its blogs: too many open reports from this server" {
			dropped = fedMember(m, "host") == "social.example" && m["open"] == float64(admin.MaxOpenReportsPerServer)
		}
	}
	if !dropped {
		t.Errorf("no record of the dropped report with its host and count:\n%s", w.logs.String())
	}
}

// storetestBulk stores n more open reports of ann's blog from
// social.example.
func storetestBulk(t *testing.T, w *inboxWorld, n int) {
	t.Helper()
	for range n {
		if _, err := w.s.DB().ExecContext(t.Context(), `INSERT INTO fed_reports (public_id, blog_id, host, made_at)
			VALUES (?, ?, 'social.example', 1)`, newPublicID(t).String(), int64(w.ann.blog.ID)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReportNamesUnreadablePost: a post an admin may not read, a draft
// or a post of a private blog, is named without its title.
func TestReportNamesUnreadablePost(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	ada := w.panelAdmin(t, "ada")
	draft := w.create(t, w.ann, titled("Secret", "Not yet."), app.HowSave)
	bob := w.blogOf(t, "bob", "blog")
	hidden := w.published(t, bob, titled("Private", "For bob alone."))
	w.settle(t, bob, func(f *app.SettingsForm) { f.Visibility = "private" })
	alice := w.verse.Account("social.example", "alice")
	report := w.act(alice, "Flag", []any{
		w.addrs.Object(w.ann.blog.PublicID, draft, one(t)), w.addrs.Object(bob.blog.PublicID, hidden, one(t)),
	})
	wantAnswer(t, "the report", w.send(t, alice, report), app.InboxAccepted{})
	got := openReports(t, w, ada)
	if len(got) != 2 {
		t.Fatalf("%d reports, want 2", len(got))
	}
	for _, r := range got {
		want := app.PostRef{ID: draft}
		if r.Blog.PublicID == bob.blog.PublicID {
			want = app.PostRef{ID: hidden}
		}
		if len(r.Posts) != 1 || r.Posts[0] != want {
			t.Errorf("the report of %s names %+v, want %+v", r.Blog.Name, r.Posts, want)
		}
	}
}

// reportOf sends a report of bw's blog from alice, and returns it as an
// admin reads it.
func reportOf(t *testing.T, w *inboxWorld, alice *fedtest.Account, by app.ByAdmin, bw blogWriter) app.ReportItem {
	t.Helper()
	wantAnswer(t, "the report", w.send(t, alice, w.act(alice, "Flag", []any{w.addrs.Actor(bw.blog.PublicID)})),
		app.InboxAccepted{})
	for _, r := range openReports(t, w, by) {
		if r.Blog.PublicID == bw.blog.PublicID {
			return r
		}
	}
	t.Fatal("the report is not stored")
	return app.ReportItem{}
}

// TestCloseReopen: closing and opening a report again each leave one
// entry in the history, by the admin or the command line; doing either
// to a report already so leaves none.
func TestCloseReopen(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	ada := w.panelAdmin(t, "ada")
	r := reportOf(t, w, w.verse.Account("social.example", "alice"), ada, w.ann)
	mark := count(t, w.s, `SELECT coalesce(max(id), 0) FROM admin_history`)
	steps := []struct {
		name   string
		close  bool
		by     app.Changer
		byKind string
		kind   string
	}{
		{"close", true, ada, "admin", "report-closed"},
		{"close again", true, ada, "", ""},
		{"reopen", false, ada, "admin", "report-reopened"},
		{"reopen again", false, ada, "", ""},
		{"close on the command line", true, app.ByOperator{}, "operator-cli", "report-closed"},
	}
	for _, s := range steps {
		do := w.reports.Reopen
		if s.close {
			do = w.reports.Close
		}
		if err := do(t.Context(), s.by, r.ID); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		got, err := w.reports.Get(t.Context(), ada.Session, r.ID)
		if err != nil || got.Open == s.close {
			t.Errorf("%s: the report is %+v, %v", s.name, got, err)
		}
		entries := standingEntries(t, w.blogWorld, mark)
		switch {
		case s.kind == "" && len(entries) != 0:
			t.Errorf("%s: entries %+v, want none", s.name, entries)
		case s.kind != "" && (len(entries) != 1 || entries[0].byKind != s.byKind || entries[0].kind != s.kind ||
			entries[0].targetKind != "report" || entries[0].targetName != "social.example"):
			t.Errorf("%s: entries %+v, want one %s by %s", s.name, entries, s.kind, s.byKind)
		}
		mark = count(t, w.s, `SELECT coalesce(max(id), 0) FROM admin_history`)
	}
	closed, err := w.reports.Page(t.Context(), ada.Session, app.ReportClosed, 0)
	if err != nil || len(closed.Reports) != 1 || closed.Reports[0].ID != r.ID {
		t.Errorf("the closed reports are %+v, %v", closed, err)
	}
}

// TestAdminCannotCloseOwnBlogsReport: an admin may not close a report
// about their own blog; nothing changes, and nothing is recorded.
func TestAdminCannotCloseOwnBlogsReport(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	adaW := w.writer(t, "ada", account.RoleAdmin)
	ada := app.ByAdmin{Session: w.sess(t, adaW)}
	r := reportOf(t, w, w.verse.Account("social.example", "alice"), ada, adaW)
	mark := count(t, w.s, `SELECT coalesce(max(id), 0) FROM admin_history`)
	if err := w.reports.Close(t.Context(), ada, r.ID); !isForbidden(err) {
		t.Errorf("Close of ada's own blog's report: %v, want a *ForbiddenError", err)
	}
	if got, err := w.reports.Get(t.Context(), ada.Session, r.ID); err != nil || !got.Open {
		t.Errorf("the report is %+v, %v; want it open", got, err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM admin_history WHERE id > ?`, mark); n != 0 {
		t.Errorf("%d entries, want none", n)
	}
}

// TestReportSweep: the sweep erases the reports closed
// admin.ClosedReportsKept or more ago, and keeps the rest.
func TestReportSweep(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	ada := w.panelAdmin(t, "ada")
	alice := w.verse.Account("social.example", "alice")
	old, recent, open := reportOf(t, w, alice, ada, w.ann), reportOf(t, w, alice, ada, w.blogOf(t, "bob", "blog")),
		reportOf(t, w, alice, ada, w.blogOf(t, "cat", "blog"))
	for _, id := range []account.PublicID{old.ID, recent.ID} {
		if err := w.reports.Close(t.Context(), ada, id); err != nil {
			t.Fatal(err)
		}
	}
	past := w.now().Add(-admin.ClosedReportsKept).UnixMilli()
	if _, err := w.s.DB().ExecContext(t.Context(), `UPDATE fed_reports SET closed_at = ? WHERE public_id = ?`, past,
		old.ID.String()); err != nil {
		t.Fatal(err)
	}
	if n, err := w.reports.Sweep(t.Context()); err != nil || n != 1 {
		t.Errorf("Sweep = %d, %v; want 1", n, err)
	}
	for id, want := range map[account.PublicID]bool{old.ID: false, recent.ID: true, open.ID: true} {
		if _, err := w.reports.Get(t.Context(), ada.Session, id); (err == nil) != want {
			t.Errorf("Get(%s) after the sweep: %v, want it kept: %t", id, err, want)
		}
	}
}

// TestReportGoesWithBlog: a blog's reports, and the posts they name, go
// when the blog is deleted.
func TestReportGoesWithBlog(t *testing.T) {
	t.Parallel()
	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	wantAnswer(t, "the report", w.send(t, alice, w.act(alice, "Flag", []any{w.object(t)})), app.InboxAccepted{})
	if n := w.count(t, `SELECT count(*) FROM fed_report_posts`); n != 1 {
		t.Fatalf("%d posts named, want 1", n)
	}
	// The statement Blogs.Delete deletes a blog by.
	if _, err := w.s.DB().ExecContext(t.Context(), `DELETE FROM blogs WHERE id = ?`, int64(w.ann.blog.ID)); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT (SELECT count(*) FROM fed_reports) + (SELECT count(*) FROM fed_report_posts)`); n != 0 {
		t.Errorf("%d rows of reports left, want none", n)
	}
}
