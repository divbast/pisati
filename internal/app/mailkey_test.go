// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
)

// loadMailKeys returns the mail keys of s, made on the first load.
func loadMailKeys(t testing.TB, s *store.Store, k *crypto.Keyring) app.MailKeys {
	t.Helper()
	keys, err := app.LoadMailKeys(t.Context(), s, k, rand.Reader)
	if err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	return keys
}

// newMailKeys returns the mail keys of a database of their own.
func newMailKeys(t testing.TB) app.MailKeys {
	t.Helper()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	return loadMailKeys(t, s, k)
}

// mailAddress returns the address s spells.
func mailAddress(t *testing.T, s string) mailkit.Address {
	t.Helper()
	a, err := mailkit.ParseAddress(s)
	if err != nil {
		t.Fatalf("ParseAddress(%q): %v", s, err)
	}
	return a
}

// mailPublicID returns a public ID of its own.
func mailPublicID(t testing.TB) account.PublicID {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestSealedFieldsListMail: the mail key and every address mail keeps are
// sealed fields, each in its own column of its own row, in the list a
// rotation and a first start read.
func TestSealedFieldsListMail(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		got, want crypto.Field
	}{
		{app.MailKeyField(), crypto.Field{Table: "mail_key", IDColumn: "id", Column: "sealed"}},
		{app.AccountAddressField(), crypto.Field{Table: "account_addresses", IDColumn: "user_id", Column: "address"}},
		{app.NewAddressField(), crypto.Field{Table: "address_changes", IDColumn: "id", Column: "new_address"}},
		{app.OldAddressField(), crypto.Field{Table: "address_changes", IDColumn: "id", Column: "old_address"}},
		{app.SubscriberAddressField(), crypto.Field{Table: "subscribers", IDColumn: "id", Column: "address"}},
		{app.ReplyToField(), crypto.Field{Table: "blog_reply_to", IDColumn: "blog_id", Column: "address"}},
	} {
		if c.got != c.want {
			t.Errorf("field = %v, want %v", c.got, c.want)
		}
		if !slices.Contains(app.SealedFields(), c.want) {
			t.Errorf("SealedFields leaves out %v, so a rotation would not seal it again", c.want)
		}
	}
}

