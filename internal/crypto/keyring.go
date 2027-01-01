// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package crypto seals what Pisati keeps secret in its database, with
// envelope encryption under XChaCha20-Poly1305.
//
// The data keys are one keyset, which the database keeps in the one row
// of its keyset table, encrypted as a whole by the main key, which
// LoadMainKey reads from a file the operator names, a systemd credential,
// or a file Pisati generates on the data volume. A Keyring holds the
// keyset decrypted: it seals values with the keyset's primary key, and
// opens them with whichever key sealed them, as each sealed value names
// its key. Rotate adds a new key to the keyset and makes it the primary,
// and queues a crypto.reencrypt job, which a Reencrypter runs to re-seal
// each registered Field under it. Rewrap encrypts the keyset under a new
// main key.
//
// A database is of no use without the main key its keyset is encrypted
// by: OpenKeyring refuses any other with ErrMainKeyMismatch, so back the
// key up with the database, and restore the two together.
package crypto

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/tink-crypto/tink-go/v2/aead"
	"github.com/tink-crypto/tink-go/v2/keyset"
	"github.com/tink-crypto/tink-go/v2/tink"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The conditions the package's errors report. Each error it returns for
// one wraps it, and says which file, key or value is at fault. Their own
// text does not show in those errors, which say in whole sentences what
// is wrong.
var (
	// ErrInvalid is a value its rule refuses: the zero MainKey or
	// Keyring, a nil argument, a source or path LoadMainKey cannot use, or
	// a Field whose names are not identifiers.
	ErrInvalid = errors.New("invalid")
	// ErrKeyFile is a main key file LoadMainKey refuses: of the wrong
	// size or content, not a regular file, open to others in a way its
	// rules forbid, or, for the key Pisati generates, a symbolic link.
	ErrKeyFile = errors.New("refused")
	// ErrMainKeyMismatch is a main key that does not decrypt the keyset
	// of data keys the database holds: not the key it was encrypted by,
	// as when a database is restored without its main key.
	ErrMainKeyMismatch = errors.New("the main key does not unwrap the data keys")
	// ErrKeysetDamaged is a database whose row of data keys holds no
	// keyset Pisati can use: the row is gone, larger than any Pisati
	// writes, not a keyset, or a keyset of a key Pisati cannot use; or a
	// database with no row of data keys that holds values they sealed. A
	// row the main key does not open is ErrMainKeyMismatch instead, as an
	// AEAD cannot tell a changed row from one under another key.
	ErrKeysetDamaged = errors.New("the database's data keys are damaged")
	// ErrTooShort is a sealed value shorter than any Seal makes.
	ErrTooShort = errors.New("sealed value too short")
	// ErrUnknownVersion is a sealed value of a format version Open does
	// not know.
	ErrUnknownVersion = errors.New("sealed value of an unknown version")
	// ErrUnknownKey is a sealed value under a data key the Keyring does
	// not hold.
	ErrUnknownKey = errors.New("sealed value under a data key the keyring does not hold")
	// ErrNotAuthentic is a sealed value that fails authentication: not
	// one Seal made, changed since, or opened with other associated data
	// than it was sealed with.
	ErrNotAuthentic = errors.New("sealed value failed authentication")
)

// keysetAssoc is the associated data the main key encrypts the keyset
// with, so that nothing else the main key might encrypt opens as the
// keyset.
const keysetAssoc = "pisati keyset"

// maxKeysetRow is the most bytes the keyset row may hold, 1 MiB: about
// 9,000 keys, far more than rotations ever make. Pisati refuses a larger
// row before it parses it, and writes none.
const maxKeysetRow = 1 << 20

// restoreFix is what an error about a damaged keyset says to do.
const restoreFix = "Restore the database from a backup, with the main key that encrypts its data keys"

