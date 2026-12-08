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

	"github.com/divbast/pisati/internal/activitypub/httpsig"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/store/storedb"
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

// SiteKey returns the key of the site's own actor, made when it is first
// needed.
func (f *Federation) SiteKey(ctx context.Context) (ActorKey, error) {
	return f.keyOf(ctx, actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorByPublicID(ctx, siteActorID)
		},
		insert: func(context.Context, *storedb.Queries) (storedb.InsertLocalActorParams, error) {
			return storedb.InsertLocalActorParams{PublicID: siteActorID}, nil
		},
	})
}

// BlogKey returns the key of the actor of the blog b, made when it is
// first needed. A blog that does not exist has none: ErrNotOnFediverse.
func (f *Federation) BlogKey(ctx context.Context, b blog.ID) (ActorKey, error) {
	return f.keyOf(ctx, f.blogFinder(b))
}

// blogFinder finds, and when it is not there yet makes the row of, the
// actor of the blog b.
func (f *Federation) blogFinder(b blog.ID) actorFinder {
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

// ActorKey returns the key of the actor whose row is actor, made when the
// row has none and the actor has not departed. A delivery signs by the
// row, as a departed blog's row, which holds its key until its last
// activity is sent, has no blog.
func (f *Federation) ActorKey(ctx context.Context, actor int64) (ActorKey, error) {
	return f.keyOf(ctx, actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorByID(ctx, actor)
		},
	})
}

// actorFinder is how one actor's row is found, and, for an actor whose row
// may not exist yet, made: insert gives the row's columns, or an error
// when there is nothing to make it from. A nil insert makes no row.
type actorFinder struct {
	find   func(context.Context, *storedb.Queries) (storedb.LocalActor, error)
	insert func(context.Context, *storedb.Queries) (storedb.InsertLocalActorParams, error)
}

// keyOf returns the key of the actor a names. A key that is there is read
// with no write at all; otherwise the row is found again in a write
// transaction, and its key made there, so that two requests at once make
// one.
func (f *Federation) keyOf(ctx context.Context, a actorFinder) (ActorKey, error) {
	if err := f.Made(); err != nil {
		return ActorKey{}, err
	}
	if f.addrsErr != nil {
		return ActorKey{}, fmt.Errorf("the site has no address its actors can be at: %w", f.addrsErr)
	}
	row, err := a.find(ctx, f.store.Queries())
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return ActorKey{}, fmt.Errorf("an actor cannot be read from the database: %w", err)
	case row.PublicKey.Valid:
		return f.open(row)
	}
	var key ActorKey
	err = inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := f.ensureRow(ctx, q, a)
		if err != nil {
			return err
		}
		if row.PublicKey.Valid {
			key, err = f.open(row)
			return err
		}
		if row.DepartedAt.Valid {
			return ErrActorGone
		}
		pair, err := f.makePair(row.ID)
		if err != nil {
			return err
		}
		n, err := q.SetLocalActorKey(ctx, storedb.SetLocalActorKeyParams{
			PublicKey: sql.NullString{String: pair.pem, Valid: true}, PrivateKey: pair.sealed, ID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("an actor's key cannot be saved in the database: %w", err)
		}
		if n != 1 {
			return errors.New("an actor's key cannot be saved, as another change took the row, which write " +
				"transactions that run one after the other do not allow, " + bug)
		}
		row.PublicKey, row.PrivateKey = sql.NullString{String: pair.pem, Valid: true}, pair.sealed
		f.tellMade(ops, row.PublicID)
		key, err = f.build(row, pair.private)
		return err
	})
	if err != nil {
		return ActorKey{}, err
	}
	return key, nil
}

// ensureRow finds the actor's row in the write transaction q runs in,
// making it, with no key, when it is not there and a can make it.
func (f *Federation) ensureRow(ctx context.Context, q *storedb.Queries, a actorFinder) (storedb.LocalActor, error) {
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
	params.MadeAt = f.clock().UnixMilli()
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

// makePair makes a key of federationKeyBits bits, with the Federation's
// random source, sealed with the keyring for the actor row id. The key
// is kept as its PKCS #8 encoding, which is cleared as soon as it is
// sealed.
func (f *Federation) makePair(id int64) (keyPair, error) {
	private, err := rsa.GenerateKey(f.rnd, federationKeyBits)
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

// build returns the ActorKey of the row, which holds private.
func (f *Federation) build(row storedb.LocalActor, private *rsa.PrivateKey) (ActorKey, error) {
	keyID := f.addrs.SiteKey()
	if row.PublicID != siteActorID {
		id, ok := account.ParsePublicID(row.PublicID)
		if !ok {
			return ActorKey{}, errors.New("an actor's public ID in the database is not one this Pisati writes")
		}
		keyID = f.addrs.Key(id)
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
// ErrNotOnFediverse, and keeps its key. The blog's actor Update, which
// tells its followers' servers, is queued where the blog's other
// activities are.
func (f *Federation) RotateKey(ctx context.Context, b blog.ID) error {
	if err := f.Made(); err != nil {
		return err
	}
	return f.rotate(ctx, f.blogFinder(b), func(ctx context.Context, q *storedb.Queries) error {
		row, err := q.FederationBlogByID(ctx, int64(b))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotOnFediverse
		}
		if err != nil {
			return fmt.Errorf("the blog cannot be read from the database: %w", err)
		}
		on, err := federatesIn(ctx, q, row.Visibility, row.State)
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
	return f.rotate(ctx, actorFinder{
		find: func(ctx context.Context, q *storedb.Queries) (storedb.LocalActor, error) {
			return q.LocalActorByPublicID(ctx, siteActorID)
		},
		insert: func(context.Context, *storedb.Queries) (storedb.InsertLocalActorParams, error) {
			return storedb.InsertLocalActorParams{PublicID: siteActorID}, nil
		},
	}, func(context.Context, *storedb.Queries) error { return nil })
}

// rotate replaces the key of the actor a names with a new one, in one
// write transaction, after allow, run in it, has agreed.
func (f *Federation) rotate(ctx context.Context, a actorFinder, allow func(context.Context, *storedb.Queries) error) error {
	if f.addrsErr != nil {
		return fmt.Errorf("the site has no address its actors can be at: %w", f.addrsErr)
	}
	return inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		if err := allow(ctx, q); err != nil {
			return err
		}
		row, err := f.ensureRow(ctx, q, a)
		if err != nil {
			return err
		}
		if row.DepartedAt.Valid {
			return ErrActorGone
		}
		pair, err := f.makePair(row.ID)
		if err != nil {
			return err
		}
		public := sql.NullString{String: pair.pem, Valid: true}
		n, err := q.RotateLocalActorKey(ctx, storedb.RotateLocalActorKeyParams{
			PublicKey: public, PrivateKey: pair.sealed, RotatedAt: sql.NullInt64{Int64: f.clock().UnixMilli(), Valid: true},
			ID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("an actor's key cannot be saved in the database: %w", err)
		}
		if n == 0 {
			// The actor held no key yet: this one is its first.
			if n, err = q.SetLocalActorKey(ctx, storedb.SetLocalActorKeyParams{
				PublicKey: public, PrivateKey: pair.sealed, ID: row.ID,
			}); err != nil || n != 1 {
				return fmt.Errorf("an actor's key cannot be saved in the database: %w", errors.Join(err, errNoRowChanged))
			}
		}
		f.tellMade(ops, row.PublicID)
		return nil
	})
}

// errNoRowChanged is a statement that changed no row where one must.
var errNoRowChanged = errors.New("the statement changed no row")
