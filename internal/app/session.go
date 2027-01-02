// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// liveMaxAge is a new session cookie's Max-Age, in seconds: the session's
// absolute lifetime, which it is made with whole.
const liveMaxAge = int(auth.AbsoluteLimit / time.Second)

// SessionsPerAccount is how many live sessions an account may have at
// once: 50, more than any person's browsers. A sign-in past that ends the
// session the account used least recently.
const SessionsPerAccount = 50

// StepUpMark is what Rotate does with a session's step-up, the time of
// its last sign-in that counts as one, which Fresh reads. The zero
// StepUpMark is none, which Rotate refuses.
type StepUpMark uint8

// The step-up marks.
const (
	// StepUpNow records a step-up at the rotation: the user has just
	// signed in again, in a way that counts as one.
	StepUpNow StepUpMark = iota + 1
	// StepUpKept keeps the session's step-up as it is, or its lack of one,
	// as a new ID for a role change does.
	StepUpKept
	// StepUpNone clears the session's step-up, as a recovered session's
	// rotation does.
	StepUpNone
)

// String returns su as the operator's log spells it: now, kept or
// cleared; "" for the zero StepUpMark and any value that is not one of the
// marks.
func (su StepUpMark) String() string {
	switch su {
	case StepUpNow:
		return "now"
	case StepUpKept:
		return "kept"
	case StepUpNone:
		return "cleared"
	}
	return ""
}

// sessionStart is how a session began: by a sign-in of the browser's own,
// or from a one-time link the operator made, whose session ends once it
// has set its account up, so that the browser signs in next, as any other
// does. The zero sessionStart is none.
type sessionStart uint8

// The ways a session begins.
const (
	// startSignIn is a sign-in, or a new account's own enrolment.
	startSignIn sessionStart = iota + 1
	// startLink is a one-time link spent.
	startLink
)

// endReason is why a session ended, as the operator's log says it. The
// zero endReason is none.
type endReason uint8

// The reasons a session ends.
const (
	// endSignedOut is the browser signing itself out.
	endSignedOut endReason = iota + 1
	// endSignedOutEverywhere is every session of the account ended at
	// once.
	endSignedOutEverywhere
	// endTurnedOff is the account turned off.
	endTurnedOff
	// endExpired is a session past its idle or absolute lifetime.
	endExpired
	// endTooMany is a session the account used least recently, ended for
	// a new one past SessionsPerAccount.
	endTooMany
	// endSignedInAgain is the session a browser came with, ended by the
	// browser's new sign-in.
	endSignedInAgain
	// endNeverSetUp is the session of an account swept as never set up.
	endNeverSetUp
	// endAwaitingApproval is the session of an applicant whose account is
	// set up, and waits for an admin to approve it.
	endAwaitingApproval
	// endRevoked is a session signed out from another session of its
	// account, on its sign-in and security page.
	endRevoked
	// endLinkUsed is a session of an account whose one-time link was
	// spent, which starts the one session that may set it up.
	endLinkUsed
	// endReset is a session of an account whose reset link was spent.
	endReset
	// endResetAtOnce is a session of an account the operator reset at
	// once.
	endResetAtOnce
	// endSetUpFromLink is the session a one-time link started, ended once
	// it has set its account up, so that the browser signs in next.
	endSetUpFromLink
	// endDeclined is a session of an applicant whose application was
	// declined, which erases its account.
	endDeclined
	// endResetByMail is a session of an account whose password was reset
	// with a link mailed to its address.
	endResetByMail
)

// String returns r as the operator's log spells it, in a few plain
// words; "" for the zero endReason and any value no constant names.
func (r endReason) String() string {
	switch r {
	case endSignedOut:
		return "signed out"
	case endSignedOutEverywhere:
		return "signed out everywhere"
	case endTurnedOff:
		return "account turned off"
	case endExpired:
		return "expired"
	case endTooMany:
		return "the account had more sessions than it may have"
	case endSignedInAgain:
		return "the browser signed in again"
	case endNeverSetUp:
		return "account never set up"
	case endAwaitingApproval:
		return "account set up, and waiting for an admin to approve it"
	case endRevoked:
		return "signed out from another of the account's sessions"
	case endLinkUsed:
		return "a one-time link of the account was used"
	case endReset:
		return "the account's sign-in was reset with a one-time link"
	case endResetAtOnce:
		return "the account's sign-in was reset at once by the operator"
	case endSetUpFromLink:
		return "set up from a one-time link, so the browser signs in next"
	case endDeclined:
		return "application declined"
	case endResetByMail:
		return "the account's password was reset with an emailed link"
	}
	return ""
}

// The messages the life of a session is logged with, at info level, each
// with the public IDs of the session and of its account, never its ID.
const (
	sessionStarted = "session started"
	sessionRotated = "session given a new ID"
	sessionEnded   = "session ended"
)

// ErrSessionGone is a session that Rotate finds has ended, or has been
// given another ID by another request, since it was loaded: nothing is
// changed, and the ID the request came with no longer names a session.
var ErrSessionGone = errors.New("the session has ended, or another request has given it a new ID, since it was loaded")

