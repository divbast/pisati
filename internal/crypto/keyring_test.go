// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package crypto_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/tink-crypto/tink-go/v2/keyset"
	tinkpb "github.com/tink-crypto/tink-go/v2/proto/tink_go_proto"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestSealOpenRoundTrip(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	primary := keyList(t, s, key).primary
	const plain, assoc = "a value worth keeping", "where it lives"

	first, second := seal(t, k, plain, assoc), seal(t, k, plain, assoc)
	if bytes.Equal(first, second) {
		t.Error("two seals of one value are the same: each needs a nonce of its own")
	}
	for _, sealed := range [][]byte{first, second} {
		wantOpens(t, k, sealed, assoc, plain)
		if len(sealed) != overhead+len(plain) {
			t.Errorf("sealed value of %d bytes, want %d: a header, a nonce, the ciphertext and a tag", len(sealed), overhead+len(plain))
		}
		if sealed[0] != 0x01 || keyIDOf(sealed) != primary {
			t.Errorf("header % x, want version 1 and the primary key, %d", sealed[:headerSize], primary)
		}
	}

	t.Run("empty", func(t *testing.T) {
		wantOpens(t, k, seal(t, k, "", ""), "", "")
		if got, err := k.Open(seal(t, k, "", ""), nil); err != nil || got == nil {
			t.Errorf("Open of an empty value: %v, %v; want an empty value, not nil, which would bind as NULL", got, err)
		}
		sealed, err := k.Seal(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantOpens(t, k, sealed, "", "")
	})

	t.Run("the caller's buffers are its own", func(t *testing.T) {
		p, a := []byte(plain), []byte(assoc)
		sealed, err := k.Seal(p, a)
		if err != nil {
			t.Fatal(err)
		}
		if string(p) != plain || string(a) != assoc {
			t.Fatal("Seal changed its arguments")
		}
		opened, err := k.Open(sealed, a)
		if err != nil {
			t.Fatal(err)
		}
		opened[0] ^= 0xff
		wantOpens(t, k, sealed, assoc, plain)
	})

	t.Run("each byte flipped", func(t *testing.T) {
		for i := range first {
			for _, bit := range []byte{0x01, 0x80} {
				bad := bytes.Clone(first)
				bad[i] ^= bit
				var want error
				switch {
				case i == 0:
					want = crypto.ErrUnknownVersion
				case i < headerSize:
					want = crypto.ErrUnknownKey
				default:
					want = crypto.ErrNotAuthentic
				}
				if _, err := k.Open(bad, []byte(assoc)); !errors.Is(err, want) {
					t.Errorf("byte %d flipped by %#x: %v, want %v", i, bit, err, want)
				}
			}
		}
	})

	t.Run("refused", func(t *testing.T) {
		unheld := unheldKeyID(keyList(t, s, key))
		for _, c := range []struct {
			name   string
			sealed []byte
			assoc  string
			want   error
		}{
			{"the wrong associated data", first, "where it does not live", crypto.ErrNotAuthentic},
			{"no associated data", first, "", crypto.ErrNotAuthentic},
			{"version 0", append([]byte{0x00}, first[1:]...), assoc, crypto.ErrUnknownVersion},
			{"version 2", append([]byte{0x02}, first[1:]...), assoc, crypto.ErrUnknownVersion},
			{"an unknown key ID", withKeyID(first, unheld), assoc, crypto.ErrUnknownKey},
			{"a byte more", append(bytes.Clone(first), 0), assoc, crypto.ErrNotAuthentic},
			{"a byte less", first[:len(first)-1], assoc, crypto.ErrNotAuthentic},
			{"nothing", nil, assoc, crypto.ErrTooShort},
		} {
			if _, err := k.Open(c.sealed, []byte(c.assoc)); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		}
		empty := seal(t, k, "", assoc)
		for n := range empty {
			if _, err := k.Open(empty[:n], []byte(assoc)); !errors.Is(err, crypto.ErrTooShort) {
				t.Errorf("the first %d bytes of a sealed value: %v, want ErrTooShort", n, err)
			}
		}
	})

	t.Run("the header is authenticated", func(t *testing.T) {
		// The keyset is given a second key of the primary's own bytes,
		// under another ID: only the header's authentication tells a
		// value moved from one to the other.
		s := newStore(t)
		m, mainKey := newMainKeyBytes(t)
		openKeyring(t, s, m)
		ks := decryptKeyset(t, s, mainKey)
		if len(ks.GetKey()) != 1 {
			t.Fatalf("a new keyset holds %d keys, want 1", len(ks.GetKey()))
		}
		original := ks.GetKey()[0]
		twin := proto.CloneOf(original)
		twin.KeyId = unheldKeyID(keyList(t, s, mainKey))
		ks.Key = append(ks.Key, twin)
		storeKeyset(t, s, mainKey, ks)

		k := openKeyring(t, s, m)
		sealed := seal(t, k, plain, assoc)
		if id := keyIDOf(sealed); id != original.GetKeyId() {
			t.Fatalf("sealed under key %d, want the primary, %d", id, original.GetKeyId())
		}
		if _, err := k.Open(withKeyID(sealed, twin.GetKeyId()), []byte(assoc)); !errors.Is(err, crypto.ErrNotAuthentic) {
			t.Errorf("a value moved to a key of the same bytes: %v, want ErrNotAuthentic", err)
		}
		wantOpens(t, k, sealed, assoc, plain)
	})
}

func TestSealedFormat(t *testing.T) {
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	const plain, assoc = "a value worth keeping", "where it lives"
	first, second := seal(t, k, plain, assoc), seal(t, k, plain, assoc)
	primary := keyList(t, s, key).primary

	for _, sealed := range [][]byte{first, second} {
		if len(sealed) != len(plain)+45 {
			t.Errorf("sealed value of %d bytes, want %d: 45 more than the plaintext", len(sealed), len(plain)+45)
		}
		if sealed[0] != 0x01 {
			t.Errorf("byte 0 is %#x, want the format's version, 0x01", sealed[0])
		}
		if id := keyIDOf(sealed); id != primary {
			t.Errorf("bytes 1-4 name the key %d, want the keyset's primary key, %d", id, primary)
		}
	}
	if bytes.Equal(first[headerSize:headerSize+nonceSize], second[headerSize:headerSize+nonceSize]) {
		t.Error("two seals of one value share bytes 5-28, the nonce: each needs a nonce of its own")
	}
	wantOpens(t, k, first, assoc, plain)
	for _, other := range []string{"", "where it does not live", assoc + "\x00"} {
		if _, err := k.Open(first, []byte(other)); !errors.Is(err, crypto.ErrNotAuthentic) {
			t.Errorf("Open under the associated data %q: %v, want ErrNotAuthentic", other, err)
		}
	}

	// A value under the newest key, moved to the key before it, which
	// the keyset holds.
	if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
		t.Fatal(err)
	}
	newest := seal(t, k, plain, assoc)
	if keyIDOf(newest) == primary {
		t.Fatal("after Rotate, Seal still uses the key before")
	}
	if _, err := k.Open(withKeyID(newest, primary), []byte(assoc)); !errors.Is(err, crypto.ErrNotAuthentic) {
		t.Errorf("a value moved to another key the keyset holds: %v, want ErrNotAuthentic", err)
	}
}

