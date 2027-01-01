// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// RemoteActor is an account on another server, as Pisati holds it: its row,
// the address of its actor, its server's host, its handle (user@host, the
// actor's preferredUsername at the host of its address), and its inboxes.
// SharedInbox is the zero IRI when the account's server offers none.
type RemoteActor struct {
	ID          int64
	IRI         activitypub.IRI
	Host        string
	Handle      string
	Inbox       activitypub.IRI
	SharedInbox activitypub.IRI
}

// remoteRow is a row of remote_actors, as each query that reads one
// returns it.
type remoteRow struct {
	ID          int64
	Iri         string
	Host        string
	Handle      string
	Inbox       string
	SharedInbox sql.NullString
	KeyID       string
	PublicKey   string
	FetchedAt   int64
	Refetch     int64
	UsedAt      int64
}

// fresh reports whether the row's key may still be used at now: it was
// fetched less than remoteKeyLifetime ago, not in the future, and nothing
// marked it to be fetched again.
func (r remoteRow) fresh(now time.Time) bool {
	age := now.Sub(time.UnixMilli(r.FetchedAt))
	return r.Refetch == 0 && age >= 0 && age < remoteKeyLifetime
}

// actor returns the row as a RemoteActor. A row this Pisati did not write
// is an error.
func (r remoteRow) actor() (RemoteActor, error) {
	bad := errors.New("a remote account in the database is not one this Pisati writes")
	iri, err := activitypub.ParseIRI(r.Iri)
	if err != nil {
		return RemoteActor{}, bad
	}
	inbox, err := activitypub.ParseIRI(r.Inbox)
	if err != nil {
		return RemoteActor{}, bad
	}
	out := RemoteActor{ID: r.ID, IRI: iri, Host: r.Host, Handle: r.Handle, Inbox: inbox}
	if r.SharedInbox.Valid {
		if out.SharedInbox, err = activitypub.ParseIRI(r.SharedInbox.String); err != nil {
			return RemoteActor{}, bad
		}
	}
	return out, nil
}

// remoteByIRI returns the row of the account whose address is iri, and
// false when there is none.
func remoteByIRI(ctx context.Context, q *storedb.Queries, iri string) (remoteRow, bool, error) {
	row, err := q.RemoteActorByIRI(ctx, iri)
	if errors.Is(err, sql.ErrNoRows) {
		return remoteRow{}, false, nil
	}
	if err != nil {
		return remoteRow{}, false, fmt.Errorf("a remote account cannot be read from the database: %w", err)
	}
	return remoteRow(row), true, nil
}

// remoteByKeyID returns the row of the account whose key's address is
// keyID, and false when there is none.
func remoteByKeyID(ctx context.Context, q *storedb.Queries, keyID string) (remoteRow, bool, error) {
	row, err := q.RemoteActorByKeyID(ctx, keyID)
	if errors.Is(err, sql.ErrNoRows) {
		return remoteRow{}, false, nil
	}
	if err != nil {
		return remoteRow{}, false, fmt.Errorf("a remote account cannot be read from the database: %w", err)
	}
	return remoteRow(row), true, nil
}

// fetchedActor is an actor document whose key was checked: it is RSA of
// the accepted sizes, and the actor names itself its owner. proven says
// whether the key is the actor's own: at a fragment of the actor's
// address, or proved at its own address as Key does.
type fetchedActor struct {
	doc    *activitypub.Actor
	proven bool
}

// unprovenKeyPrefix begins the key_id of an account whose key was not
// proven, which no https key ID can equal, so that Key never finds the
// row by a key ID and proves the key at its own address first. The rest
// is a digest of the account's address, as key_id is unique.
const unprovenKeyPrefix = "unproven:"

// unprovenKeyID returns the key_id of the account at iri whose key was
// not proven.
func unprovenKeyID(iri activitypub.IRI) string {
	sum := sha256.Sum256([]byte(iri.String()))
	return unprovenKeyPrefix + hex.EncodeToString(sum[:])
}

// saveRemote stores a, fetched at now, as the account at its address, or
// replaces what is held of it, and returns it. It refuses, with an error
// wrapping ErrRemoteInvalid, an actor whose host is not a name (an IPv6
// literal among them), whose key, inbox or shared inbox is on another
// origin than the actor, or whose handle is not one; and an actor whose key
// another account holds, as only one account may hold a key. A key that is
// not proven is not stored, so that it is neither used nor taken from the
// account that owns it: the row holds unprovenKeyID and no key.
func (f *Fetcher) saveRemote(ctx context.Context, a fetchedActor, now time.Time) (RemoteActor, error) {
	doc := a.doc
	host := doc.ID.Host()
	hostKey, ok := federation.HostKey(host)
	if !ok {
		return RemoteActor{}, invalid(host, "names its account by an address whose host is not a name")
	}
	switch {
	case !doc.PublicKey.ID.SameOrigin(doc.ID):
		return RemoteActor{}, invalid(host, "names a key on another server than its account")
	case doc.Inbox == (activitypub.IRI{}):
		return RemoteActor{}, invalid(host, "names no inbox for its account")
	case !doc.Inbox.SameOrigin(doc.ID):
		return RemoteActor{}, invalid(host, "names an inbox on another server than its account")
	case doc.SharedInbox != (activitypub.IRI{}) && !doc.SharedInbox.SameOrigin(doc.ID):
		return RemoteActor{}, invalid(host, "names a shared inbox on another server than its account")
	}
	handle, err := webfinger.ParseHandle(doc.PreferredUsername + "@" + host)
	if err != nil {
		return RemoteActor{}, invalid(host, "names its account by a user name that is not one")
	}
	shared := sql.NullString{String: doc.SharedInbox.String(), Valid: doc.SharedInbox != (activitypub.IRI{})}
	keyID, pem := doc.PublicKey.ID.String(), doc.PublicKey.PEM
	if !a.proven {
		keyID, pem = unprovenKeyID(doc.ID), ""
	}
	var id int64
	err = f.store.InTx(ctx, func(q *storedb.Queries) error {
		held, ok, err := remoteByKeyID(ctx, q, keyID)
		if err != nil {
			return err
		}
		if ok && held.Iri != doc.ID.String() {
			return invalid(host, "names a key that another of its accounts holds")
		}
		id, err = q.UpsertRemoteActor(ctx, storedb.UpsertRemoteActorParams{
			Iri: doc.ID.String(), Host: host, HostKey: hostKey, Handle: handle.String(), Inbox: doc.Inbox.String(),
			SharedInbox: shared, KeyID: keyID, PublicKey: pem, FetchedAt: now.UnixMilli(),
		})
		if err != nil {
			return fmt.Errorf("a remote account cannot be saved in the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return RemoteActor{}, err
	}
	return RemoteActor{
		ID: id, IRI: doc.ID, Host: host, Handle: handle.String(), Inbox: doc.Inbox, SharedInbox: doc.SharedInbox,
	}, nil
}
