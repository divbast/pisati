// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// federationKeyBits is the size of the RSA keys Pisati makes for its
// actors: NIST's size for keys used past 2030, which Mastodon and
// GoToSocial both verify.
const federationKeyBits = 3072

// siteActorID is the public ID of the site's own actor.
const siteActorID = "site"

// keyMade is what the operator's log is told of each key made, with the
// actor it is for: the blog's public ID, or siteActorID. It never holds a
// key.
const keyMade = "a fediverse key was made"

// ErrActorGone is a key asked for an actor that has departed and holds no
// key any more.
var ErrActorGone = errors.New("the actor has departed and holds no key")

// ActorKey is the key one of the site's actors signs with: the row of the
// actor, the address its public half is served at, the public half as
// PEM, and the key itself, which is opened only to be held while it signs.
type ActorKey struct {
	ID     int64
	KeyID  string
	PEM    string
	Signer httpsig.Key
}

// ActorPublicKey is the public half of an actor's key: what an actor's
// document serves. Reading it never opens the sealed private key.
type ActorPublicKey struct {
	ID    int64
	KeyID string
	PEM   string
}

// SiteKey returns the key of the site's own actor, made when it is first
// needed, for signing.
func (f *Federation) SiteKey(ctx context.Context) (ActorKey, error) {
	return f.keyOf(ctx, f.siteFinder())
}

// SitePublicKey returns the public half of the site actor's key, made
// when it is first needed.
func (f *Federation) SitePublicKey(ctx context.Context) (ActorPublicKey, error) {
	return f.publicOf(ctx, f.siteFinder())
}

// BlogKey returns the key of the actor of the blog b, made when it is
// first needed, for signing. A blog that does not exist has none:
// ErrNotOnFediverse.
func (f *Federation) BlogKey(ctx context.Context, b blog.ID) (ActorKey, error) {
	return f.keyOf(ctx, f.blogFinder(b))
}

// BlogPublicKey returns the public half of the key of the blog b's actor,
// made when it is first needed.
func (f *Federation) BlogPublicKey(ctx context.Context, b blog.ID) (ActorPublicKey, error) {
	return f.publicOf(ctx, f.blogFinder(b))
}

// ActorKey returns the key of the actor whose row is actor, made when the
// row has none and the actor has not departed, for signing. A delivery
// signs by the row, as a departed blog's row, which holds its key until
// its last activity is sent, has no blog.
func (f *Federation) ActorKey(ctx context.Context, actor int64) (ActorKey, error) {
	return f.keyOf(ctx, f.rowFinder(actor))
}

// PublicKey returns the public half of the key of the actor whose row is
// actor, made when the row has none and the actor has not departed.
func (f *Federation) PublicKey(ctx context.Context, actor int64) (ActorPublicKey, error) {
	return f.publicOf(ctx, f.rowFinder(actor))
}

// siteFinder finds, and when it is not there yet makes the row of, the
// site's own actor.
func (f *Federation) siteFinder() actorFinder { return siteActorFinder() }

// siteActorFinder is siteFinder, for a caller with no Federation.
func siteActorFinder() actorFinder {
	return actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorByPublicID(ctx, siteActorID)
		},
		insert: func(context.Context, *storedb.Queries) (storedb.InsertLocalActorParams, error) {
			return storedb.InsertLocalActorParams{PublicID: siteActorID}, nil
		},
	}
}

// rowFinder finds the row actor, and makes none.
func (f *Federation) rowFinder(actor int64) actorFinder { return rowActorFinder(actor) }

// rowActorFinder is rowFinder, for a caller with no Federation.
func rowActorFinder(actor int64) actorFinder {
	return actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorByID(ctx, actor)
		},
	}
}

// blogFinder finds, and when it is not there yet makes the row of, the
// actor of the blog b.
func (f *Federation) blogFinder(b blog.ID) actorFinder { return blogActorFinder(b) }

// blogActorFinder is blogFinder, for a caller with no Federation.
func blogActorFinder(b blog.ID) actorFinder {
	return actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorOfBlog(ctx, sql.NullInt64{Int64: int64(b), Valid: true})
		},
		insert: func(ctx context.Context, q *storedb.Queries) (storedb.InsertLocalActorParams, error) {
			row, err := q.FederationBlogByID(ctx, int64(b))
			if errors.Is(err, sql.ErrNoRows) {
				return storedb.InsertLocalActorParams{}, ErrNotOnFediverse
			}
			if err != nil {
				return storedb.InsertLocalActorParams{}, fmt.Errorf("the blog cannot be read from the database: %w", err)
			}
			return storedb.InsertLocalActorParams{
				PublicID: row.PublicID, BlogID: sql.NullInt64{Int64: int64(b), Valid: true},
			}, nil
		},
	}
}

