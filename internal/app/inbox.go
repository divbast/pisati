// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// InboxAnswer is how the inbox answers an activity another server
// posted. The web gives each its status: InboxAccepted 202 with an empty
// body, InboxUnsupported 415, InboxMalformed 400, InboxForbidden 403,
// InboxUnauthorized 401, InboxUnavailable 503 with Retry-After,
// InboxTooMany 429 with Retry-After, and InboxMissing the answer of a
// route that is not there. A body past the
// limit is the route's to refuse, before Receive.
//
//sumtype:decl
type InboxAnswer interface{ inboxAnswer() }

// InboxAccepted is an activity taken: carried out, or dropped. The answer
// is the same either way, and for every blog, so that it never tells
// whether a blog is there or hidden.
type InboxAccepted struct{}

// InboxUnsupported is a body whose Content-Type is not an ActivityPub
// one.
type InboxUnsupported struct{}

// InboxMalformed is a body that is not an ActivityPub document.
type InboxMalformed struct{}

// InboxForbidden is an activity from a server the site's lists do not
// admit: the server of the signature's key, or of the activity's actor.
// Senders do not try again.
type InboxForbidden struct{}

// InboxUnauthorized is an activity that is not signed, whose signature
// fails, or whose actor is not the account that signed it. A sender may
// try again with another scheme.
type InboxUnauthorized struct{}

// InboxUnavailable is an activity whose key cannot be fetched now, for a
// reason that may pass, or whose account was deleted while it was
// received. RetryAfter is when to try again.
type InboxUnavailable struct {
	RetryAfter time.Duration
}

// InboxMissing is any request while federation is off: it is answered
// as one to a route that is not there.
type InboxMissing struct{}

// InboxTooMany is an activity, signed by a key that verified, from a
// server that has sent more than its limit allows. RetryAfter is when to
// try again. Nothing of it was carried out.
type InboxTooMany struct {
	RetryAfter time.Duration
}

// HostAdmit says whether the server at host, whose key verified a
// signature, may have one more activity taken now; when not, it returns
// how long to wait. Receive asks it only once a signature verified, so
// that a request whose signature fails, or names another server's key,
// never spends that server's limit.
type HostAdmit func(host string) (wait time.Duration, ok bool)

func (InboxAccepted) inboxAnswer()     {}
func (InboxUnsupported) inboxAnswer()  {}
func (InboxMalformed) inboxAnswer()    {}
func (InboxForbidden) inboxAnswer()    {}
func (InboxUnauthorized) inboxAnswer() {}
func (InboxUnavailable) inboxAnswer()  {}
func (InboxMissing) inboxAnswer()      {}
func (InboxTooMany) inboxAnswer()      {}

// InboxDeps is what NewInbox builds an Inbox from, each required: the
// store its transactions run in; the site's Federation, whose settings and
// lists decide whom it hears; the Verifier of signatures; Jobs, through
// which the answers it sends are queued; Clock; Rand, which must be safe
// for concurrent use, as crypto/rand's Reader is, and from which a new
// follower's public ID is drawn; Log, the operator's log; Addresses,
// the site's own; and Reports, which stores the reports other servers
// send.
type InboxDeps struct {
	Store      *store.Store
	Federation *Federation
	Verifier   *Verifier
	Jobs       Jobs
	Clock      func() time.Time
	Rand       io.Reader
	Log        *slog.Logger
	Addresses  federation.Addresses
	Reports    *Reports
}

// Inbox receives the activities other servers post to the site's inboxes.
// Its methods are safe for concurrent use. The zero Inbox receives
// nothing: Receive returns an error.
type Inbox struct {
	store   *store.Store
	fed     *Federation
	ver     *Verifier
	jobs    Jobs
	clock   func() time.Time
	rnd     io.Reader
	log     *slog.Logger
	addrs   federation.Addresses
	reports *Reports
}