func TestKeysetWrappedByMainKey(t *testing.T) {
	s := newStore(t)
	m, mainKey := newMainKeyBytes(t)
	openKeyring(t, s, m)

	// The row is Tink's EncryptedKeyset as its binary writer writes one:
	// the keyset encrypted, and no list of its keys in the clear.
	ek := encryptedKeyset(t, s)
	if info := ek.GetKeysetInfo(); info != nil {
		t.Errorf("the keyset row lists %d keys in the clear, which nothing could check against the keyset",
			len(info.GetKeyInfo()))
	}

	// The wrapping, checked against the cipher itself: keyList decrypts
	// the keyset with XChaCha20-Poly1305 under the main key's bytes and
	// the associated data "pisati keyset", and under nothing else.
	wantKeys(t, keyList(t, s, mainKey), 1)
	wrapped := ek.GetEncryptedKeyset()
	aead, err := chacha20poly1305.NewX(mainKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"", "pisati keyset ", "pisati data keys", "field \"keyset\".\"encrypted\"#1"} {
		if _, err := aead.Open(nil, wrapped[:nonceSize], wrapped[nonceSize:], []byte(other)); err == nil {
			t.Errorf("the encrypted keyset opens under the associated data %q too", other)
		}
	}
	another, err := chacha20poly1305.NewX(randomKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := another.Open(nil, wrapped[:nonceSize], wrapped[nonceSize:], []byte(keysetAssoc)); err == nil {
		t.Error("the encrypted keyset opens under another main key too")
	}
}

func TestClearKeyListNotTrusted(t *testing.T) {
	// Tink writes no list of the keys in the clear, but reads one should a
	// row hold it: the keys come from the keyset the main key decrypts
	// alone.
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	sealed := seal(t, k, "value", "assoc")
	l := keyList(t, s, key)
	primary, extra := l.primary, unheldKeyID(l)

	// Another primary, and a key the keyset does not hold. Marshalled
	// here, as Tink's binary writer would leave the list out.
	ek := encryptedKeyset(t, s)
	ek.KeysetInfo = &tinkpb.KeysetInfo{PrimaryKeyId: extra, KeyInfo: []*tinkpb.KeysetInfo_KeyInfo{
		{TypeUrl: xchachaType, Status: tinkpb.KeyStatusType_ENABLED, KeyId: primary, OutputPrefixType: tinkpb.OutputPrefixType_TINK},
		{TypeUrl: xchachaType, Status: tinkpb.KeyStatusType_ENABLED, KeyId: extra, OutputPrefixType: tinkpb.OutputPrefixType_TINK},
	}}
	row, err := proto.Marshal(ek)
	if err != nil {
		t.Fatal(err)
	}
	setKeysetRow(t, s, row)
	if info := encryptedKeyset(t, s).GetKeysetInfo(); info.GetPrimaryKeyId() != extra || len(info.GetKeyInfo()) != 2 {
		t.Fatalf("the row does not hold the list written into it: %d keys, the primary %d", len(info.GetKeyInfo()),
			info.GetPrimaryKeyId())
	}

	reopened := openKeyring(t, s, m)
	if id := keyIDOf(seal(t, reopened, "value", "assoc")); id != primary {
		t.Errorf("sealed under key %d; want the keyset's own primary, %d, not the one the row's list names", id, primary)
	}
	wantOpens(t, reopened, sealed, "assoc", "value")
	if _, err := reopened.Open(withKeyID(sealed, extra), []byte("assoc")); !errors.Is(err, crypto.ErrUnknownKey) {
		t.Errorf("a value under the key only the row's list names: %v, want ErrUnknownKey", err)
	}
}

func TestZeroKeyring(t *testing.T) {
	for _, k := range []*crypto.Keyring{nil, new(crypto.Keyring)} {
		if sealed, err := k.Seal([]byte("value"), nil); !errors.Is(err, crypto.ErrInvalid) || sealed != nil {
			t.Errorf("Seal on %#v: % x, %v; want ErrInvalid", k, sealed, err)
		}
		if plain, err := k.Open(make([]byte, 64), nil); !errors.Is(err, crypto.ErrInvalid) || plain != nil {
			t.Errorf("Open on %#v: % x, %v; want ErrInvalid", k, plain, err)
		}
	}
}

func TestOpenKeyringRefusesWrongMainKey(t *testing.T) {
	testtier.Slow(t)
	t.Run("a new database gets its first key", func(t *testing.T) {
		s := newStore(t)
		m, key := newMainKeyBytes(t)
		k := openKeyring(t, s, m)
		if n := keysetRows(t, s); n != 1 {
			t.Fatalf("%d keyset rows, want 1", n)
		}
		wantKeys(t, keyList(t, s, key), 1)
		row := keysetRow(t, s)
		sealed := seal(t, k, "value", "assoc")
		// Opening it again decrypts that keyset, and makes no key.
		wantOpens(t, openKeyring(t, s, m), sealed, "assoc", "value")
		wantRow(t, s, row, "opening the keyring again")
	})

	t.Run("another main key", func(t *testing.T) {
		s := newStore(t)
		m := newMainKey(t)
		k := openKeyring(t, s, m)
		if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
			t.Fatal(err)
		}
		sealed := seal(t, k, "value", "assoc")
		before := keysetRow(t, s)

		other, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t))
		if !errors.Is(err, crypto.ErrMainKeyMismatch) || other != nil {
			t.Fatalf("OpenKeyring with another main key: %v, %v; want ErrMainKeyMismatch", other, err)
		}
		wantRow(t, s, before, "OpenKeyring with another main key")
		wantOpens(t, openKeyring(t, s, m), sealed, "assoc", "value")
	})

	t.Run("a restored database without its key", func(t *testing.T) {
		// What serve meets on a database restored without its main key:
		// none is given, so Pisati generates one, which encrypts nothing.
		s := newStore(t)
		seal(t, openKeyring(t, s, newMainKey(t)), "value", "assoc")
		before := keysetRow(t, s)
		state, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := state.Close(); err != nil {
				t.Error(err)
			}
		}()
		generated, err := crypto.LoadMainKey(t.Context(), config.Generated{}, nil, state, discard())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := crypto.OpenKeyring(t.Context(), s, generated); !errors.Is(err, crypto.ErrMainKeyMismatch) {
			t.Fatalf("OpenKeyring with a generated main key: %v, want ErrMainKeyMismatch", err)
		}
		wantRow(t, s, before, "OpenKeyring with a generated main key")
	})

	t.Run("the keyset changed", func(t *testing.T) {
		// An AEAD cannot tell a changed ciphertext from one under another
		// key: either is a key that does not open it.
		s := newStore(t)
		m := newMainKey(t)
		openKeyring(t, s, m)
		ek := encryptedKeyset(t, s)
		ek.EncryptedKeyset[nonceSize+1] ^= 0x01
		setEncryptedKeyset(t, s, ek)
		changed := keysetRow(t, s)
		if _, err := crypto.OpenKeyring(t.Context(), s, m); !errors.Is(err, crypto.ErrMainKeyMismatch) {
			t.Fatalf("OpenKeyring with the keyset changed: %v, want ErrMainKeyMismatch", err)
		}
		wantRow(t, s, changed, "OpenKeyring with the keyset changed")
	})

	t.Run("what it is given", func(t *testing.T) {
		s := newStore(t)
		m := newMainKey(t)
		for _, c := range []struct {
			name string
			s    *store.Store
			m    crypto.MainKey
		}{
			{name: "no store", m: m},
			{name: "the zero store", s: new(store.Store), m: m},
			{name: "the zero main key", s: s},
		} {
			if _, err := crypto.OpenKeyring(t.Context(), c.s, c.m); !errors.Is(err, crypto.ErrInvalid) {
				t.Errorf("%s: %v, want ErrInvalid", c.name, err)
			}
		}
		if n := keysetRows(t, s); n != 0 {
			t.Errorf("a refused OpenKeyring made %d keyset rows", n)
		}
	})
}