// actorFinder is how one actor's row is found, and, for an actor whose row
// may not exist yet, made: insert gives the row's columns, or an error
// when there is nothing to make it from. A nil insert makes no row.
type actorFinder struct {
	find   func(context.Context, *storedb.Queries) (storedb.LocalActor, error)
	insert func(context.Context, *storedb.Queries) (storedb.InsertLocalActorParams, error)
}

// keyOf returns the key of the actor a names, with its private half
// opened for signing.
func (f *Federation) keyOf(ctx context.Context, a actorFinder) (ActorKey, error) {
	row, made, err := f.ensureKey(ctx, a)
	if err != nil {
		return ActorKey{}, err
	}
	if made != nil {
		return f.build(row, made)
	}
	return f.open(row)
}

// publicOf returns the public half of the key of the actor a names, and
// never opens the private half.
func (f *Federation) publicOf(ctx context.Context, a actorFinder) (ActorPublicKey, error) {
	row, _, err := f.ensureKey(ctx, a)
	if err != nil {
		return ActorPublicKey{}, err
	}
	keyID, err := f.keyIDOf(row)
	if err != nil {
		return ActorPublicKey{}, err
	}
	return ActorPublicKey{ID: row.ID, KeyID: keyID, PEM: row.PublicKey.String}, nil
}

// ensureKey returns the row of the actor a names with its key in it,
// making the key when there is none, and the private key too when this
// call made it, nil when it was there. A key that is there is read with no
// write at all. Otherwise the keyless row is made in one short write
// transaction, which gives the row ID the key is sealed for; the key is
// made with no transaction open, so that no other write waits for it; and
// a second short write transaction stores it where there is none yet. Two
// requests at once may each make a key, but the store keeps the first, and
// the other takes it.
func (f *Federation) ensureKey(ctx context.Context, a actorFinder) (storedb.LocalActor, *rsa.PrivateKey, error) {
	if err := f.Made(); err != nil {
		return storedb.LocalActor{}, nil, err
	}
	if f.addrsErr != nil {
		return storedb.LocalActor{}, nil, fmt.Errorf("the site has no address its actors can be at: %w", f.addrsErr)
	}
	row, err := a.find(ctx, f.store.Queries())
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return storedb.LocalActor{}, nil, fmt.Errorf("an actor cannot be read from the database: %w", err)
	case row.PublicKey.Valid:
		return row, nil, nil
	}
	err = inTx(ctx, f.store, func(q *storedb.Queries, _ *opLog) (err error) {
		row, err = f.ensureRow(ctx, q, a)
		return err
	})
	if err != nil {
		return storedb.LocalActor{}, nil, err
	}
	if row.PublicKey.Valid {
		return row, nil, nil
	}
	if row.DepartedAt.Valid {
		return storedb.LocalActor{}, nil, ErrActorGone
	}
	pair, err := f.makePair(row.ID)
	if err != nil {
		return storedb.LocalActor{}, nil, err
	}
	return f.ensureKeyStored(ctx, row, pair)
}