// expiresAt returns when a session created at created and last seen at
// lastSeen expires, both in Unix milliseconds: whichever comes first of
// auth.AbsoluteLimit after created and auth.IdleLimit after lastSeen.
// Load decides by auth.Evaluate, and Sweep by this.
func expiresAt(created, lastSeen int64) int64 {
	return min(created+auth.AbsoluteLimit.Milliseconds(), lastSeen+auth.IdleLimit.Milliseconds())
}

// Sessions keeps the sessions of signed-in browsers in the database, each
// of one account and named by a cookie that holds its ID. The ID is an
// auth.Token, 256 bits from the random source, and only its SHA-256 is
// stored. A session lives for auth.IdleLimit after it was last used and
// for auth.AbsoluteLimit at most, as auth.Evaluate decides, and its time
// of last use is written at most once every auth.TouchInterval. It
// records when it first signed in, how it last proved who it is, when it
// last stepped up, the browser and system it signed in from (a coarse
// reading of the User-Agent, never the string), and the account's role
// when it got its ID. An account has at most SessionsPerAccount live
// sessions.
//
// Each cookie it returns is set as every cookie of Pisati's is: HttpOnly,
// SameSite=Lax, Path=/ and no Domain. Served over https, the cookie is
// __Host-sid and Secure; over plain http on localhost, for
// development, it is pisati-sid, without Secure.
//
// It logs the life of each session to its log at info level: started,
// given a new ID, with what became of its step-up, and ended, with why, as
// signed out, signed out everywhere, expired, or one more than an account
// may have, each with the public IDs of the session and its account,
// never the session's ID. What a transaction changed is logged once it
// has committed.
//
// The database remembers the ID hash of each session that ends, and of
// each ID a new one replaces, until a cookie of it can no longer be sent,
// so that Ended tells such a cookie from one Pisati never issued;
// SweepEnded forgets them after that.
//
// Its methods are safe for concurrent use. The zero Sessions has no
// database: its methods return an error.
type Sessions struct {
	store  *store.Store
	clock  func() time.Time
	rnd    io.Reader
	log    *slog.Logger
	cookie cookieSpec
	// ways is how the site lets an account sign in, which a session's
	// account's methods are read under.
	ways SignInWays
}