// TestOpenKeyringRefusesLostDataKeys: a database whose keyset row is gone
// while a registered field holds a sealed value gets no new keyset, which
// could never open those values, but a refusal that says to restore it.
func TestOpenKeyringRefusesLostDataKeys(t *testing.T) {
	testtier.Slow(t)
	// lose stores a database with the given values sealed, then deletes
	// its keyset row, as a damaged or half-restored database has it.
	lose := func(t *testing.T, value, note []byte) *store.Store {
		t.Helper()
		s := newStore(t)
		exec(t, s, secrets)
		insertSecret(t, s, openKeyring(t, s, newMainKey(t)), 1, value, note)
		exec(t, s, `DELETE FROM keyset`)
		return s
	}
	for _, c := range []struct {
		name        string
		value, note []byte
		names       []string
	}{
		{name: "a value", value: []byte("v"), names: []string{"secrets.value"}},
		{name: "a note", note: []byte("n"), names: []string{"secrets.note"}},
		{name: "both", value: []byte("v"), note: []byte("n"), names: []string{"secrets.value and secrets.note"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := lose(t, c.value, c.note)
			_, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), valueField(), noteField())
			if !errors.Is(err, crypto.ErrKeysetDamaged) {
				t.Fatalf("OpenKeyring = %v, want ErrKeysetDamaged", err)
			}
			msg := err.Error()
			for _, want := range append([]string{
				"the database " + s.Path() + " holds values that data keys encrypted",
				"but the row that holds those keys is gone, so the database is damaged",
				"Restore the database from a backup, with the main key that encrypts its data keys",
			}, c.names...) {
				if !strings.Contains(msg, want) {
					t.Errorf("OpenKeyring's error %q does not say %q", msg, want)
				}
			}
			wantNoLibraryText(t, "OpenKeyring", err)
			if n := keysetRows(t, s); n != 0 {
				t.Errorf("the refused OpenKeyring made %d keyset rows, want none", n)
			}
		})
	}

	t.Run("a database whose fields hold nothing gets its keyset", func(t *testing.T) {
		s := lose(t, nil, nil)
		if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), valueField(), noteField()); err != nil {
			t.Fatalf("OpenKeyring: %v", err)
		}
		if n := keysetRows(t, s); n != 1 {
			t.Errorf("%d keyset rows, want 1", n)
		}
	})

	t.Run("a value in a field not registered does not count", func(t *testing.T) {
		s := lose(t, nil, []byte("n"))
		if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), valueField()); err != nil {
			t.Fatalf("OpenKeyring with only secrets.value registered: %v", err)
		}
	})

	t.Run("a database that keeps its keyset opens as before", func(t *testing.T) {
		s := newStore(t)
		exec(t, s, secrets)
		m := newMainKey(t)
		insertSecret(t, s, openKeyring(t, s, m), 1, []byte("v"), nil)
		k, err := crypto.OpenKeyring(t.Context(), s, m, valueField(), noteField())
		if err != nil {
			t.Fatalf("OpenKeyring: %v", err)
		}
		var sealed []byte
		if err := s.DB().QueryRowContext(t.Context(), `SELECT value FROM secrets WHERE id = 1`).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		wantOpens(t, k, sealed, string(valueField().Assoc(1)), "v")
	})

	t.Run("a field whose names are not identifiers", func(t *testing.T) {
		s := newStore(t)
		bad := crypto.Field{Table: `secrets"; DROP TABLE keyset; --`, IDColumn: "id", Column: "value"}
		if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), bad); !errors.Is(err, crypto.ErrInvalid) {
			t.Fatalf("OpenKeyring = %v, want ErrInvalid", err)
		}
		if n := keysetRows(t, s); n != 0 {
			t.Errorf("the refused OpenKeyring made %d keyset rows", n)
		}
	})
}

