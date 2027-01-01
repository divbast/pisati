// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// ownerWorld is a subscription world with the owner's subscribers page.
type ownerWorld struct {
	*subWorld
	owner *app.Subscribers
}

// newOwnerWorld returns an owner world on a new store, mail on.
func newOwnerWorld(t *testing.T) *ownerWorld {
	t.Helper()
	w := &ownerWorld{subWorld: newSubWorld(t)}
	var err error
	if w.owner, err = app.NewSubscribers(app.SubscribersDeps{MailOn: true, Store: w.s, Keyring: w.keys}); err != nil {
		t.Fatalf("NewSubscribers: %v", err)
	}
	return w
}

// confirmedAt adds a subscriber to bw's blog confirmed at the Unix
// millisecond at: the address, or, for a member, the account user. It
// returns the subscriber's public ID and its nonce.
func (w *ownerWorld) confirmedAt(t *testing.T, bw blogWriter, address string, member int64, at int64) (account.PublicID, []byte) {
	t.Helper()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	blogID := int64(bw.blog.ID)
	var id int64
	if member != 0 {
		id = w.mail.id(t, `INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
			VALUES (?, ?, ?, ?, 1, ?) RETURNING id`, newPublicID(t).String(), blogID, member, nonce, at)
	} else {
		id = w.mail.subscriber(t, blogID, address)
		exec(t, w.s, `UPDATE subscribers SET confirmed_at = ?, expires_at = NULL, nonce = ? WHERE id = ?`, at, nonce, id)
	}
	var public string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM subscribers WHERE id = ?`, id).Scan(&public); err != nil {
		t.Fatal(err)
	}
	p, ok := account.ParsePublicID(public)
	if !ok {
		t.Fatalf("%q is no public ID", public)
	}
	return p, nonce
}

// list returns the page of bw's blog's subscribers before before, failing
// the test on an error.
func (w *ownerWorld) list(t *testing.T, bw blogWriter, before account.PublicID) app.SubscriberPage {
	t.Helper()
	p, err := w.owner.List(t.Context(), w.sess(t, bw), bw.blog.PublicID, before)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return p
}

// addressOf returns the address of the subscriber numbered n.
func addressOf(n int) string { return fmt.Sprintf("r%03d@example.org", n) }

// wantRows fails the test unless page holds the subscribers numbered from
// newest down to oldest, newest first, each confirmed at its number.
func wantRows(t *testing.T, what string, page app.SubscriberPage, newest, oldest int) {
	t.Helper()
	if got, want := len(page.Subscribers), newest-oldest+1; got != want {
		t.Fatalf("%s holds %d subscribers, want %d", what, got, want)
	}
	for i, s := range page.Subscribers {
		n := newest - i
		if s.Address != addressOf(n) || s.Member != "" || !s.Since.Equal(time.UnixMilli(int64(n))) {
			t.Fatalf("%s row %d = %+v, want %s confirmed at %d", what, i, s, addressOf(n), n)
		}
	}
}

// TestSubscribersListPages: the page shows the confirmed subscribers, 100
// a page, the newest confirmed first, each address opened from its seal
// and each member by username; the older and newer pages chain by the
// subscribers' public IDs; a waiting address is not shown; and a cursor
// of another blog shows the first page.
func TestSubscribersListPages(t *testing.T) {
	t.Parallel()
	w := newOwnerWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	ids := make(map[int]account.PublicID)
	for n := 1; n <= 250; n++ {
		ids[n], _ = w.confirmedAt(t, ana, addressOf(n), 0, int64(n))
	}
	w.confirmedAt(t, ana, "", int64(bob.ID), 251)
	w.mail.subscriber(t, int64(ana.blog.ID), "waiting@example.org")

	first := w.list(t, ana, account.PublicID{})
	if first.Count != 251 || first.Title != ana.blog.Settings.Title.String() {
		t.Errorf("the first page counts %d under %q, want 251 under the blog's title", first.Count, first.Title)
	}
	if len(first.Subscribers) != 100 {
		t.Fatalf("the first page holds %d subscribers, want 100", len(first.Subscribers))
	}
	if m := first.Subscribers[0]; m.Member != "bob" || m.Address != "" || !m.Since.Equal(time.UnixMilli(251)) {
		t.Errorf("the newest subscriber shows as %+v, want the member bob", m)
	}
	wantRows(t, "the first page", app.SubscriberPage{Subscribers: first.Subscribers[1:]}, 250, 152)
	if first.HasNewer || first.Older != ids[152] {
		t.Errorf("the first page links newer %t and older %v, want no newer and older before 152", first.HasNewer, first.Older)
	}

	second := w.list(t, ana, first.Older)
	wantRows(t, "the second page", second, 151, 52)
	if !second.HasNewer || second.Newer != (account.PublicID{}) || second.Older != ids[52] {
		t.Errorf("the second page links newer %t %v, older %v; want the first page and before 52", second.HasNewer,
			second.Newer, second.Older)
	}
	third := w.list(t, ana, second.Older)
	wantRows(t, "the third page", third, 51, 1)
	if !third.HasNewer || third.Newer != ids[152] || third.Older != (account.PublicID{}) {
		t.Errorf("the third page links newer %t %v, older %v; want before 152 and no older", third.HasNewer, third.Newer,
			third.Older)
	}

	other := w.writer(t, "cy", account.RoleUser)
	foreign, _ := w.confirmedAt(t, other, "foreign@example.org", 0, 7)
	if p := w.list(t, ana, foreign); len(p.Subscribers) != 100 || p.Subscribers[0].Member != "bob" || p.HasNewer {
		t.Error("a cursor of another blog did not show the first page")
	}
	if p := w.list(t, other, account.PublicID{}); p.Count != 1 || len(p.Subscribers) != 1 {
		t.Errorf("another blog's page shows %d of %d subscribers, want its one", len(p.Subscribers), p.Count)
	}
}

// TestSubscribersOwnerOnlyApp: another account's blog, and none, are
// *NotFoundError for every use; Remove deletes the subscriber of the blog
// alone; with mail off nothing is shown.
func TestSubscribersOwnerOnlyApp(t *testing.T) {
	t.Parallel()
	w := newOwnerWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	sub, _ := w.confirmedAt(t, ana, "reader@example.org", 0, 1)
	bobs, _ := w.confirmedAt(t, bob, "other@example.org", 0, 1)
	stranger := w.sess(t, bob)
	var nf *app.NotFoundError
	for _, id := range []account.PublicID{ana.blog.PublicID, newPublicID(t)} {
		if _, err := w.owner.List(t.Context(), stranger, id, account.PublicID{}); !errors.As(err, &nf) {
			t.Errorf("List of a blog not bob's = %v, want *NotFoundError", err)
		}
		if err := w.owner.Remove(t.Context(), stranger, id, sub); !errors.As(err, &nf) {
			t.Errorf("Remove on a blog not bob's = %v, want *NotFoundError", err)
		}
		if _, err := w.owner.Export(t.Context(), stranger, id, &bytes.Buffer{}); !errors.As(err, &nf) {
			t.Errorf("Export of a blog not bob's = %v, want *NotFoundError", err)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`); n != 2 {
		t.Fatalf("a stranger's Remove left %d subscribers, want 2", n)
	}
	// Bob's subscriber is no subscriber of Ana's blog.
	if err := w.owner.Remove(t.Context(), w.sess(t, ana), ana.blog.PublicID, bobs); err != nil {
		t.Fatalf("Remove of another blog's subscriber: %v", err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`); n != 2 {
		t.Fatalf("removing another blog's subscriber left %d subscribers, want 2", n)
	}
	if err := w.owner.Remove(t.Context(), w.sess(t, ana), ana.blog.PublicID, sub); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers WHERE blog_id = ?`, int64(ana.blog.ID)); n != 0 {
		t.Errorf("Remove left %d of ana's subscribers", n)
	}
	off, err := app.NewSubscribers(app.SubscribersDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewSubscribers with mail off: %v", err)
	}
	if _, err := off.List(t.Context(), w.sess(t, bob), bob.blog.PublicID, account.PublicID{}); !errors.As(err, &nf) {
		t.Errorf("List with mail off = %v, want *NotFoundError", err)
	}
	if err := off.Remove(t.Context(), w.sess(t, bob), bob.blog.PublicID, bobs); !errors.As(err, &nf) {
		t.Errorf("Remove with mail off = %v, want *NotFoundError", err)
	}
	if _, err := off.Export(t.Context(), w.sess(t, bob), bob.blog.PublicID, &bytes.Buffer{}); !errors.As(err, &nf) {
		t.Errorf("Export with mail off = %v, want *NotFoundError", err)
	}
}