// damaged returns an error wrapping ErrKeysetDamaged that says, as format
// and args do, what is wrong with the database's data keys, and what to
// do. It shows no error of Tink's.
func damaged(format string, args ...any) error {
	return explain.New(ErrKeysetDamaged, "%s, so the database is damaged. %s", fmt.Sprintf(format, args...), restoreFix)
}

// keyID is a data key's ID in the keyset: a 32-bit number Tink draws at
// random for each new key, which four bytes of a sealed value name.
type keyID uint32

// bytes returns id as a sealed value spells it: four bytes, big-endian.
func (id keyID) bytes() []byte {
	return binary.BigEndian.AppendUint32(nil, uint32(id))
}

// keys is a keyset in use: its handle, the AEAD Tink makes of it, the ID
// of its primary key, which seals, and the ID of every key it holds, each
// of which opens what it sealed. A Keyring swaps them together.
type keys struct {
	handle  *keyset.Handle
	aead    tink.AEAD
	primary keyID
	held    map[keyID]struct{}
}

// newKeys returns the keyset h, ready to seal and open with. Its error is
// Tink's, for the caller to word: a keyset read from the database that
// fails here is damaged, and one Pisati has just made is a bug.
func newKeys(h *keyset.Handle) (keys, error) {
	primitive, err := aead.New(h)
	if err != nil {
		return keys{}, err
	}
	primary, err := h.Primary()
	if err != nil {
		return keys{}, err
	}
	held := make(map[keyID]struct{}, h.Len())
	for i := range h.Len() {
		e, err := h.Entry(i)
		if err != nil {
			return keys{}, err
		}
		held[keyID(e.KeyID())] = struct{}{}
	}
	return keys{handle: h, aead: primitive, primary: keyID(primary.KeyID()), held: held}, nil
}

// holds reports whether the keyset holds the key id.
func (ks keys) holds(id keyID) bool {
	_, ok := ks.held[id]
	return ok
}

// header returns the header of a value the primary key seals: the
// format's version, then the primary key's ID. It is the prefix Tink
// writes for the key.
func (ks keys) header() []byte {
	return append([]byte{version}, ks.primary.bytes()...)
}

// Keyring holds the data keys of one database, decrypted: the keyset's
// primary key, which Seal uses, and its other keys, which only open what
// they sealed. Make one with OpenKeyring. Its methods are safe for
// concurrent use. The zero Keyring holds no key: Seal and Open return an
// error wrapping ErrInvalid, and Rotate and NewReencrypter refuse it.
type Keyring struct {
	store   *store.Store
	mainKey MainKey

	// rotating makes Rotates of one Keyring one at a time, so that each
	// adds its key to the keyset the one before it left.
	rotating sync.Mutex

	mu   sync.RWMutex
	keys keys
}

// HasKeyset reports whether the database s holds a keyset, as it does
// once a keyring has been opened in it: then only the main key the keyset
// is encrypted with opens one there again. A nil or unopened s is refused
// with an error wrapping ErrInvalid.
func HasKeyset(ctx context.Context, s *store.Store) (bool, error) {
	if s.DB() == nil {
		return false, fmt.Errorf("%w: crypto.HasKeyset was given no open database", ErrInvalid)
	}
	_, err := s.Queries().GetKeyset(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("whether the database holds its data keys cannot be read: %w", err)
	}
	return true, nil
}