func TestMainKeyMismatchShowsNoLibraryText(t *testing.T) {
	testtier.Slow(t)
	s := newStore(t)
	m := newMainKey(t)
	k := openKeyring(t, s, m)
	other := newMainKey(t)

	_, err := crypto.OpenKeyring(t.Context(), s, other)
	if !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Fatalf("OpenKeyring with another main key: %v, want ErrMainKeyMismatch", err)
	}
	wantNoLibraryText(t, "OpenKeyring with another main key", err)

	err = crypto.Rewrap(t.Context(), s, other, newMainKey(t))
	if !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Fatalf("Rewrap from another main key: %v, want ErrMainKeyMismatch", err)
	}
	wantNoLibraryText(t, "Rewrap from another main key", err)

	if err := crypto.Rewrap(t.Context(), s, m, other); err != nil {
		t.Fatal(err)
	}
	err = crypto.Rotate(t.Context(), s, k, newJobs(t, s, k))
	if !errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Fatalf("Rotate after Rewrap: %v, want ErrMainKeyMismatch", err)
	}
	wantNoLibraryText(t, "Rotate after Rewrap", err)

	t.Run("a row that holds no keyset", func(t *testing.T) {
		s := newStore(t)
		m := newMainKey(t)
		openKeyring(t, s, m)
		setKeysetRow(t, s, []byte{0xff, 0xff, 0xff})
		_, err := crypto.OpenKeyring(t.Context(), s, m)
		if !errors.Is(err, crypto.ErrKeysetDamaged) || errors.Is(err, crypto.ErrMainKeyMismatch) {
			t.Fatalf("OpenKeyring on a row that holds no keyset: %v; want ErrKeysetDamaged", err)
		}
		wantNoLibraryText(t, "OpenKeyring on a row that holds no keyset", err)
	})
}

