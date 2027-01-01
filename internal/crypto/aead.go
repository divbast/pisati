// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package crypto

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/pisati-platform/pisati/internal/explain"
)

// The sealed format: a header of the version and the data key's ID, the
// nonce, then the XChaCha20-Poly1305 ciphertext with its tag. It is what
// Tink writes for an XChaCha20-Poly1305 key with its TINK prefix, which is
// the header.
const (
	// version is the format's version, the first byte.
	version = 0x01
	// headerSize is the version and the four-byte key ID.
	headerSize = 1 + 4
	// sealedOverhead is how many bytes longer a sealed value is than
	// what it seals.
	sealedOverhead = headerSize + nonceSize + tagSize

	// maxPlain is the most Seal takes: as much as XChaCha20-Poly1305
	// does, 2^38 - 64 bytes, or less where an int cannot count a sealed
	// value that long.
	maxPlain = min(1<<38-64, math.MaxInt-sealedOverhead)
	// maxAssoc is the most associated data Seal and Open take, so that
	// the header and it fit an int.
	maxAssoc = math.MaxInt - headerSize
)

// Seal returns plain sealed under the keyset's primary key: the version
// byte, 0x01; the key's ID, four bytes big-endian; a nonce of 24 bytes
// from crypto/rand; and the XChaCha20-Poly1305 ciphertext of plain with
// its 16-byte tag, 45 bytes in all beside plain. The header, version and
// key ID, is authenticated with assoc, as the associated data: Open opens
// the value only with the same assoc, and only as the key it names. So
// assoc binds the value to where it is kept: a caller sealing a
// registered Field must pass that Field's Assoc for the row, which the
// Reencrypter re-seals it with.
//
// Seal never returns the same value twice, as each has a nonce of its
// own. It does not keep plain or assoc, and returns a value of its own.
// It returns an error for a Keyring that OpenKeyring did not return
// (wrapping ErrInvalid), and for a plain longer than 256 GiB, which
// XChaCha20-Poly1305 cannot seal.
func (k *Keyring) Seal(plain, assoc []byte) ([]byte, error) {
	ks, ok := k.current()
	if !ok {
		return nil, notOpened()
	}
	if len(plain) > maxPlain || len(assoc) > maxAssoc {
		return nil, explain.New(ErrInvalid, "Pisati cannot encrypt a value of %s, with %s of associated data: that is "+
			"more than XChaCha20-Poly1305 takes", explain.Bytes(int64(len(plain))), explain.Bytes(int64(len(assoc))))
	}
	// Tink writes the header as its prefix, but does not authenticate it:
	// it goes in the associated data, so that a value moved to another
	// key's ID does not open, even under a key of the same bytes.
	header := ks.header()
	sealed, err := ks.aead.Encrypt(plain, associated(header, assoc))
	if err != nil {
		return nil, explain.New(err, "Pisati cannot encrypt a value of %s, which is a bug in Pisati",
			explain.Bytes(int64(len(plain))))
	}
	// The format is what the primary key writes: one that is not an
	// XChaCha20-Poly1305 key with Tink's prefix would write another, which
	// Open and the Reencrypter do not read as Pisati's.
	if len(sealed) != len(plain)+sealedOverhead || !bytes.HasPrefix(sealed, header) {
		return nil, explain.New(nil, "Pisati cannot encrypt a value of %s, as the primary data key does not write "+
			"Pisati's format, %s", explain.Bytes(int64(len(plain))), bug)
	}
	return sealed, nil
}

// Open returns what sealed holds, once it has authenticated it, header
// and all, with assoc as the associated data. It returns an error wrapping
// ErrTooShort for a value shorter than any Seal makes, ErrUnknownVersion
// for a version other than 0x01, ErrUnknownKey for a key ID the keyset
// does not hold, and ErrNotAuthentic for a value that fails
// authentication: one Seal did not make, one changed since, or one sealed
// with other associated data. Whatever sealed holds, Open does not panic,
// and returns either the plaintext Seal was given or an error. It does
// not keep sealed or assoc, and returns a value of its own, never nil, an
// empty one included. A Keyring that OpenKeyring did not return gets an
// error wrapping ErrInvalid.
func (k *Keyring) Open(sealed, assoc []byte) ([]byte, error) {
	ks, ok := k.current()
	if !ok {
		return nil, notOpened()
	}
	const cannot = "Pisati cannot decrypt a value"
	if len(sealed) < sealedOverhead {
		return nil, explain.New(ErrTooShort, "%s: it is %s long, but an encrypted value is at least %s", cannot,
			explain.Bytes(int64(len(sealed))), explain.Bytes(sealedOverhead))
	}
	if sealed[0] != version {
		return nil, explain.New(ErrUnknownVersion, "%s: it is in format %d, but Pisati knows format %d only", cannot,
			sealed[0], version)
	}
	id := keyID(binary.BigEndian.Uint32(sealed[1:headerSize]))
	if !ks.holds(id) {
		return nil, explain.New(ErrUnknownKey, "%s: it is encrypted with the data key %d, which Pisati has not loaded", cannot, id)
	}
	// Seal makes no value longer; XChaCha20-Poly1305 would panic on one.
	const notAuthentic = "its check fails: Pisati did not encrypt it for this field and row, or it was changed after " +
		"Pisati encrypted it"
	if len(sealed)-sealedOverhead > maxPlain || len(assoc) > maxAssoc {
		return nil, explain.New(ErrNotAuthentic, "%s: it is longer than any value Pisati encrypts", cannot)
	}
	plain, err := ks.aead.Decrypt(sealed, associated(sealed[:headerSize], assoc))
	if err != nil {
		return nil, explain.New(ErrNotAuthentic, "%s: %s", cannot, notAuthentic)
	}
	if plain == nil {
		// The cipher opens an empty value as nil, which a caller would
		// bind as NULL rather than as the empty value it is.
		plain = []byte{}
	}
	return plain, nil
}

// associated returns the associated data a value is sealed with: its
// header, then the caller's assoc. The header comes first and is of a
// fixed size, so no other header and assoc give the same bytes.
func associated(header, assoc []byte) []byte {
	ad := make([]byte, 0, len(header)+len(assoc))
	return append(append(ad, header...), assoc...)
}
