// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/mailkit"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// mailKeyRow is the row of mail_key that holds the key, which
// MailKeyField's seal names.
const mailKeyRow = 1

// The HKDF-SHA-256 infos the two keys of MailKeys are derived under from
// the one key the database keeps, and the label each unsubscribe MAC
// starts with.
const (
	lookupInfo       = "pisati lookup v1"
	unsubscribeInfo  = "pisati unsubscribe v1"
	unsubscribeLabel = "unsubscribe"
)

// unsubscribeTokenBytes is how long an unsubscribe token is before it is
// spelt: a subscriber's public ID and an HMAC-SHA-256.
const unsubscribeTokenBytes = 16 + sha256.Size

// mailKeysRedacted is how MailKeys print.
const mailKeysRedacted = "[redacted]"

// LookupPurpose is what a keyed hash looks up, which keeps the hashes of
// one purpose apart from every other's: an address and a username that
// are the same text have different lookups. The zero LookupPurpose is
// unspecified, and looks nothing up.
type LookupPurpose uint8

// The purposes.
const (
	// LookupAddress is an address, folded as mailkit.Address.Fold folds
	// it.
	LookupAddress LookupPurpose = iota + 1
	// LookupUser is an account, by its ID.
	LookupUser
	// LookupName is a username or a blog name as typed.
	LookupName
)

// String returns p as its keyed hashes are made under it, as in address;
// "" for the zero LookupPurpose and any value that is not one of the
// constants.
func (p LookupPurpose) String() string {
	switch p {
	case LookupAddress:
		return "address"
	case LookupUser:
		return "user"
	case LookupName:
		return "name"
	}
	return ""
}

// MailKeys are the keys mail is made under, both derived with HKDF-SHA-256
// from the one key the database keeps sealed: one for the keyed hash, an
// HMAC-SHA-256, by which an address, an account or a name is looked up
// and counted, so that the database never holds an address in a form
// anyone without the key can match; and one for the MAC of each
// subscriber's unsubscribe link, which is so made, not stored, and dies
// with the subscriber's row.
//
// fmt (every verb), slog and encoding/json show MailKeys as [redacted].
// The zero MailKeys is no keys: it looks nothing up, makes no token and
// checks none. MailKeys do not compare with ==.
type MailKeys struct {
	// Functions rather than the bytes, for the reason auth.Password
	// holds one.
	lookup, unsubscribe func() [sealedKeySize]byte
}

// LoadMailKeys returns the keys mail is made under, from the key kept in
// the database s, opened with k; or, when s has none yet, makes one of 32
// bytes from rnd, keeps it in s sealed with k for MailKeyField, and
// returns the keys of it. It reads, and makes, in one write transaction,
// so that two that run at once on a new database find one key. rnd must
// be safe for concurrent use, as crypto/rand's Reader is. It returns an
// error for a store Open did not return, a nil k or rnd, a source that
// fails, and a stored key that does not open, or is not one.
func LoadMailKeys(ctx context.Context, s *store.Store, k *crypto.Keyring, rnd io.Reader) (MailKeys, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.LoadMailKeys was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.LoadMailKeys was given no keyring, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.LoadMailKeys was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return MailKeys{}, err
	}
	var keys MailKeys
	err := s.InTx(ctx, func(q *storedb.Queries) error {
		b, err := mailKey().loadIn(ctx, q, k, rnd)
		defer clear(b[:])
		if err != nil {
			return err
		}
		keys, err = mailKeysOf(b)
		return err
	})
	if err != nil {
		return MailKeys{}, err
	}
	return keys, nil
}

// mailKey is the key mail is made under, as the database keeps it sealed.
func mailKey() sealedKey {
	return sealedKey{
		what: "the key mail is made under", field: MailKeyField(), row: mailKeyRow,
		read: (*storedb.Queries).MailKey, insert: (*storedb.Queries).InsertMailKey,
	}
}

// mailKeysOf returns the keys derived from b.
func mailKeysOf(b [sealedKeySize]byte) (MailKeys, error) {
	lookup, err := derive(b, lookupInfo)
	if err != nil {
		return MailKeys{}, err
	}
	unsubscribe, err := derive(b, unsubscribeInfo)
	if err != nil {
		return MailKeys{}, err
	}
	return MailKeys{
		lookup:      func() [sealedKeySize]byte { return lookup },
		unsubscribe: func() [sealedKeySize]byte { return unsubscribe },
	}, nil
}