// wantDamaged fails the test unless err wraps ErrKeysetDamaged, and not
// ErrMainKeyMismatch, says what to do, and shows no library text.
func wantDamaged(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, crypto.ErrKeysetDamaged) || errors.Is(err, crypto.ErrMainKeyMismatch) {
		t.Fatalf("%s: %v; want ErrKeysetDamaged", what, err)
	}
	if !strings.Contains(err.Error(), "Restore the database from a backup, with the main key that encrypts its data keys") {
		t.Errorf("%s: %q; want it to say to restore the database from a backup, with its main key", what, err)
	}
	wantNoLibraryText(t, what, err)
}

func TestKeysetDamaged(t *testing.T) {
	testtier.Slow(t)
	for _, c := range []struct {
		name   string
		damage func(t *testing.T, s *store.Store, mainKey []byte)
	}{
		{"a row that holds no keyset", func(t *testing.T, s *store.Store, _ []byte) {
			setKeysetRow(t, s, []byte("not a keyset"))
		}},
		{"a keyset of a key Pisati cannot use", func(t *testing.T, s *store.Store, mainKey []byte) {
			ks := decryptKeyset(t, s, mainKey)
			ks.Key[0].KeyData.TypeUrl = "type.googleapis.com/google.crypto.tink.NoSuchKey"
			storeKeyset(t, s, mainKey, ks)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStore(t)
			m, key := newMainKeyBytes(t)
			k := openKeyring(t, s, m)
			c.damage(t, s, key)
			row := keysetRow(t, s)

			other, err := crypto.OpenKeyring(t.Context(), s, m)
			if other != nil {
				t.Error("OpenKeyring on a damaged keyset returned a keyring")
			}
			wantDamaged(t, "OpenKeyring", err)
			wantDamaged(t, "Rewrap", crypto.Rewrap(t.Context(), s, m, newMainKey(t)))
			wantDamaged(t, "Rotate", crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)))
			wantRow(t, s, row, "a refused call")
		})
	}
}