// NewSessions returns Sessions kept in s, reading the time from clock,
// drawing IDs from rnd, which must be safe for concurrent use, as
// crypto/rand's Reader is, and logging to log what Load does not return
// (see Load). Its cookies are named, and Secure or not, as Sessions
// describes for base's scheme. A session's account holds the sign-in
// methods it has while the site lets an account sign in as ways says.
// It returns an error for a store Open did
// not return, a nil clock, rnd or log, or the zero base.
func NewSessions(s *store.Store, clock func() time.Time, rnd io.Reader, base config.BaseURL, ways SignInWays,
	log *slog.Logger,
) (*Sessions, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewSessions was given a store that store.Open did not return, "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewSessions was given no clock, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.NewSessions was given no random source, "+bug))
	}
	if base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewSessions was given no base URL (the zero BaseURL), "+bug))
	}
	if log == nil {
		errs = append(errs, errors.New("app.NewSessions was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Sessions{store: s, clock: clock, rnd: rnd, log: log, cookie: newCookieSpec(base, sessionStem), ways: ways}, nil
}

// CookieName returns the name of the session cookie: __Host-sid over
// https, and pisati-sid over plain http on localhost. It is "" for the zero
// Sessions.
func (s *Sessions) CookieName() string {
	if s == nil {
		return ""
	}
	return s.cookie.name
}

// Clear returns a cookie that expires the session cookie at once: of the
// same name and attributes, empty and with a MaxAge below 0, which
// net/http sends as Max-Age=0. It touches no database, so it serves for a
// cookie that names no session.
func (s *Sessions) Clear() http.Cookie {
	return s.sessionCookie("", -1)
}

// sessionCookie returns the session cookie with value and maxAge in
// seconds, with the attributes Sessions describes; a cookie of no name
// for the zero Sessions or a nil one.
func (s *Sessions) sessionCookie(value string, maxAge int) http.Cookie {
	if s == nil {
		return cookieSpec{}.cookie(value, maxAge)
	}
	return s.cookie.cookie(value, maxAge)
}

// Made returns nil for Sessions that NewSessions made, and an error for
// any other, the zero Sessions and a nil one among them, whose methods can
// do nothing: as a caller wiring it up checks.
func (s *Sessions) Made() error {
	if s == nil || s.store == nil {
		return errors.New("app.Sessions was used without app.NewSessions, " + bug)
	}
	return nil
}

// Session is a live session, as Load finds it: its account, as the
// database holds it at the load, sign-in methods counted, and how and
// when the session signed in. What it may do is decided from those, as
// they are now: a change to the account applies at the session's next
// request. The zero Session is no session: it has no account, its Scope
// is none, and it is never Fresh.
type Session struct {
	// id is the session's row, and digest its ID's SHA-256 when it was
	// loaded, which Rotate replaces only while it is still the row's.
	id       int64
	digest   auth.Digest
	publicID account.PublicID
	account  account.Account
	method   auth.Method
	roleSeen account.Role
	// agent is the browser and system the session signed in from.
	agent auth.Agent
	// start is how the session began.
	start sessionStart
	// stepUp is the session's last step-up, the zero time when it has
	// none, and created when the session was made.
	stepUp, created time.Time
}

// User returns the user the session is signed in as, or false when it
// has none.
func (s Session) User() (auth.UserID, bool) {
	return s.account.ID, s.account.ID > 0
}

// Account returns the session's account, as Load read it.
func (s Session) Account() account.Account {
	return s.account
}

// Method returns how the session last proved who it is: the method of its
// sign-in, or of its last rotation, as a step-up or a recovery records
// one; the zero Method for the zero Session.
func (s Session) Method() auth.Method {
	return s.method
}

// PublicID returns the public ID that names the session in pages, which
// it keeps for its life; the zero PublicID for the zero Session.
func (s Session) PublicID() account.PublicID {
	return s.publicID
}

// fromLink reports whether a one-time link started the session, so that it
// ends once it has set its account up.
func (s Session) fromLink() bool {
	return s.start == startLink
}

// Agent returns the browser and system the session signed in from, as the
// coarse reading of their User-Agent gave them; the zero Agent for the
// zero Session.
func (s Session) Agent() auth.Agent {
	return s.agent
}

// Scope returns what the session may do: account.Account.Scope of its
// account and method, as Load read them. So a pending or disabled
// account's session is never account.ScopeFull, and nor is a session
// signed in with a password alone.
func (s Session) Scope() account.Scope {
	return s.account.Scope(s.method)
}

// Asker returns who the session reads as: an access.Member for a full
// session of an active account, and an access.Stranger for any other,
// the zero Session, a pending or disabled account's, and one signed in
// with a password alone among them.
func (s Session) Asker() access.Asker {
	if user, ok := s.User(); ok && s.Scope() == account.ScopeFull {
		return access.Member{User: user}
	}
	return access.Stranger{}
}

// Fresh reports whether, at now, the session may do what needs a step-up:
// its last step-up is less than auth.StepUpWindow before now, by
// auth.StepUpFresh, and its method counts as one for its account, by
// account.Account.StepUpCounts. A session that never stepped up is not
// fresh.
func (s Session) Fresh(now time.Time) bool {
	return auth.StepUpFresh(s.stepUp, now) && s.account.StepUpCounts(s.method)
}

// RotateDue reports whether the session's account has another role than
// it had when the session got its ID, as after the operator changed it
// with the CLI: the session is then given a new ID, at its next request.
func (s Session) RotateDue() bool {
	return s.roleSeen != s.account.Role
}

// SessionInfo is a live session as an account's list of its sessions
// shows it: its public ID, the browser and system it signed in from, when
// it was made and when it was last used, each in UTC.
type SessionInfo struct {
	ID                account.PublicID
	Agent             auth.Agent
	Created, LastSeen time.Time
}

// newToken draws a new session ID from the random source, as drawToken
// does.
func (s *Sessions) newToken() (auth.Token, error) {
	return drawToken(s.rnd, "a new session ID")
}

// drawToken draws a new token, what, from rnd, refusing 32 bytes that are
// all zero, which a source that never filled them leaves.
func drawToken(rnd io.Reader, what string) (auth.Token, error) {
	var b [32]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return auth.Token{}, fmt.Errorf("the %d random bytes of %s cannot be read: %w", len(b), what, err)
	}
	t, err := auth.NewToken(b)
	clear(b[:])
	if err != nil {
		return auth.Token{}, fmt.Errorf("every one of the %d random bytes read for %s is zero, which a working random "+
			"source does not give: %w", len(b), what, err)
	}
	return t, nil
}

// Renew starts a new session of the account user, signed in with m from
// agent, and returns its cookie, with Max-Age the session's absolute
// lifetime, as renew does, in a transaction of its own.
func (s *Sessions) Renew(ctx context.Context, user auth.UserID, m auth.Method, agent auth.Agent) (http.Cookie, error) {
	if err := s.Made(); err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err := inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		c, err = s.renew(ctx, q, ops, user, m, StepUpNow, agent, startSignIn)
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// renew starts a new session of the account user, signed in with m from
// agent, begun as how says, inside the transaction q runs in, so that a
// caller signs a session in together with what goes with it. The session
// has a new ID and public ID, and records m, the time as when it first
// signed in, agent, the account's role, and, when su is StepUpNow, a
// step-up at the time when m counts as one for the account; none for
// StepUpNone, as for a factor a recovery set up too recently. It leaves every other session as it is,
// but that it ends those of the account that have expired, and, of its
// live ones, all but the SessionsPerAccount most recently used: a caller
// signing a user in destroys the session the request came with itself, so
// that an ID known before never names the new session. ops gets the
// records of the session started and of each it ended.
//
// An account turned off gets no session: a *ConflictError. A user that is not
// positive, or names no account, an m that is not one of auth's methods,
// or is auth.MethodRecovered, which only Rotate gives a session, an agent
// whose browser or system is not one of auth's, and a how that is none of
// the ways, or startLink for any method but auth.MethodEnrolment, are each
// a bug, and an error; so is a random source that fails.
func (s *Sessions) renew(ctx context.Context, q *storedb.Queries, ops *opLog, user auth.UserID, m auth.Method,
	su StepUpMark, agent auth.Agent, how sessionStart,
) (http.Cookie, error) {
	if err := renewSessionRequestError(user, m, su, agent, how); err != nil {
		return http.Cookie{}, err
	}
	var fromLink int64
	if how == startLink {
		fromLink = 1
	}
	acct, ok, err := accountIn(ctx, q, s.ways, user)
	switch {
	case err != nil:
		return http.Cookie{}, err
	case !ok:
		return http.Cookie{}, fmt.Errorf("app.Sessions.Renew was asked to start a session of the account %d, which does "+
			"not exist, %s", user, bug)
	case acct.State == account.StateDisabled:
		return http.Cookie{}, fmt.Errorf("the account %d is turned off, so no session is started for it: %w", user, &ConflictError{})
	}
	tok, err := s.newToken()
	if err != nil {
		return http.Cookie{}, err
	}
	public, err := s.newSessionPublicID()
	if err != nil {
		return http.Cookie{}, err
	}
	now := s.clock().UnixMilli()
	var stepUp sql.NullInt64
	if su == StepUpNow && acct.StepUpCounts(m) {
		stepUp = sql.NullInt64{Int64: now, Valid: true}
	}
	digest := tok.Digest()
	if err := q.InsertSession(ctx, storedb.InsertSessionParams{
		PublicID:     public.String(),
		IDHash:       digest[:],
		UserID:       int64(user),
		Method:       m.String(),
		RoleSeen:     acct.Role.String(),
		AgentBrowser: agent.Browser.String(),
		AgentSystem:  agent.System.String(),
		FromLink:     fromLink,
		SignedInAt:   now,
		StepUpAt:     stepUp,
		CreatedAt:    now,
		LastSeenAt:   now,
		ExpiresAt:    expiresAt(now, now),
	}); err != nil {
		return http.Cookie{}, fmt.Errorf("the new session cannot be saved in the database: %w", err)
	}
	pruned, err := q.PruneUserSessions(ctx, storedb.PruneUserSessionsParams{
		UserID: int64(user), Now: now, Keep: SessionsPerAccount,
	})
	if err != nil {
		return http.Cookie{}, fmt.Errorf("the account's sessions past the %d it may have cannot be ended: %w",
			SessionsPerAccount, err)
	}
	ops.add(func(ctx context.Context) {
		s.log.InfoContext(ctx, sessionStarted, "account", acct.PublicID.String(), "session", public.String(),
			"method", m.String())
	})
	if err := s.endedPruned(ops, acct.PublicID, pruned, now); err != nil {
		return http.Cookie{}, err
	}
	return s.sessionCookie(tok.Reveal(), liveMaxAge), nil
}

// renewSessionRequestError returns renew's error for a request that is a
// bug, as renew describes, naming every fault; nil for one renew may
// start.
func renewSessionRequestError(user auth.UserID, m auth.Method, su StepUpMark, agent auth.Agent,
	how sessionStart,
) error {
	var errs []error
	if user <= 0 {
		errs = append(errs, fmt.Errorf("the user ID %d is not above 0", user))
	}
	switch {
	case m.String() == "":
		errs = append(errs, fmt.Errorf("the sign-in method %d is not one of auth's", m))
	case m == auth.MethodRecovered:
		errs = append(errs, fmt.Errorf("the method %s is no sign-in: a session becomes recovered only by Rotate, "+
			"once it has set up a new second factor", m))
	}
	if agent.Browser.String() == "" || agent.System.String() == "" {
		errs = append(errs, fmt.Errorf("the browser %d or the system %d is not one of auth's", agent.Browser, agent.System))
	}
	if su != StepUpNow && su != StepUpNone {
		errs = append(errs, fmt.Errorf("a new session's step-up mark is %d, not now or none", su))
	}
	switch how {
	case startSignIn:
	case startLink:
		if m != auth.MethodEnrolment {
			errs = append(errs, fmt.Errorf("a one-time link starts a session of the method %s, not %s",
				auth.MethodEnrolment, m))
		}
	default:
		errs = append(errs, fmt.Errorf("the start %d is none of the ways a session begins", how))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("app.Sessions.Renew cannot start the session asked for, %s: %w", bug, err)
	}
	return nil
}

// newSessionPublicID returns a new session's public ID, drawn from the
// random source.
func (s *Sessions) newSessionPublicID() (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(s.rnd, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a new session's public ID cannot be read: %w",
			len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a new session's public ID cannot be made: %w", err)
	}
	return public, nil
}

// endedPruned holds, in ops, the record of each session of the account
// whose public ID is acct that renew pruned: expired when it was past its
// expiry at now, and one too many otherwise.
func (s *Sessions) endedPruned(ops *opLog, acct account.PublicID, pruned []storedb.PruneUserSessionsRow,
	now int64,
) error {
	for _, p := range pruned {
		why := endTooMany
		if p.ExpiresAt <= now {
			why = endExpired
		}
		session, err := parsePublicID(p.PublicID)
		if err != nil {
			return fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		s.ended(ops, acct, session, why)
	}
	return nil
}

// ended holds, in ops, the record of the session whose public ID is
// session, of the account whose public ID is acct, ended for why.
func (s *Sessions) ended(ops *opLog, acct, session account.PublicID, why endReason) {
	ops.add(func(ctx context.Context) {
		s.log.InfoContext(ctx, sessionEnded, "account", acct.String(), "session", session.String(), "reason", why.String())
	})
}

// SessionTouchLimit is how long Load waits to write a session's last use.
// A page must not wait longer for it: the next load tries again.
const SessionTouchLimit = 500 * time.Millisecond

// Load returns the live session that t names, or false when it names
// none: the zero Token, which it refuses without reading the database, an
// ID with no session, or a session that has expired, which it deletes. It
// reads the session and its account with the sign-in methods the account
// holds, in one read. A live session last seen
// auth.TouchInterval or more ago is touched: its time of last use set to
// now, and its expiry moved to match. Concurrent loads of one session
// touch it once. A failure to read the session, or a row holding what
// this Pisati does not write, is an error, never taken for no session,
// and its errors never hold the ID.
//
// The touch and the delete are bookkeeping, and never fail the load: a
// touch that fails, as when another writer holds the database past
// SessionTouchLimit, leaves the session's last use as it was, and the session
// is served; an expired session whose delete fails is still no session,
// and Sweep deletes it later. Each such failure is logged once, as a
// warning, without the ID, unless ctx has ended, the request gone, which
// is no failure.
func (s *Sessions) Load(ctx context.Context, t auth.Token) (Session, bool, error) {
	if err := s.Made(); err != nil {
		return Session{}, false, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return Session{}, false, nil
	}
	q := s.store.Queries()
	row, err := q.GetSession(ctx, storedb.GetSessionParams{Issuer: s.ways.linksAt(), IDHash: digest[:]})
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, fmt.Errorf("the session cannot be read from the database: %w", err)
	}

	now := s.clock()
	times := auth.SessionTimes{Created: time.UnixMilli(row.CreatedAt), LastSeen: time.UnixMilli(row.LastSeenAt)}
	switch state := auth.Evaluate(times, now).(type) {
	case auth.Live:
		sess, err := sessionOf(row, digest)
		if err != nil {
			return Session{}, false, err
		}
		if state.TouchDue {
			// The condition on last_seen_at has a touch that another
			// load made first, since this one read the row, win: the
			// session is written once however many requests find a
			// touch due.
			touchCtx, cancel := context.WithTimeout(ctx, SessionTouchLimit)
			_, err := q.TouchSession(touchCtx, storedb.TouchSessionParams{
				LastSeenAt:  now.UnixMilli(),
				ExpiresAt:   expiresAt(row.CreatedAt, now.UnixMilli()),
				IDHash:      digest[:],
				TouchBefore: now.Add(-auth.TouchInterval).UnixMilli(),
			})
			cancel()
			// A touch cut off with its request is no failure; one cut
			// off by its own limit is.
			if err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "session's last-seen time not saved", "error", err)
			}
		}
		return sess, true, nil
	case auth.IdleExpired, auth.AbsoluteExpired:
		acct, aerr := parsePublicID(row.UserPublicID)
		session, serr := parsePublicID(row.PublicID)
		if err := errors.Join(aerr, serr); err != nil {
			return Session{}, false, fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		var ops opLog
		if err := s.destroyIn(ctx, q, &ops, Session{id: row.ID, publicID: session, account: account.Account{PublicID: acct}},
			endExpired); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "expired session not deleted", "error", err)
		}
		ops.write(ctx)
		return Session{}, false, nil
	default:
		// Only a type outside auth that embeds a state reaches here: a
		// bug, which must sign no one in.
		return Session{}, false, fmt.Errorf("auth.Evaluate returned a session state of the type %T, which "+
			"app.Sessions.Load does not know, %s", state, bug)
	}
}

