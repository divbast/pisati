// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// exportedEmail is the email of exportedDoc.
type exportedEmail struct {
	Address   string `json:"address"`
	Confirmed bool   `json:"confirmed"`
}

// exportedNewsletter is the newsletter of exportedBlog.
type exportedNewsletter struct {
	On          bool   `json:"on"`
	Format      string `json:"format"`
	Content     string `json:"content"`
	HoldMinutes int    `json:"hold_minutes"`
	ReplyTo     string `json:"reply_to"`
	Postal      string `json:"postal"`
}

// exportOf returns the export of bw as a zip, failing the test on an error.
func (w *ownerWorld) exportOf(t *testing.T, bw blogWriter) unzipped {
	t.Helper()
	e, err := w.accounts.Export(t.Context(), w.sess(t, bw))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	return unzip(t, e)
}

// csvOf returns the rows of the file name of u, failing the test unless
// it is there and is CSV.
func (u unzipped) csvOf(t *testing.T, name string) [][]string {
	t.Helper()
	b, ok := u.files[name]
	if !ok {
		t.Fatalf("the export holds no %s; it holds %v", name, u.names)
	}
	if bytes.HasPrefix(b, []byte("\xef\xbb\xbf")) {
		t.Errorf("%s starts with a byte order mark", name)
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatalf("%s is no CSV: %v\n%s", name, err, b)
	}
	return rows
}

// TestExportHoldsMail: the account's export holds what mail stores of
// it: its confirmed email address, or a waiting one as not confirmed;
// each blog's newsletter settings, with the reply-to address only when
// it is confirmed; and, for a blog with confirmed subscribers, the file
// subscribers.csv, in the owner's export's format, with a formula
// escaped and a member's username under member. It holds no history of
// the address, no token, and no waiting subscriber; and an account with
// no address has no email.
func TestExportHoldsMail(t *testing.T) {
	t.Parallel()
	w := newOwnerWorld(t)
	w.perAccount(t, "2")
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	carol := w.writer(t, "carol", account.RoleUser)
	w.mail.address(t, ana.acct.ID, "ana@example.org")
	w.mail.change(t, ana.acct.ID, "remove", "", "old-ana@example.org")
	w.mail.change(t, bob.acct.ID, "add", "bob@example.org", "")
	w.publicBlog(t, ana)
	w.mail.exec(t, `UPDATE blogs SET title = 'Ana writes' WHERE id = ?`, int64(ana.blog.ID))
	w.save(t, ana, app.NewsletterForm{On: true, Format: "text", Length: "excerpt", Hold: "30", Postal: "1 Example Road, Town"})
	w.mail.replyTo(t, int64(ana.blog.ID), "reply@example.org")
	notes, err := w.blogs.Make(t.Context(), w.sess(t, ana), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	w.mail.pendingReplyTo(t, int64(notes.ID), "pending@example.org")
	at := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	w.confirmedAt(t, ana, "=cmd@example.org", 0, at.UnixMilli())
	w.confirmedAt(t, ana, "", int64(bob.acct.ID), at.Add(time.Hour).UnixMilli())
	w.mail.subscriber(t, int64(ana.blog.ID), "waiting@example.org")
	w.mail.exec(t, `UPDATE address_changes SET report_token = randomblob(32), confirm_token = CASE WHEN confirmed_at IS NULL THEN randomblob(32) END`)

	u := w.exportOf(t, ana)
	if got := u.document(t).Email; got == nil || *got != (exportedEmail{Address: "ana@example.org", Confirmed: true}) {
		t.Errorf("email = %+v, want ana@example.org, confirmed", got)
	}
	if got := u.blogOfZip(t, "blogs/ana/blog.json").Newsletter; got != (exportedNewsletter{
		On: true, Format: "text", Content: "excerpt", HoldMinutes: 30, ReplyTo: "reply@example.org", Postal: "1 Example Road, Town",
	}) {
		t.Errorf("ana's newsletter = %+v", got)
	}
	if got := u.blogOfZip(t, "blogs/notes/blog.json").Newsletter; got != (exportedNewsletter{
		Format: "html", Content: "full", HoldMinutes: 10,
	}) {
		t.Errorf("notes' newsletter = %+v, want the defaults and no reply-to, whose address waits", got)
	}
	want := [][]string{
		{"address", "member", "confirmed"},
		{"", "bob", "2026-12-10T09:30:00Z"},
		{"'=cmd@example.org", "", "2026-12-10T08:30:00Z"},
	}
	if got := u.csvOf(t, "blogs/ana/subscribers.csv"); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("subscribers.csv holds\n%q\nwant\n%q", got, want)
	}
	if _, ok := u.files["blogs/notes/subscribers.csv"]; ok {
		t.Error("a blog with no confirmed subscriber has a subscribers.csv")
	}
	for _, marker := range []string{"old-ana@", "waiting@", "pending@", "bob@"} {
		if bytes.Contains(u.raw, []byte(marker)) {
			t.Errorf("the export holds %q", marker)
		}
	}

	bobs := w.exportOf(t, bob).document(t)
	if got := bobs.Email; got == nil || *got != (exportedEmail{Address: "bob@example.org"}) {
		t.Errorf("a waiting address: email = %+v, want bob@example.org, not confirmed", got)
	}
	if got, want := bobs.Subscriptions, []exportedSubscription{
		{Blog: "ana", Title: "Ana writes", Subscribed: at.Add(time.Hour)},
	}; !slices.Equal(got, want) {
		t.Errorf("bob's subscriptions = %+v, want %+v", got, want)
	}
	none := w.exportOf(t, carol)
	if got := none.document(t).Subscriptions; got == nil || len(got) != 0 {
		t.Errorf("carol's subscriptions = %#v, want an empty list", got)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(none.files["account.json"], &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["email"]; ok {
		t.Errorf("an account with no address has an email: %s", doc["email"])
	}
	if strings.Contains(string(none.files["blogs/carol/blog.json"]), "subscribers") {
		t.Error("carol's blog.json names subscribers")
	}
}