// NewInbox returns the Inbox deps describe, or an error naming each
// dependency that is missing.
func NewInbox(deps InboxDeps) (*Inbox, error) {
	var errs []error
	if deps.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewInbox was given a store that store.Open did not return, "+bug))
	}
	if deps.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewInbox was given no federation, "+bug))
	}
	if deps.Verifier.made() != nil {
		errs = append(errs, errors.New("app.NewInbox was given no verifier, "+bug))
	}
	if deps.Jobs == nil {
		errs = append(errs, errors.New("app.NewInbox was given no jobs, "+bug))
	}
	if deps.Clock == nil {
		errs = append(errs, errors.New("app.NewInbox was given no clock, "+bug))
	}
	if deps.Rand == nil {
		errs = append(errs, errors.New("app.NewInbox was given no random source, "+bug))
	}
	if deps.Log == nil {
		errs = append(errs, errors.New("app.NewInbox was given no logger, "+bug))
	}
	if deps.Addresses == (federation.Addresses{}) {
		errs = append(errs, errors.New("app.NewInbox was given no addresses, "+bug))
	}
	if deps.Reports.Made() != nil {
		errs = append(errs, errors.New("app.NewInbox was given no reports, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Inbox{
		store: deps.Store, fed: deps.Federation, ver: deps.Verifier, jobs: deps.Jobs, clock: deps.Clock, rnd: deps.Rand, log: deps.Log,
		addrs: deps.Addresses, reports: deps.Reports,
	}, nil
}

// Receive takes the activity body that r posted to one of the site's
// inboxes, and answers it. The inbox r names does not matter: an activity
// is about what it names, so every blog's inbox, hidden, missing or not,
// and the shared inbox answer alike. It runs, in order:
//
//   - federation off: InboxMissing, for every request, before anything of
//     r is read;
//   - a Content-Type that is not an ActivityPub one: InboxUnsupported;
//   - a body that does not decode strictly: InboxMalformed;
//   - the signature read, and the servers of its key and of the
//     activity's actor admitted by the site's lists: InboxUnauthorized for
//     no signature or one that cannot be read, InboxForbidden for a server
//     that is not admitted;
//   - an activity that can be dropped without a fetch is dropped: one of
//     no type acted on, or about nothing of this site's, and a Delete or
//     an Update an account sends of itself when the site holds nothing of
//     it;
//   - the key fetched, or taken from the cache, and the signature checked:
//     InboxUnavailable when the key cannot be fetched now, InboxUnauthorized
//     when the signature fails or its key's owner is not the activity's
//     actor. A key whose address answers 410 is an account that is gone:
//     its Delete of itself is carried out, and anything else from it
//     dropped;
//   - the server of the key that verified, admitted by admit, which a nil
//     admit always does: InboxTooMany when it is not;
//   - federation's decision, carried out in one transaction.
//
// Every activity it takes, carried out or dropped, is InboxAccepted. An
// error is the server's fault, never the sender's.
func (in *Inbox) Receive(ctx context.Context, r *http.Request, body []byte, admit HostAdmit) (InboxAnswer, error) {
	if in == nil || in.clock == nil {
		return nil, errors.New("app.Inbox was used without app.NewInbox, " + bug)
	}
	set, err := in.fed.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if set.Federation != site.On {
		return InboxMissing{}, nil
	}
	doc, refused := inboxDecoded(r, body)
	if refused != nil {
		return refused, nil
	}
	pending, err := in.ver.Parse(ctx, r)
	if answer, ok := parseAnswer(err); ok {
		return answer, nil
	}
	if err != nil {
		return nil, err
	}
	host := pending.KeyHost()
	act, isActivity := doc.(*activitypub.Activity)
	if !isActivity || act == nil {
		in.dropped(ctx, host, "the document is not an activity")
		return InboxAccepted{}, nil
	}
	switch forbidden, err := in.receiveForbidden(ctx, act, set); {
	case err != nil:
		return nil, err
	case forbidden:
		return InboxForbidden{}, nil
	}
	intent := federation.Classify(*act, in.addrs)
	if n, ok := intent.(federation.NotOurs); ok {
		in.dropped(ctx, host, n.Why)
		return InboxAccepted{}, nil
	}
	_, known, err := remoteByIRI(ctx, in.store.Queries(), act.Actor.String())
	if err != nil {
		return nil, err
	}
	if federation.DropsWithoutFetch(*act, known) {
		in.dropped(ctx, host, "the account is not one this site holds")
		return InboxAccepted{}, nil
	}
	return in.receiveSigned(ctx, inboxReceipt{pending: pending, act: *act, intent: intent, host: host, known: known},
		body, admit)
}

// inboxDecoded decodes body, the body of the request r to the inbox, and
// returns the document; or the answer to a body that is not one:
// InboxUnsupported for a type that is not an ActivityPub document's, and
// InboxMalformed for a body that does not decode, which is the sender's,
// answered 400.
func inboxDecoded(r *http.Request, body []byte) (activitypub.Document, InboxAnswer) {
	if !activitypub.IsDocumentType(r.Header.Get("Content-Type")) {
		return nil, InboxUnsupported{}
	}
	doc, err := activitypub.Decode(body, activitypub.InboxLimits())
	if err != nil {
		return nil, InboxMalformed{}
	}
	return doc, nil
}

// receiveForbidden reports whether the lists keep out the server of the
// actor of act, with federation set so. An activity with no actor is
// about no one: Classify drops it later.
func (in *Inbox) receiveForbidden(ctx context.Context, act *activitypub.Activity, set federation.Settings) (bool, error) {
	lists, err := in.fed.Lists(ctx)
	if err != nil {
		return false, err
	}
	return !act.Actor.IsZero() && lists.Admit(act.Actor.Host(), set.Mode) != federation.Admitted, nil
}

// inboxReceipt is an activity Receive has decoded and classified, before
// its signature is checked: the signature's pending check, the activity,
// what federation makes of it, the server of the key that signed it, and
// whether the site holds its actor.
type inboxReceipt struct {
	pending Pending
	act     activitypub.Activity
	intent  federation.Intent
	host    string
	known   bool
}

// receiveSigned checks the signature of the activity rc over body, and
// its actor, admits its server by admit, and carries it out, as Receive's
// last steps.
func (in *Inbox) receiveSigned(ctx context.Context, rc inboxReceipt, body []byte, admit HostAdmit) (InboxAnswer, error) {
	host := rc.host
	verified, err := rc.pending.Check(ctx, body)
	switch {
	case errors.Is(err, ErrKeyGone):
		return InboxAccepted{}, in.gone(ctx, rc.pending, rc.act, rc.intent)
	case errors.Is(err, ErrKeyUnavailable):
		in.log.DebugContext(ctx, "a key of a signature from another server cannot be fetched now", "host", host)
		return InboxUnavailable{RetryAfter: jobs.DefaultOptions().BackoffBase}, nil
	case errors.Is(err, ErrBadSignature):
		in.log.DebugContext(ctx, "a signature from another server fails", "host", host)
		return InboxUnauthorized{}, nil
	case err != nil:
		return nil, err
	}
	if verified.Actor.IRI != rc.act.Actor {
		in.log.DebugContext(ctx, "an activity's actor is not the account that signed it", "host", host)
		return InboxUnauthorized{}, nil
	}
	if admit != nil {
		if wait, ok := admit(host); !ok {
			in.log.DebugContext(ctx, "a server sent more activities than its limit allows", "host", host)
			return InboxTooMany{RetryAfter: wait}, nil
		}
	}
	err = in.carryOut(ctx, received{act: rc.act, actor: verified.Actor.ID, host: host, known: rc.known}, rc.intent)
	if errors.Is(err, errSenderGone) {
		in.log.DebugContext(ctx, "an account of another server was deleted while its activity was received", "host", host)
		return InboxUnavailable{RetryAfter: jobs.DefaultOptions().BackoffBase}, nil
	}
	return InboxAccepted{}, err
}

// parseAnswer returns the answer to err, the Verifier's Parse's, and
// true; or false when err is nil or the server's fault.
func parseAnswer(err error) (InboxAnswer, bool) {
	if _, ok := errors.AsType[*NotAdmittedError](err); ok {
		return InboxForbidden{}, true
	}
	switch {
	case errors.Is(err, ErrFederationOff):
		// Federation went off since Receive read the settings.
		return InboxMissing{}, true
	case errors.Is(err, ErrUnsigned), errors.Is(err, ErrBadSignature):
		return InboxUnauthorized{}, true
	}
	return nil, false
}

// dropped logs that an activity from the server host was dropped, for
// the fixed reason why.
func (in *Inbox) dropped(ctx context.Context, host, why string) {
	in.log.DebugContext(ctx, "an activity from another server was dropped", "host", host, "why", why)
}

// gone carries out act, signed by a key whose address answered 410, when
// it is its account's Delete of itself: the account that owns the key, as
// its address or the account the site holds by it shows. It drops
// anything else.
func (in *Inbox) gone(ctx context.Context, p Pending, act activitypub.Activity, intent federation.Intent) error {
	host := p.KeyHost()
	if _, ok := intent.(federation.AccountGone); !ok {
		in.dropped(ctx, host, "the key of the activity's signature is gone")
		return nil
	}
	owner := p.KeyID().Document() == act.Actor
	if !owner {
		held, ok, err := remoteByKeyID(ctx, in.store.Queries(), p.KeyID().String())
		if err != nil {
			return err
		}
		owner = ok && held.Iri == act.Actor.String()
	}
	if !owner {
		in.dropped(ctx, host, "the gone key is not the deleted account's")
		return nil
	}
	return inSQLTx(ctx, in.store, func(_ *sql.Tx, q *storedb.Queries, _ *opLog) error {
		return in.forget(ctx, q, act.Actor.String())
	})
}