// Ended reports whether t, which Load found names no live session, is
// the ID of a session that has ended, or that a new ID replaced, while a
// cookie of it may still be sent: up to auth.AbsoluteLimit after the
// session was made, as its cookie's Max-Age is. A sign-out, a sign-out
// everywhere, an expiry, a sign-in from the same browser and a new ID
// each leave one. So a browser that comes back with its old cookie is
// told apart from one that sends an ID Pisati never issued, or one older
// than that, for which Ended is false. The zero Token is no such ID, and
// reads no database.
func (s *Sessions) Ended(ctx context.Context, t auth.Token) (bool, error) {
	if err := s.Made(); err != nil {
		return false, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return false, nil
	}
	ended, err := s.store.Queries().SessionEnded(ctx, storedb.SessionEndedParams{IDHash: digest[:], Now: s.clock().UnixMilli()})
	if err != nil {
		return false, fmt.Errorf("whether the session has ended cannot be read from the database: %w", err)
	}
	return ended.Bool, nil
}

// sessionOf returns the Session a row of GetSession holds, loaded by the
// ID whose SHA-256 is digest, or an error when the row holds a value this
// Pisati does not write.
func sessionOf(r storedb.GetSessionRow, digest auth.Digest) (Session, error) {
	var errs []error
	row := storedb.ListAccountsRow{
		ID: r.UserID, PublicID: r.UserPublicID, Username: r.Username, Role: r.Role, State: r.State,
		CreatedAt: r.UserCreatedAt, Passkeys: r.Passkeys, Providers: r.Providers,
	}
	// Assigned apart from the literal: the secret scanner takes a field
	// named for a password, given a value in a literal, for a password.
	row.HasPassword, row.HasTotp = r.HasPassword, r.HasTotp
	acct, err := accountOf(row)
	if err != nil {
		errs = append(errs, err)
	}
	public, err := parsePublicID(r.PublicID)
	if err != nil {
		errs = append(errs, err)
	}
	method, err := auth.ParseMethod(r.Method)
	if err != nil {
		errs = append(errs, err)
	}
	roleSeen, err := account.ParseRole(r.RoleSeen)
	if err != nil {
		errs = append(errs, err)
	}
	browser, err := auth.ParseBrowser(r.AgentBrowser)
	if err != nil {
		errs = append(errs, err)
	}
	system, err := auth.ParseSystem(r.AgentSystem)
	if err != nil {
		errs = append(errs, err)
	}
	start := startSignIn
	switch r.FromLink {
	case 0:
	case 1:
		start = startLink
	default:
		errs = append(errs, fmt.Errorf("its from_link is %d, not 0 or 1", r.FromLink))
	}
	if err := errors.Join(errs...); err != nil {
		return Session{}, fmt.Errorf("a session in the database cannot be read: %w", err)
	}
	sess := Session{
		id: r.ID, digest: digest, publicID: public, account: acct, method: method, roleSeen: roleSeen,
		agent: auth.Agent{Browser: browser, System: system}, start: start, created: time.UnixMilli(r.CreatedAt).UTC(),
	}
	if r.StepUpAt.Valid {
		sess.stepUp = time.UnixMilli(r.StepUpAt.Int64).UTC()
	}
	return sess, nil
}