func TestKeysetRowCap(t *testing.T) {
	testtier.Slow(t)
	const limit = 1 << 20
	t.Run("at the cap", func(t *testing.T) {
		s := newStore(t)
		m, key := newMainKeyBytes(t)
		openKeyring(t, s, m)
		primary := fillKeyset(t, s, key, limit)
		row := keysetRow(t, s)

		k := openKeyring(t, s, m)
		sealed := seal(t, k, "value", "assoc")
		if id := keyIDOf(sealed); id != primary {
			t.Errorf("sealed under key %d, want the keyset's primary, %d", id, primary)
		}
		wantOpens(t, k, sealed, "assoc", "value")

		// One more key would make a row OpenKeyring refuses: Rotate makes
		// none.
		err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k))
		if err == nil || errors.Is(err, crypto.ErrKeysetDamaged) {
			t.Fatalf("Rotate of a keyset at the cap: %v; want an error that the data keys would take too much", err)
		}
		if !strings.Contains(err.Error(), "1,048,576 bytes") {
			t.Errorf("Rotate of a keyset at the cap: %q; want it to name the cap, 1,048,576 bytes", err)
		}
		wantNoLibraryText(t, "Rotate of a keyset at the cap", err)
		wantRow(t, s, row, "a refused Rotate")
		if id := keyIDOf(seal(t, k, "value", "assoc")); id != primary {
			t.Errorf("after a refused Rotate, Seal uses key %d, want %d", id, primary)
		}
		if j := jobRows(t, s); len(j) != 0 {
			t.Errorf("a refused Rotate left %d jobs", len(j))
		}
	})

	t.Run("a byte over the cap", func(t *testing.T) {
		s := newStore(t)
		m, key := newMainKeyBytes(t)
		k := openKeyring(t, s, m)
		fillKeyset(t, s, key, limit+1)
		row := keysetRow(t, s)

		other, err := crypto.OpenKeyring(t.Context(), s, m)
		if other != nil {
			t.Error("OpenKeyring on a row over the cap returned a keyring")
		}
		wantDamaged(t, "OpenKeyring on a row over the cap", err)
		if !strings.Contains(err.Error(), "1,048,577 bytes") {
			t.Errorf("OpenKeyring on a row over the cap: %q; want it to name the row's size, 1,048,577 bytes", err)
		}
		wantDamaged(t, "Rewrap of a row over the cap", crypto.Rewrap(t.Context(), s, m, newMainKey(t)))
		wantDamaged(t, "Rotate of a row over the cap", crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)))
		wantRow(t, s, row, "a refused call")
	})
}