// OpenKeyring returns the keyring of the database s, with its keyset
// decrypted by m. When s holds no keyset yet, it makes one, of one new
// XChaCha20-Poly1305 key, its primary, encrypted by m, in one IMMEDIATE
// transaction. Each key and nonce comes from crypto/rand.
//
// sealed are the fields whose values are sealed, the ones NewReencrypter
// is given. When s holds no keyset, but one of them holds a value,
// OpenKeyring makes none, and returns an error wrapping ErrKeysetDamaged
// that names the database and each such field, and says to restore it:
// those values were sealed by keys that are gone, which no new keyset can
// open, and a new keyset would let Pisati start on a database whose
// secrets it could never read. A database new to Pisati holds no value in
// any of them.
//
// It returns an error wrapping ErrMainKeyMismatch, changing nothing, when
// s holds a keyset that m does not decrypt: the database is of no use
// without the main key it was encrypted by, which must be restored with
// it. A changed keyset is refused so too, as no key opens it. A row that
// m opens but that holds no keyset Pisati can use, or one over 1 MiB, is
// refused with an error wrapping ErrKeysetDamaged. A nil or unopened s,
// or the zero m, or a Field whose names are not lower-case identifiers,
// as NewReencrypter says, is refused with an error wrapping ErrInvalid,
// naming every one.
//
// The row holds the keyset as Tink writes it, with no list of its keys in
// the clear, and OpenKeyring trusts none that a row holds: it reads the
// keys from the keyset that m decrypts alone.
func OpenKeyring(ctx context.Context, s *store.Store, m MainKey, sealed ...Field) (*Keyring, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, explain.New(ErrInvalid, "crypto.OpenKeyring was given a store that is not open, %s", bug))
	}
	if m.key == nil {
		errs = append(errs, explain.New(ErrInvalid, "crypto.OpenKeyring was given a MainKey that holds no key, %s", bug))
	}
	fields := make([]registered, 0, len(sealed))
	for _, f := range sealed {
		if err := f.check("crypto.OpenKeyring"); err != nil {
			errs = append(errs, err)
			continue
		}
		fields = append(fields, register(f))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	var ks keys
	err := s.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		encrypted, err := q.GetKeyset(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			ks, err = newKeyset(ctx, tx, q, s.Path(), m, fields)
			return err
		}
		if err != nil {
			return err
		}
		ks, err = readKeyset(m, encrypted)
		return err
	})
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot load the data keys from the database")
	}
	return &Keyring{store: s, mainKey: m, keys: ks}, nil
}

// newKeyset makes a keyset of one key, its primary, encrypted by m, and
// writes it through q, in the database at path that tx runs in, which
// holds no keyset, once keysLost finds none of fields holds a value.
func newKeyset(ctx context.Context, tx *sql.Tx, q *storedb.Queries, path string, m MainKey, fields []registered) (keys, error) {
	if err := keysLost(ctx, tx, path, fields); err != nil {
		return keys{}, err
	}
	h, _, err := addPrimary(keyset.NewManager())
	if err != nil {
		return keys{}, err
	}
	row, err := writeKeyset(m, h)
	if err != nil {
		return keys{}, err
	}
	if err := q.InsertKeyset(ctx, row); err != nil {
		return keys{}, err
	}
	ks, err := newKeys(h)
	if err != nil {
		return keys{}, explain.New(err, "Pisati cannot use the data keys it made, %s", bug)
	}
	return ks, nil
}

// keysLost returns an error wrapping ErrKeysetDamaged, naming the
// database at path, when any of fields holds a value in the database tx
// runs in, which holds no keyset: values that keys no longer there
// sealed. It returns nil when none does.
func keysLost(ctx context.Context, tx *sql.Tx, path string, fields []registered) error {
	var holding []string
	for _, f := range fields {
		var held bool
		if err := tx.QueryRowContext(ctx, f.anyValue).Scan(&held); err != nil {
			return err
		}
		if held {
			holding = append(holding, f.Table+"."+f.Column)
		}
	}
	if len(holding) == 0 {
		return nil
	}
	return damaged("the database %s holds values that data keys encrypted, in %s, but the row that holds those keys is "+
		"gone", path, joinNames(holding))
}