// heldBy reports whether sess, a session Load returned, still has the ID
// it was loaded by, through q: false once another request has given it a
// new one, as the first of a form sent twice does when it signs in again
// or changes how the account signs in, or has ended it. A change that
// such a submit guards checks it first, so that the second submit of the
// same form is told the first has done it, and never counts the factor
// the first has taken as a wrong one.
func heldBy(ctx context.Context, q *storedb.Queries, sess Session) (bool, error) {
	held, err := q.SessionHoldsID(ctx, storedb.SessionHoldsIDParams{ID: sess.id, IDHash: sess.digest[:]})
	if err != nil {
		return false, fmt.Errorf("whether the session still has its ID cannot be read from the database: %w", err)
	}
	return held == 1, nil
}

// Rotate gives sess, a session Load returned, a new ID, and returns its
// cookie, with Max-Age what is left of the session's absolute lifetime. It
// changes the session's row in place: the session keeps its public ID,
// when it was made, first signed in and last used, its browser and system,
// and the notices it has dismissed. It records m as how the session last
// proved who it is, does with its step-up what su says, and records the
// account's role as it is now as the role the session has seen, so that
// RotateDue is false again. The ID sess was loaded by no longer names a
// session.
//
// A session that has ended since it was loaded, or that another request
// has rotated since, is ErrSessionGone, and nothing is changed. The zero
// Session, an m that is not one of auth's methods, and an su that is not
// one of the marks are each a bug, and an error; so is a random source
// that fails.
func (s *Sessions) Rotate(ctx context.Context, sess Session, m auth.Method, su StepUpMark) (http.Cookie, error) {
	if err := s.Made(); err != nil {
		return http.Cookie{}, err
	}
	var ops opLog
	c, err := s.rotate(ctx, s.store.Queries(), &ops, sess, m, su)
	if err != nil {
		return http.Cookie{}, err
	}
	ops.write(ctx)
	return c, nil
}

