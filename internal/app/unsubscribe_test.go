// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/base64"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// newUnsubscribe returns the unsubscribe links of w's store, mail on.
func newUnsubscribe(t *testing.T, w *ownerWorld) *app.Unsubscribe {
	t.Helper()
	u, err := app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: w.s, Keys: w.mailKeys})
	if err != nil {
		t.Fatalf("NewUnsubscribe: %v", err)
	}
	return u
}

// madeUpToken returns a token of the right shape that no subscriber has.
func madeUpToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	id := newPublicID(t).Bytes()
	copy(b, id[:])
	return base64.RawURLEncoding.EncodeToString(b)
}

// TestUnsubscribeDo: a subscriber's link checks, as often as it is read,
// changing nothing; Do deletes that subscriber alone, an address or a
// member alike, of a suspended blog too, and the link then checks no
// more; a made-up token, one with another's MAC, one of a subscriber
// gone, and any token with mail off check false and delete nothing.
func TestUnsubscribeDo(t *testing.T) {
	t.Parallel()
	w := newOwnerWorld(t)
	u := newUnsubscribe(t, w)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	keep, keepNonce := w.confirmedAt(t, ana, "keep@example.org", 0, 1)
	reader, readerNonce := w.confirmedAt(t, ana, "reader@example.org", 0, 2)
	member, memberNonce := w.confirmedAt(t, ana, "", int64(bob.ID), 3)
	// Unsubscribe links keep working while the blog is suspended.
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE user_id = ?`, int64(ana.acct.ID))
	tokens := map[string]string{
		"an address": w.mailKeys.UnsubscribeToken(reader, readerNonce),
		"a member":   w.mailKeys.UnsubscribeToken(member, memberNonce),
	}
	_, keepMAC, _ := app.ParseUnsubscribe(w.mailKeys.UnsubscribeToken(keep, keepNonce))
	readerID := reader.Bytes()
	forged := base64.RawURLEncoding.EncodeToString(append(readerID[:], keepMAC...))

	off, err := app.NewUnsubscribe(app.UnsubscribeDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewUnsubscribe with mail off: %v", err)
	}
	for what, tok := range tokens {
		if ok, err := off.Check(t.Context(), tok); ok || err != nil {
			t.Errorf("with mail off, the link of %s checks: %t, %v", what, ok, err)
		}
		if err := off.Do(t.Context(), tok); err != nil {
			t.Errorf("with mail off, Do: %v", err)
		}
	}
	for _, tok := range []string{"", "short", madeUpToken(t), forged} {
		if ok, err := u.Check(t.Context(), tok); ok || err != nil {
			t.Errorf("Check(%q) = %t, %v; want false", tok, ok, err)
		}
		if err := u.Do(t.Context(), tok); err != nil {
			t.Errorf("Do(%q): %v", tok, err)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`); n != 3 {
		t.Fatalf("tokens that do not check deleted subscribers: %d left, want 3", n)
	}
	for what, tok := range tokens {
		for range 2 {
			if ok, err := u.Check(t.Context(), tok); !ok || err != nil {
				t.Fatalf("the link of %s does not check: %t, %v", what, ok, err)
			}
		}
		if err := u.Do(t.Context(), tok); err != nil {
			t.Fatalf("Do for %s: %v", what, err)
		}
		if ok, err := u.Check(t.Context(), tok); ok || err != nil {
			t.Errorf("the link of %s still checks once used: %t, %v", what, ok, err)
		}
		if err := u.Do(t.Context(), tok); err != nil {
			t.Errorf("a second Do for %s: %v", what, err)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers WHERE public_id = ?`, keep.String()); n != 1 {
		t.Error("unsubscribing deleted another subscriber")
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`); n != 1 {
		t.Errorf("%d subscribers left, want the one kept", n)
	}
}