// TestLoadMailKeys: the mail key is made once, by the first of loads at
// once, sealed for its row, and found again by later loads.
func TestLoadMailKeys(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	a := mailAddress(t, "reader@example.org")
	keys := make([]app.MailKeys, 8)
	var loading sync.WaitGroup
	for i := range keys {
		loading.Go(func() {
			key, err := app.LoadMailKeys(ctx, s, k, rand.Reader)
			if err != nil {
				t.Errorf("LoadMailKeys %d: %v", i, err)
			}
			keys[i] = key
		})
	}
	loading.Wait()
	if n := countRows(t, s, `SELECT count(*) FROM mail_key`); n != 1 {
		t.Fatalf("%d keys after 8 loads at once, want 1", n)
	}
	want := keys[0].AddressLookup(a)
	for i, key := range keys {
		if !bytes.Equal(key.AddressLookup(a), want) {
			t.Errorf("load %d found another key", i)
		}
	}
	again, err := app.LoadMailKeys(ctx, s, k, failingRand{})
	if err != nil || !bytes.Equal(again.AddressLookup(a), want) {
		t.Errorf("LoadMailKeys again = %v; want the one key, drawing nothing", err)
	}
	var sealed []byte
	if err := s.DB().QueryRowContext(ctx, `SELECT sealed FROM mail_key WHERE id = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	raw, err := k.Open(sealed, app.MailKeyField().Assoc(1))
	if err != nil || len(raw) != 32 {
		t.Fatalf("the sealed key opens for its row to %d bytes (%v), want 32", len(raw), err)
	}
	wantNowhere(t, dir, "the mail key", raw)
	if _, err := k.Open(sealed, app.LogKeyField().Assoc(1)); err == nil {
		t.Error("the sealed key opens as the log's key: it is not bound to its row")
	}
	if got := fmt.Sprintf("%v %+v %#v %s", keys[0], keys[0], keys[0], keys[0]); bytes.Contains([]byte(got), raw) ||
		got != "[redacted] [redacted] [redacted] [redacted]" {
		t.Errorf("the keys print as %q, want [redacted]", got)
	}
	for name, f := range map[string]func() error{
		"store":   func() error { _, err := app.LoadMailKeys(ctx, nil, k, rand.Reader); return err },
		"keyring": func() error { _, err := app.LoadMailKeys(ctx, s, nil, rand.Reader); return err },
		"rand":    func() error { _, err := app.LoadMailKeys(ctx, s, k, nil); return err },
	} {
		if f() == nil {
			t.Errorf("LoadMailKeys without its %s returned no error", name)
		}
	}
	fresh, _ := newStore(t)
	fk, _ := newKeyring(t, fresh)
	if _, err := app.LoadMailKeys(ctx, fresh, fk, failingRand{}); err == nil {
		t.Error("LoadMailKeys made a key from a source that fails")
	}
	if n := countRows(t, fresh, `SELECT count(*) FROM mail_key`); n != 0 {
		t.Errorf("%d keys kept after a source that fails, want 0", n)
	}
	rotate(t, s, k)
	rotated, err := app.LoadMailKeys(ctx, s, k, failingRand{})
	if err != nil || !bytes.Equal(rotated.AddressLookup(a), want) {
		t.Errorf("LoadMailKeys after a rotation = %v; want the same key", err)
	}
}

// TestLookupIsKeyedAndStable: one address, however it is written, has one
// lookup under one key, and another under another key; each purpose has
// lookups of its own; and the zero MailKeys looks nothing up.
func TestLookupIsKeyedAndStable(t *testing.T) {
	t.Parallel()
	keys, other := newMailKeys(t), newMailKeys(t)
	a, same, b := mailAddress(t, "Reader@Example.org"), mailAddress(t, "reader@EXAMPLE.ORG"), mailAddress(t, "writer@example.org")
	got := keys.AddressLookup(a)
	if len(got) != 32 {
		t.Fatalf("a lookup of %d bytes, want 32", len(got))
	}
	if !bytes.Equal(keys.AddressLookup(same), got) {
		t.Error("one address written in other cases has two lookups")
	}
	if !bytes.Equal(keys.Lookup(app.LookupAddress, []byte(a.Fold())), got) {
		t.Error("AddressLookup is not the address purpose's lookup of the folded address")
	}
	if bytes.Equal(keys.AddressLookup(b), got) {
		t.Error("two addresses share a lookup")
	}
	if bytes.Equal(other.AddressLookup(a), got) {
		t.Error("another key gives the same lookup")
	}
	value := []byte("reader")
	seen := map[string]app.LookupPurpose{}
	for _, p := range []app.LookupPurpose{app.LookupAddress, app.LookupUser, app.LookupName} {
		l := keys.Lookup(p, value)
		if len(l) != 32 {
			t.Errorf("%v's lookup is %d bytes, want 32", p, len(l))
		}
		if q, ok := seen[string(l)]; ok {
			t.Errorf("%v and %v share a lookup of one value", p, q)
		}
		seen[string(l)] = p
	}
	if app.LookupAddress.String() != "address" || app.LookupUser.String() != "user" || app.LookupName.String() != "name" ||
		app.LookupPurpose(0).String() != "" {
		t.Error("the purposes are not spelt address, user and name")
	}
	if l := keys.Lookup(app.LookupPurpose(0), value); l != nil {
		t.Errorf("the zero purpose looks up %x, want nothing", l)
	}
	if l := (app.MailKeys{}).Lookup(app.LookupAddress, value); l != nil {
		t.Errorf("the zero MailKeys looks up %x, want nothing", l)
	}
	if l := keys.AddressLookup(mailkit.Address{}); l != nil {
		t.Errorf("the zero Address has the lookup %x, want none", l)
	}
	// The purpose and the value are kept apart: no value of one purpose
	// is a value of another moved across the separator.
	if bytes.Equal(keys.Lookup(app.LookupUser, []byte("x")), keys.Lookup(app.LookupName, []byte("x"))) {
		t.Error("two purposes share a lookup")
	}
}

// TestUnsubscribeTokenRoundTrip: a subscriber's token names it, checks
// for its nonce under its key, and for nothing else: not another nonce,
// another key, or a token with any byte changed.
func TestUnsubscribeTokenRoundTrip(t *testing.T) {
	t.Parallel()
	keys, other := newMailKeys(t), newMailKeys(t)
	id := mailPublicID(t)
	nonce := bytes.Repeat([]byte{7}, 16)
	token := keys.UnsubscribeToken(id, nonce)
	if len(token) != 64 {
		t.Errorf("a token of %d characters, want 64", len(token))
	}
	if token != keys.UnsubscribeToken(id, nonce) {
		t.Error("one subscriber has two tokens")
	}
	got, mac, ok := app.ParseUnsubscribe(token)
	if !ok || got != id || len(mac) != 32 {
		t.Fatalf("ParseUnsubscribe = %v, %d bytes, %t; want the subscriber and a MAC", got, len(mac), ok)
	}
	if !keys.ValidUnsubscribe(id, nonce, mac) {
		t.Error("the token does not check for its own subscriber")
	}
	for name, valid := range map[string]bool{
		"another nonce":      keys.ValidUnsubscribe(id, bytes.Repeat([]byte{8}, 16), mac),
		"another subscriber": keys.ValidUnsubscribe(mailPublicID(t), nonce, mac),
		"another key":        other.ValidUnsubscribe(id, nonce, mac),
		"the zero MailKeys":  app.MailKeys{}.ValidUnsubscribe(id, nonce, mac),
		"no MAC":             keys.ValidUnsubscribe(id, nonce, nil),
		"a short MAC":        keys.ValidUnsubscribe(id, nonce, mac[:31]),
	} {
		if valid {
			t.Errorf("the token checks with %s", name)
		}
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	for i := range raw {
		flipped := slices.Clone(raw)
		flipped[i] ^= 1
		bad := base64.RawURLEncoding.EncodeToString(flipped)
		if id, mac, ok := app.ParseUnsubscribe(bad); ok && keys.ValidUnsubscribe(id, nonce, mac) {
			t.Errorf("the token with byte %d flipped still checks", i)
		}
	}
	for _, bad := range []string{
		"", token[:63], token + "A", token[:63] + "=", token[:32] + "\n" + token[32:63],
		base64.RawURLEncoding.EncodeToString(make([]byte, 48)),
	} {
		if _, _, ok := app.ParseUnsubscribe(bad); ok {
			t.Errorf("ParseUnsubscribe(%q) accepted", bad)
		}
	}
	if tok := (app.MailKeys{}).UnsubscribeToken(id, nonce); tok != "" {
		t.Errorf("the zero MailKeys makes the token %q, want none", tok)
	}
	if tok := keys.UnsubscribeToken(account.PublicID{}, nonce); tok != "" {
		t.Errorf("the zero public ID has the token %q, want none", tok)
	}
}

// FuzzParseUnsubscribe: ParseUnsubscribe never panics; a token it accepts
// is the one spelling of what it found; and that checks only when it is
// the token UnsubscribeToken makes, under that key, for that nonce.
func FuzzParseUnsubscribe(f *testing.F) {
	keys := newMailKeys(f)
	id := mailPublicID(f)
	nonce := bytes.Repeat([]byte{7}, 16)
	f.Add(keys.UnsubscribeToken(id, nonce), nonce)
	f.Add(keys.UnsubscribeToken(id, nonce), []byte{})
	f.Add("", []byte{})
	f.Add(base64.RawURLEncoding.EncodeToString(make([]byte, 48)), nonce)
	f.Add("Zm9v\n", nonce)
	f.Fuzz(func(t *testing.T, token string, nonce []byte) {
		got, mac, ok := app.ParseUnsubscribe(token)
		if !ok {
			return
		}
		b := got.Bytes()
		if again := base64.RawURLEncoding.EncodeToString(append(b[:], mac...)); again != token {
			t.Fatalf("ParseUnsubscribe(%q) accepted what spells %q", token, again)
		}
		if valid, made := keys.ValidUnsubscribe(got, nonce, mac), keys.UnsubscribeToken(got, nonce) == token; valid != made {
			t.Fatalf("ValidUnsubscribe(%q, %x) = %t, but UnsubscribeToken made it: %t", token, nonce, valid, made)
		}
	})
}