// rotate is Rotate through q, which may run in a caller's transaction, so
// that a use case gives the session a new ID together with the change it
// proves, as an enrolment does; ops gets the record of the new ID.
func (s *Sessions) rotate(ctx context.Context, q *storedb.Queries, ops *opLog, sess Session, m auth.Method,
	su StepUpMark,
) (http.Cookie, error) {
	var errs []error
	if sess.id <= 0 {
		errs = append(errs, errors.New("it was given the zero Session, which names no session"))
	}
	if m.String() == "" {
		errs = append(errs, fmt.Errorf("the sign-in method %d is not one of auth's", m))
	}
	now := s.clock()
	var stepUp sql.NullInt64
	switch su {
	case StepUpNow:
		stepUp = sql.NullInt64{Int64: now.UnixMilli(), Valid: true}
	case StepUpKept:
		if !sess.stepUp.IsZero() {
			stepUp = sql.NullInt64{Int64: sess.stepUp.UnixMilli(), Valid: true}
		}
	case StepUpNone:
	default:
		errs = append(errs, fmt.Errorf("the step-up mark %d is not one of the marks", su))
	}
	if err := errors.Join(errs...); err != nil {
		return http.Cookie{}, fmt.Errorf("app.Sessions.Rotate cannot give the session a new ID, %s: %w", bug, err)
	}
	tok, err := s.newToken()
	if err != nil {
		return http.Cookie{}, err
	}
	digest := tok.Digest()
	n, err := q.RotateSession(ctx, storedb.RotateSessionParams{
		NewHash: digest[:], Method: m.String(), StepUpAt: stepUp, ID: sess.id, OldHash: sess.digest[:],
	})
	if err != nil {
		return http.Cookie{}, fmt.Errorf("the session's new ID cannot be saved in the database: %w", err)
	}
	if n == 0 {
		return http.Cookie{}, ErrSessionGone
	}
	// A step-up kept that was never made is none, as it was.
	stepped := su.String()
	if su == StepUpKept && sess.stepUp.IsZero() {
		stepped = "none, as before"
	}
	ops.add(func(ctx context.Context) {
		s.log.InfoContext(ctx, sessionRotated, "account", sess.account.PublicID.String(), "session", sess.publicID.String(),
			"method", m.String(), "step_up", stepped)
	})
	return s.sessionCookie(tok.Reveal(), secondsLeft(sess.created.Add(auth.AbsoluteLimit).Sub(now))), nil
}