func TestSealRefusesAnotherFormat(t *testing.T) {
	testtier.Slow(t)
	// Pisati makes only XChaCha20-Poly1305 keys with Tink's prefix, whose
	// values are 45 bytes longer and start 0x01 and the key's ID. A primary
	// key of another kind, made here, writes another format.
	for _, c := range []struct {
		name     string
		template *tinkpb.KeyTemplate
	}{
		{"no prefix", &tinkpb.KeyTemplate{TypeUrl: xchachaType, OutputPrefixType: tinkpb.OutputPrefixType_RAW}},
		{"another prefix of the same length", &tinkpb.KeyTemplate{TypeUrl: xchachaType, OutputPrefixType: tinkpb.OutputPrefixType_CRUNCHY}},
		{"another cipher, of a shorter nonce", &tinkpb.KeyTemplate{
			TypeUrl: "type.googleapis.com/google.crypto.tink.ChaCha20Poly1305Key", OutputPrefixType: tinkpb.OutputPrefixType_TINK,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStore(t)
			m, key := newMainKeyBytes(t)
			openKeyring(t, s, m)
			km := keyset.NewManager()
			id, err := km.Add(c.template)
			if err != nil {
				t.Fatal(err)
			}
			if err := km.SetPrimary(id); err != nil {
				t.Fatal(err)
			}
			storeManaged(t, s, key, km)

			k := openKeyring(t, s, m)
			sealed, err := k.Seal([]byte("value"), []byte("assoc"))
			if err == nil || sealed != nil {
				t.Fatalf("Seal under a primary key of another format: % x, %v; want an error and no value", sealed, err)
			}
			if !strings.Contains(err.Error(), "bug in Pisati") {
				t.Errorf("Seal under a primary key of another format: %q; want it to say it is a bug", err)
			}
			wantNoLibraryText(t, "Seal under a primary key of another format", err)
		})
	}
}

func TestKeyringConcurrent(t *testing.T) {
	s := newStore(t)
	m, key := newMainKeyBytes(t)
	k := openKeyring(t, s, m)
	const goroutines, rounds, rotations = 8, 50, 3

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for g := range goroutines {
		wg.Go(func() {
			for n := range rounds {
				plain := fmt.Appendf(nil, "value %d.%d", g, n)
				sealed, err := k.Seal(plain, []byte("assoc"))
				if err != nil {
					errs <- err
					return
				}
				got, err := k.Open(sealed, []byte("assoc"))
				if err != nil || !bytes.Equal(got, plain) {
					errs <- fmt.Errorf("Open: %q, %w", got, err)
					return
				}
			}
		})
	}
	for range rotations {
		if err := crypto.Rotate(t.Context(), s, k, newJobs(t, s, k)); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	l := keyList(t, s, key)
	wantKeys(t, l, 1+rotations)
	if keyID := keyIDOf(seal(t, k, "last", "")); keyID != l.primary {
		t.Errorf("sealed under key %d after %d rotations, want the newest, %d", keyID, rotations, l.primary)
	}
}

// TestHasKeyset: a new database holds no keyset, one a keyring has been
// opened in holds one, and no database is refused.
func TestHasKeyset(t *testing.T) {
	s := newStore(t)
	if held, err := crypto.HasKeyset(t.Context(), s); err != nil || held {
		t.Errorf("HasKeyset of a new database = %t, %v; want false", held, err)
	}
	if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t)); err != nil {
		t.Fatal(err)
	}
	if held, err := crypto.HasKeyset(t.Context(), s); err != nil || !held {
		t.Errorf("HasKeyset once a keyring is open = %t, %v; want true", held, err)
	}
	if _, err := crypto.HasKeyset(t.Context(), &store.Store{}); !errors.Is(err, crypto.ErrInvalid) {
		t.Errorf("HasKeyset of no database: %v, want ErrInvalid", err)
	}
}