// ensureKeyStored stores pair as the key of the actor row, in a short
// write transaction, where it holds none yet, and returns the row with
// its key, and the private key when this call stored it. When another
// request stored its key first, it returns the row with that one, or
// ErrActorGone when the row holds no key by then.
func (f *Federation) ensureKeyStored(ctx context.Context, row storedb.LocalActor, pair keyPair,
) (storedb.LocalActor, *rsa.PrivateKey, error) {
	var won bool
	err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		n, err := q.SetLocalActorKey(ctx, storedb.SetLocalActorKeyParams{
			PublicKey: sql.NullString{String: pair.pem, Valid: true}, PrivateKey: pair.sealed, ID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("an actor's key cannot be saved in the database: %w", err)
		}
		if n == 1 {
			won = true
			row.PublicKey, row.PrivateKey = sql.NullString{String: pair.pem, Valid: true}, pair.sealed
			f.tellMade(ops, row.PublicID)
			return nil
		}
		// Another request stored its key first: take that one.
		row, err = q.LocalActorByID(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("an actor cannot be read from the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return storedb.LocalActor{}, nil, err
	}
	if won {
		return row, pair.private, nil
	}
	if !row.PublicKey.Valid {
		return storedb.LocalActor{}, nil, ErrActorGone
	}
	return row, nil, nil
}

// ensureRow finds the actor's row in the write transaction q runs in,
// making it, with no key, when it is not there and a can make it.
func (f *Federation) ensureRow(ctx context.Context, q *storedb.Queries, a actorFinder) (storedb.LocalActor, error) {
	return ensureActorRow(ctx, q, a, f.clock())
}

// ensureActorRow is ensureRow, for a caller with no Federation: a row it
// makes is made at now.
func ensureActorRow(ctx context.Context, q *storedb.Queries, a actorFinder, now time.Time) (storedb.LocalActor, error) {
	row, err := a.find(ctx, q)
	if err == nil {
		return row, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return storedb.LocalActor{}, fmt.Errorf("an actor cannot be read from the database: %w", err)
	}
	if a.insert == nil {
		return storedb.LocalActor{}, ErrActorGone
	}
	params, err := a.insert(ctx, q)
	if err != nil {
		return storedb.LocalActor{}, err
	}
	params.MadeAt = now.UnixMilli()
	if _, err := q.InsertLocalActor(ctx, params); err != nil {
		return storedb.LocalActor{}, fmt.Errorf("an actor cannot be saved in the database: %w", err)
	}
	row, err = a.find(ctx, q)
	if err != nil {
		return storedb.LocalActor{}, fmt.Errorf("an actor cannot be read from the database: %w", err)
	}
	return row, nil
}

// keyPair is a new key: the private half, its public half as PEM, and the
// private half sealed for the row it is kept in.
type keyPair struct {
	private *rsa.PrivateKey
	pem     string
	sealed  []byte
}

// makePair makes a key, of federationKeyBits bits unless the Federation
// was given a maker (Go's RSA generation reads crypto/rand whatever
// reader it is given), sealed with the keyring for the actor row id. It
// takes no transaction: the making takes the time it takes. The key
// is kept as its PKCS #8 encoding, which is cleared as soon as it is
// sealed.
func (f *Federation) makePair(id int64) (keyPair, error) {
	private, err := f.newKey()
	if err != nil {
		return keyPair{}, fmt.Errorf("a key for an actor cannot be made: %w", err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		return keyPair{}, fmt.Errorf("a key for an actor cannot be written: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return keyPair{}, fmt.Errorf("a key for an actor cannot be written: %w", err)
	}
	defer clear(der)
	sealed, err := f.keys.Seal(der, FederationKeyField().Assoc(id))
	if err != nil {
		return keyPair{}, fmt.Errorf("a key for an actor cannot be sealed: %w", err)
	}
	return keyPair{
		private: private, pem: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})), sealed: sealed,
	}, nil
}

// open opens the private key of the row, which holds one, and builds its
// ActorKey. A key that does not open is an error saying to restore the
// database with its main key.
func (f *Federation) open(row storedb.LocalActor) (ActorKey, error) {
	der, err := f.keys.Open(row.PrivateKey, FederationKeyField().Assoc(row.ID))
	if err != nil {
		return ActorKey{}, fmt.Errorf("an actor's key cannot be opened, %s: %w", restoreAdvice, err)
	}
	defer clear(der)
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return ActorKey{}, fmt.Errorf("an actor's key in the database cannot be read, %s: %w", restoreAdvice, err)
	}
	private, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return ActorKey{}, fmt.Errorf("an actor's key in the database is not an RSA key, %s", restoreAdvice)
	}
	return f.build(row, private)
}

// keyIDOf returns the address the public half of the row's key is served
// at.
func (f *Federation) keyIDOf(row storedb.LocalActor) (string, error) {
	if row.PublicID == siteActorID {
		return f.addrs.SiteKey(), nil
	}
	id, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		return "", errors.New("an actor's public ID in the database is not one this Pisati writes")
	}
	return f.addrs.Key(id), nil
}

// build returns the ActorKey of the row, which holds private.
func (f *Federation) build(row storedb.LocalActor, private *rsa.PrivateKey) (ActorKey, error) {
	keyID, err := f.keyIDOf(row)
	if err != nil {
		return ActorKey{}, err
	}
	return ActorKey{ID: row.ID, KeyID: keyID, PEM: row.PublicKey.String, Signer: httpsig.Key{ID: keyID, Private: private}}, nil
}

// tellMade tells the operator's log, once the transaction has committed,
// that the key of the actor public was made.
func (f *Federation) tellMade(ops *opLog, public string) {
	ops.add(func(ctx context.Context) {
		f.log.InfoContext(ctx, keyMade, "actor", public)
	})
}