// secondsLeft returns left as a cookie's Max-Age: in whole seconds,
// rounded up, so that the cookie lasts as long as the session, and at
// least 1: an http.Cookie's MaxAge below 0 would expire it at once, and 0
// would send no Max-Age, making it last until the browser closes.
func secondsLeft(left time.Duration) int {
	return max(int((left+time.Second-1)/time.Second), 1)
}

// Destroy deletes sess, a session Load returned, if it is still stored,
// as the browser signing itself out, and returns Clear's cookie, which
// expires it in the browser too. The zero Session, which names none, is
// no error, and reads no database.
func (s *Sessions) Destroy(ctx context.Context, sess Session) (http.Cookie, error) {
	if err := s.Made(); err != nil {
		return http.Cookie{}, err
	}
	var ops opLog
	if err := s.destroyIn(ctx, s.store.Queries(), &ops, sess, endSignedOut); err != nil {
		return http.Cookie{}, err
	}
	ops.write(ctx)
	return s.Clear(), nil
}

// destroyIn deletes sess, a session Load returned, if it is still stored,
// for why, through q, which may run in a caller's transaction, so that a
// sign-in ends the session the request came with together with starting
// its own; ops gets the record of its end. The zero Session deletes
// nothing, and reads no database.
func (s *Sessions) destroyIn(ctx context.Context, q *storedb.Queries, ops *opLog, sess Session, why endReason) error {
	if sess.id <= 0 {
		return nil
	}
	n, err := q.DeleteSession(ctx, sess.id)
	if err != nil {
		return fmt.Errorf("the session cannot be deleted from the database: %w", err)
	}
	if n > 0 {
		s.ended(ops, sess.account.PublicID, sess.publicID, why)
	}
	return nil
}