// TestSubscribersExportCSV: the export is CSV with the header
// address,member,confirmed, each confirmed subscriber a row, newest
// first: an address under address, a member's username under member,
// and the time each was confirmed in RFC 3339, UTC; a cell that starts
// as a formula is escaped; a waiting address is left out. It returns the
// blog's name.
func TestSubscribersExportCSV(t *testing.T) {
	t.Parallel()
	w := newOwnerWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	at := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	w.confirmedAt(t, ana, "=cmd@example.org", 0, at.UnixMilli())
	w.confirmedAt(t, ana, "", int64(bob.ID), at.Add(time.Hour).UnixMilli())
	w.mail.subscriber(t, int64(ana.blog.ID), "waiting@example.org")
	var b bytes.Buffer
	name, err := w.owner.Export(t.Context(), w.sess(t, ana), ana.blog.PublicID, &b)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if name != ana.blog.Name {
		t.Errorf("Export named the blog %q, want %q", name, ana.blog.Name)
	}
	if bytes.HasPrefix(b.Bytes(), []byte("\xef\xbb\xbf")) {
		t.Error("the export starts with a byte order mark")
	}
	rows, err := csv.NewReader(bytes.NewReader(b.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("the export is no CSV: %v\n%s", err, b.String())
	}
	want := [][]string{
		{"address", "member", "confirmed"},
		{"", "bob", "2026-12-10T09:30:00Z"},
		{"'=cmd@example.org", "", "2026-12-10T08:30:00Z"},
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("the export holds\n%q\nwant\n%q", rows, want)
	}
	if strings.Contains(b.String(), "waiting@") {
		t.Error("the export holds a waiting address")
	}
}

// TestSubscribersExportMany: an export holds every confirmed subscriber,
// past the batches it reads them in. Sealing the addresses takes seconds.
func TestSubscribersExportMany(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newOwnerWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	for n := 1; n <= 1201; n++ {
		w.confirmedAt(t, ana, addressOf(n), 0, int64(n))
	}
	var b bytes.Buffer
	if _, err := w.owner.Export(t.Context(), w.sess(t, ana), ana.blog.PublicID, &b); err != nil {
		t.Fatalf("Export: %v", err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1202 || rows[1][0] != addressOf(1201) || rows[1201][0] != addressOf(1) {
		t.Errorf("the export holds %d rows, want the header and 1201 subscribers, newest first", len(rows))
	}
}