// derive returns the key HKDF-SHA-256 derives from b under info, with no
// salt: b is 32 random bytes already.
func derive(b [sealedKeySize]byte, info string) ([sealedKeySize]byte, error) {
	k, err := hkdf.Key(sha256.New, b[:], nil, info, sealedKeySize)
	if err != nil {
		return [sealedKeySize]byte{}, fmt.Errorf("the key mail is made under cannot be derived for %q: %w", info, err)
	}
	defer clear(k)
	return [sealedKeySize]byte(k), nil
}

// Lookup returns the keyed hash of value for p, 32 bytes: the
// HMAC-SHA-256, under the lookup key, of p's name, a zero byte and value.
// No name holds a zero byte, so no value of one purpose has the hash of a
// value of another. It returns nil for the zero MailKeys and for a p that
// is not one of the constants.
func (m MailKeys) Lookup(p LookupPurpose, value []byte) []byte {
	name := p.String()
	if m.lookup == nil || name == "" {
		return nil
	}
	key := m.lookup()
	defer clear(key[:])
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(name))
	mac.Write([]byte{0})
	mac.Write(value)
	return mac.Sum(nil)
}

// AddressLookup returns the keyed hash of a, as Lookup gives it for
// LookupAddress and a's Fold, so that one address however it is written
// has one; nil for the zero Address and the zero MailKeys.
func (m MailKeys) AddressLookup(a mailkit.Address) []byte {
	if a.IsZero() {
		return nil
	}
	return m.Lookup(LookupAddress, []byte(a.Fold()))
}

// unsubscribeMAC returns the HMAC-SHA-256, under the unsubscribe key, of
// "unsubscribe", id's 16 bytes and nonce; nil for the zero MailKeys and
// the zero PublicID.
func (m MailKeys) unsubscribeMAC(id account.PublicID, nonce []byte) []byte {
	if m.unsubscribe == nil || id == (account.PublicID{}) {
		return nil
	}
	key := m.unsubscribe()
	defer clear(key[:])
	b := id.Bytes()
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(unsubscribeLabel))
	mac.Write(b[:])
	mac.Write(nonce)
	return mac.Sum(nil)
}

// UnsubscribeToken returns the token of the unsubscribe link of the
// subscriber id, whose nonce is nonce: its public ID's 16 bytes and their
// MAC, 48 bytes in unpadded base64url, 64 characters. The token is never
// stored: ValidUnsubscribe checks it by making the MAC again. It returns
// "" for the zero MailKeys and the zero PublicID.
func (m MailKeys) UnsubscribeToken(id account.PublicID, nonce []byte) string {
	mac := m.unsubscribeMAC(id, nonce)
	if mac == nil {
		return ""
	}
	b := id.Bytes()
	return base64.RawURLEncoding.EncodeToString(append(b[:], mac...))
}

// ParseUnsubscribe returns the subscriber's public ID an unsubscribe
// token names and the MAC it carries, for ValidUnsubscribe to check, and
// true; or false for a token that is not the one spelling of 48 bytes in
// unpadded base64url, or names the zero PublicID. A token comes from a
// URL anyone may send, so it says nothing until ValidUnsubscribe checks
// it.
func ParseUnsubscribe(token string) (account.PublicID, []byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(unsubscribeTokenBytes) {
		return account.PublicID{}, nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != unsubscribeTokenBytes {
		return account.PublicID{}, nil, false
	}
	id, err := account.NewPublicID([16]byte(raw[:16]))
	if err != nil {
		return account.PublicID{}, nil, false
	}
	return id, raw[16:], true
}

// ValidUnsubscribe reports whether mac is the MAC of the unsubscribe
// token of the subscriber id whose nonce is nonce, as UnsubscribeToken
// makes it, comparing in constant time. It is false for the zero MailKeys
// and the zero PublicID.
func (m MailKeys) ValidUnsubscribe(id account.PublicID, nonce, mac []byte) bool {
	want := m.unsubscribeMAC(id, nonce)
	return want != nil && hmac.Equal(want, mac)
}

// Format prints MailKeys as [redacted], whatever the verb and flags.
func (MailKeys) Format(f fmt.State, _ rune) {
	io.WriteString(f, mailKeysRedacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the keys.
func (MailKeys) MarshalText() ([]byte, error) {
	return []byte(mailKeysRedacted), nil
}