// List returns the live sessions of user, the most recently used first:
// SessionsPerAccount at most, as an account has no more. No account, or
// one with no session, has an empty list. A row holding what this Pisati
// does not write is an error.
func (s *Sessions) List(ctx context.Context, user auth.UserID) ([]SessionInfo, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	rows, err := s.store.Queries().ListUserSessions(ctx, storedb.ListUserSessionsParams{
		UserID: int64(user), Now: s.clock().UnixMilli(), Most: SessionsPerAccount,
	})
	if err != nil {
		return nil, fmt.Errorf("the account's sessions cannot be read from the database: %w", err)
	}
	infos := make([]SessionInfo, 0, len(rows))
	for _, r := range rows {
		var errs []error
		id, err := parsePublicID(r.PublicID)
		if err != nil {
			errs = append(errs, err)
		}
		browser, err := auth.ParseBrowser(r.AgentBrowser)
		if err != nil {
			errs = append(errs, err)
		}
		system, err := auth.ParseSystem(r.AgentSystem)
		if err != nil {
			errs = append(errs, err)
		}
		if err := errors.Join(errs...); err != nil {
			return nil, fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		infos = append(infos, SessionInfo{
			ID:       id,
			Agent:    auth.Agent{Browser: browser, System: system},
			Created:  time.UnixMilli(r.CreatedAt).UTC(),
			LastSeen: time.UnixMilli(r.LastSeenAt).UTC(),
		})
	}
	return infos, nil
}

// endAll deletes every session of the account user, whose public ID is
// public, for why, through q, which may run in a caller's transaction, so
// that a change to the account and the end of its sessions commit
// together, and returns how many it deleted; ops gets the record of each
// one's end.
func (s *Sessions) endAll(ctx context.Context, q *storedb.Queries, ops *opLog, user auth.UserID, public account.PublicID,
	why endReason,
) (int, error) {
	ended, err := q.DeleteUserSessions(ctx, int64(user))
	if err != nil {
		return 0, fmt.Errorf("the account's sessions cannot be deleted from the database: %w", err)
	}
	for _, id := range ended {
		session, err := parsePublicID(id)
		if err != nil {
			return 0, fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		s.ended(ops, public, session, why)
	}
	return len(ended), nil
}

// revoke ends the live session of sess's account whose public ID is id,
// through q, inside the caller's transaction, unless it is sess itself,
// and reports whether it ended one; ops gets the record of its end.
func (s *Sessions) revoke(ctx context.Context, q *storedb.Queries, ops *opLog, sess Session, id account.PublicID) (bool, error) {
	n, err := q.DeleteUserSession(ctx, storedb.DeleteUserSessionParams{
		UserID: int64(sess.account.ID), PublicID: id.String(), Keep: sess.id, Now: s.clock().UnixMilli(),
	})
	if err != nil {
		return false, fmt.Errorf("the session cannot be deleted from the database: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	s.ended(ops, sess.account.PublicID, id, endRevoked)
	return true, nil
}

// endOthers ends every live session of sess's account but sess, through
// q, inside the caller's transaction, and returns how many it ended; ops
// gets the record of each one's end. Sessions that have expired are left
// to the sweep, as revoke leaves them, and are not counted.
func (s *Sessions) endOthers(ctx context.Context, q *storedb.Queries, ops *opLog, sess Session) (int, error) {
	ended, err := q.DeleteOtherUserSessions(ctx, storedb.DeleteOtherUserSessionsParams{
		UserID: int64(sess.account.ID), Keep: sess.id, Now: s.clock().UnixMilli(),
	})
	if err != nil {
		return 0, fmt.Errorf("the account's other sessions cannot be deleted from the database: %w", err)
	}
	for _, id := range ended {
		session, err := parsePublicID(id)
		if err != nil {
			return 0, fmt.Errorf("a session in the database cannot be read: %w", err)
		}
		s.ended(ops, sess.account.PublicID, session, endRevoked)
	}
	return len(ended), nil
}

// Sweep deletes every session that has expired by now, whether or not its
// cookie is ever presented again, and returns how many it deleted. It
// deletes those that expired first first, at most 500 in each write
// transaction, so that other writers get the lock between them. On an
// error it returns the error and how many it had deleted before it.
func (s *Sessions) Sweep(ctx context.Context) (int, error) {
	if err := s.Made(); err != nil {
		return 0, err
	}
	now := s.clock().UnixMilli()
	n, err := sweepInBatches(ctx, s.store, func(ctx context.Context, q *storedb.Queries, ops *opLog) (int64, error) {
		expired, err := q.ExpiredSessions(ctx, storedb.ExpiredSessionsParams{Now: now, Batch: rowBatch})
		if err != nil {
			return 0, err
		}
		for _, e := range expired {
			acct, aerr := parsePublicID(e.UserPublicID)
			session, serr := parsePublicID(e.PublicID)
			if err := errors.Join(aerr, serr); err != nil {
				return 0, fmt.Errorf("a session in the database cannot be read: %w", err)
			}
			if _, err := q.DeleteSession(ctx, e.ID); err != nil {
				return 0, err
			}
			s.ended(ops, acct, session, endExpired)
		}
		return int64(len(expired)), nil
	})
	if err != nil {
		return n, fmt.Errorf("the expired sessions cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// SweepEnded forgets the IDs of the sessions that have ended, as Ended
// reads them, once a cookie of them can no longer be sent, and returns how
// many it forgot, at most 500 in each write transaction, those whose
// cookies' life ended first first. With none due, it writes nothing. On an
// error it returns the error and how many it had forgotten before it.
func (s *Sessions) SweepEnded(ctx context.Context) (int, error) {
	if err := s.Made(); err != nil {
		return 0, err
	}
	now := s.clock().UnixMilli()
	n, err := sweepInBatches(ctx, s.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepEndedSessions(ctx, storedb.SweepEndedSessionsParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the IDs of sessions that have ended cannot be deleted from the database: %w", err)
	}
	return n, nil
}