// RotateKey gives the actor of the blog b a new key, in place of its old
// one, made when it had none. A blog that does not exist, or that
// federation's rule keeps off the fediverse, is refused with
// ErrNotOnFediverse, and keeps its key. The actor's Update, made when the
// key is stored, is queued through j in the same transaction, so that its
// followers' servers learn the new key (queueActorUpdate).
func (f *Federation) RotateKey(ctx context.Context, j Jobs, b blog.ID) error {
	if err := f.Made(); err != nil {
		return err
	}
	if j == nil {
		return fmt.Errorf("app.Federation.RotateKey was given no Jobs, %s", bug)
	}
	tell := func(ctx context.Context, tx *sql.Tx, q *storedb.Queries, now time.Time) error {
		return queueActorUpdate(ctx, tx, q, j, b, now)
	}
	return f.rotate(ctx, f.blogFinder(b), tell, func(ctx context.Context, q *storedb.Queries) error {
		row, err := q.FederationBlogByID(ctx, int64(b))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotOnFediverse
		}
		if err != nil {
			return fmt.Errorf("the blog cannot be read from the database: %w", err)
		}
		on, err := federatesIn(ctx, q, row.Visibility, row.State, row.Standing)
		if err != nil {
			return err
		}
		if !on {
			return ErrNotOnFediverse
		}
		return nil
	})
}

// RotateSiteKey gives the site's own actor a new key, made when it had
// none.
func (f *Federation) RotateSiteKey(ctx context.Context) error {
	if err := f.Made(); err != nil {
		return err
	}
	return f.rotate(ctx, f.siteFinder(), nil, func(context.Context, *storedb.Queries) error { return nil })
}

// rotate replaces the key of the actor a names with a new one, after
// allow has agreed. The new key is made with no transaction open: the
// actor's row is made in a short write transaction first, for the ID the
// key is sealed for, and the key is stored in a second one, which finds
// the row as it was. A row that holds another key by then was changed by
// someone else, who was first: this key is dropped, and theirs stands.
// tell, when not nil, runs in the second transaction once the key is
// stored, with the time it was, to queue what the new key sends.
func (f *Federation) rotate(ctx context.Context, a actorFinder,
	tell func(context.Context, *sql.Tx, *storedb.Queries, time.Time) error,
	allow func(context.Context, *storedb.Queries) error,
) error {
	if f.addrsErr != nil {
		return fmt.Errorf("the site has no address its actors can be at: %w", f.addrsErr)
	}
	var row storedb.LocalActor
	err := inTx(ctx, f.store, func(q *storedb.Queries, _ *opLog) (err error) {
		if err := allow(ctx, q); err != nil {
			return err
		}
		if row, err = f.ensureRow(ctx, q, a); err != nil {
			return err
		}
		if row.DepartedAt.Valid {
			return ErrActorGone
		}
		return nil
	})
	if err != nil {
		return err
	}
	pair, err := f.makePair(row.ID)
	if err != nil {
		return err
	}
	return inSQLTx(ctx, f.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		if err := allow(ctx, q); err != nil {
			return err
		}
		cur, err := q.LocalActorByID(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("an actor cannot be read from the database: %w", err)
		}
		if cur.DepartedAt.Valid {
			return ErrActorGone
		}
		if cur.PublicKey != row.PublicKey {
			return nil
		}
		now := f.clock()
		if err := rotateKeySaved(ctx, q, row, pair, now); err != nil {
			return err
		}
		if tell != nil {
			if err := tell(ctx, tx, q, now); err != nil {
				return err
			}
		}
		f.tellMade(ops, row.PublicID)
		return nil
	})
}

// rotateKeySaved saves pair, through q, as the new key of the actor row,
// rotated at now, or as its first key when it held none.
func rotateKeySaved(ctx context.Context, q *storedb.Queries, row storedb.LocalActor, pair keyPair, now time.Time) error {
	public := sql.NullString{String: pair.pem, Valid: true}
	var n int64
	var err error
	if row.PublicKey.Valid {
		n, err = q.RotateLocalActorKey(ctx, storedb.RotateLocalActorKeyParams{
			PublicKey: public, PrivateKey: pair.sealed, RotatedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
			ID: row.ID,
		})
	} else {
		// The actor held no key yet: this one is its first.
		n, err = q.SetLocalActorKey(ctx, storedb.SetLocalActorKeyParams{
			PublicKey: public, PrivateKey: pair.sealed, ID: row.ID,
		})
	}
	if err != nil {
		return fmt.Errorf("an actor's key cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("an actor's key cannot be saved in the database: %w", errNoRowChanged)
	}
	return nil
}

// errNoRowChanged is a statement that changed no row where one must.
var errNoRowChanged = errors.New("the statement changed no row")