// joinNames returns names as a sentence lists them: a, b and c.
func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// addPrimary adds a new key to the keyset km manages, and makes it the
// primary: an XChaCha20-Poly1305 key with Tink's prefix, the format's
// version and the key's ID, whose ID no key km holds has. It returns the
// keyset km then holds, and the new key's ID.
func addPrimary(km *keyset.Manager) (*keyset.Handle, keyID, error) {
	const cannot = "Pisati cannot make a new data key, which is a bug in Pisati"
	id, err := km.Add(aead.XChaCha20Poly1305KeyTemplate())
	if err != nil {
		return nil, 0, explain.New(err, cannot)
	}
	if err := km.SetPrimary(id); err != nil {
		return nil, 0, explain.New(err, cannot)
	}
	h, err := km.Handle()
	if err != nil {
		return nil, 0, explain.New(err, cannot)
	}
	return h, keyID(id), nil
}

// readKeyset returns the keyset that encrypted, the keyset row, holds,
// decrypted by m, ready to seal and open with. It returns an error
// wrapping ErrMainKeyMismatch when m does not open it, and one wrapping
// ErrKeysetDamaged for a row over 1 MiB, which it does not parse, for a
// row that holds no keyset, and for a keyset of a key Pisati cannot use.
// None shows Tink's own text. Once Tink has parsed the keyset, the
// decrypted bytes are cleared.
func readKeyset(m MainKey, encrypted []byte) (keys, error) {
	if len(encrypted) > maxKeysetRow {
		return keys{}, damaged("the database's data keys take %s, more than the %s Pisati ever writes",
			explain.Bytes(int64(len(encrypted))), explain.Bytes(maxKeysetRow))
	}
	kek := &mainKeyAEAD{key: m}
	defer kek.forget()
	h, err := keyset.ReadWithAssociatedData(keyset.NewBinaryReader(bytes.NewReader(encrypted)), kek,
		[]byte(keysetAssoc))
	if err != nil {
		if kek.refused {
			return keys{}, explain.New(ErrMainKeyMismatch, "the main key does not decrypt the database's data keys, so "+
				"it is not the main key that encrypts them. Give Pisati the main key that encrypts this database's "+
				"data keys")
		}
		return keys{}, damaged("the database's data keys cannot be read, as what the database holds in their place is " +
			"not data keys Pisati wrote")
	}
	ks, err := newKeys(h)
	if err != nil {
		return keys{}, damaged("the database's data keys hold a key Pisati cannot use")
	}
	return ks, nil
}

// writeKeyset returns the keyset h encrypted by m, as the keyset row
// holds it. It refuses a row over 1 MiB, which readKeyset would refuse.
func writeKeyset(m MainKey, h *keyset.Handle) ([]byte, error) {
	var row bytes.Buffer
	if err := h.WriteWithAssociatedData(keyset.NewBinaryWriter(&row), &mainKeyAEAD{key: m}, []byte(keysetAssoc)); err != nil {
		return nil, explain.New(err, "Pisati cannot encrypt the data keys with the main key, %s", bug)
	}
	if row.Len() > maxKeysetRow {
		return nil, fmt.Errorf("the data keys would take %s in the database, more than the %s Pisati reads, so Pisati "+
			"stores no more of them. The data keys in use stay in use", explain.Bytes(int64(row.Len())),
			explain.Bytes(maxKeysetRow))
	}
	return row.Bytes(), nil
}

// current returns the keyset in use, and whether the keyring holds one:
// a Keyring that OpenKeyring did not return holds none.
func (k *Keyring) current() (keys, bool) {
	if k == nil {
		return keys{}, false
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys, k.keys.aead != nil
}

// opened returns an error wrapping ErrInvalid for a Keyring that
// OpenKeyring did not return.
func (k *Keyring) opened() error {
	if _, ok := k.current(); !ok {
		return notOpened()
	}
	return nil
}

// notOpened is the error for a Keyring that OpenKeyring did not return.
func notOpened() error {
	return explain.New(ErrInvalid, "a crypto.Keyring that crypto.OpenKeyring did not return was used, %s", bug)
}

// install makes ks, the keyset that has just been committed, the one Seal
// and Open use.
func (k *Keyring) install(ks keys) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys = ks
}
