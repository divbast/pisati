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
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The security log's numbers.
const (
	// SecurityLogRetention is how long the log keeps an event: 90 days,
	// after which Sweep deletes it, and the log no longer shows it.
	SecurityLogRetention = 90 * 24 * time.Hour
	// SecurityPageEvents is how many events List gives: the newest 200,
	// which the security page shows. The export holds every event.
	SecurityPageEvents = 200
	// NoticeWindow is how long a notice shows in every session of its
	// account: 14 days from the change that raised it.
	NoticeWindow = 14 * 24 * time.Hour
	// ChainCheckEvery is how often CheckChains checks every account's
	// chain: once a day.
	ChainCheckEvery = 24 * time.Hour
)

// EventKind is what happened, as an account's security log records it.
// String spells each as the database holds it. The zero EventKind is
// none, which no event has.
type EventKind uint8

// The kinds of event.
const (
	// EventAccountCreated is the account made.
	EventAccountCreated EventKind = iota + 1
	// EventSignedIn is a completed sign-in, with its Method.
	EventSignedIn
	// EventMethodAdded is a sign-in factor set up, with its Factor.
	EventMethodAdded
	// EventMethodRemoved is a sign-in factor removed, with its Factor.
	EventMethodRemoved
	// EventPasswordChanged is the password replaced by another.
	EventPasswordChanged
	// EventRecoveryCodesMade is a new set of recovery codes made.
	EventRecoveryCodesMade
	// EventRecoveryCodeUsed is a sign-in with a recovery code.
	EventRecoveryCodeUsed
	// EventRecoveryCompleted is a new second factor set up after a
	// sign-in with a recovery code.
	EventRecoveryCompleted
	// EventProviderLinked is an OIDC provider account linked.
	EventProviderLinked
	// EventProviderUnlinked is an OIDC provider account unlinked.
	EventProviderUnlinked
	// EventSessionRevoked is one session signed out.
	EventSessionRevoked
	// EventOtherSessionsRevoked is every session but the one asking
	// signed out.
	EventOtherSessionsRevoked
	// EventSignedOutEverywhere is every session signed out.
	EventSignedOutEverywhere
	// EventExported is the account's data exported.
	EventExported
	// EventRoleChanged is a new role, which its Detail names.
	EventRoleChanged
	// EventDisabled is the account turned off.
	EventDisabled
	// EventEnabled is the account turned on again.
	EventEnabled
	// EventReset is the password, or every sign-in method, removed by the
	// operator, so that the account sets up again.
	EventReset
	// EventBecameOwner is the account made the site's owner.
	EventBecameOwner
	// EventGaveOwnership is the site's ownership moved from the account to
	// another.
	EventGaveOwnership
	// EventApproved is the account's application approved.
	EventApproved
	// EventShareMade is a share link made for one of the account's drafts,
	// which lets anyone who has it read the draft. It names no post, so
	// that a deleted post leaves nothing of itself in the log.
	EventShareMade
	// EventShareWithdrawn is a share link withdrawn, as EventShareMade
	// names no post.
	EventShareWithdrawn
	// EventAddressAdded is an email address confirmed for an account that
	// had none.
	EventAddressAdded
	// EventAddressChanged is a new email address confirmed in place of
	// the account's old one.
	EventAddressChanged
	// EventAddressRemoved is the account's email address removed.
	EventAddressRemoved
	// EventAddressReported is a change of the account's email address
	// reported as not the account's own, by the link sent to its old
	// address, and undone.
	EventAddressReported
	// EventPasswordReset is the password replaced through a reset link
	// sent by email.
	EventPasswordReset
	// EventNewBlogsAllowed is the account allowed to make new blogs
	// again, after one of its blogs was deleted while suspended.
	EventNewBlogsAllowed
	// EventTokenMade is a personal token made, which its Detail names.
	EventTokenMade
	// EventTokenRevoked is a personal or an app's token revoked by the
	// account, which its Detail names.
	EventTokenRevoked
	// EventTokensEnded is every token of the account ended, apps' too, as a
	// recovery or a reset of the account ends them.
	EventTokensEnded
	// EventTokenRefused is a token, an app's too, used after it ended, which
	// its Detail names: recorded once in RefusedLogEvery for each token.
	EventTokenRefused
	// EventAppApproved records an exchange that made an app token.
	EventAppApproved
	// EventAppSignedIn records consent without granting token scopes.
	EventAppSignedIn
	// EventTokenCodeReused records an app token ended by code reuse.
	EventTokenCodeReused
	// EventLogAcknowledged is the operator's word that the log was changed
	// outside Pisati: the chain begins again at it, and the entries before
	// it are not proven. Only acknowledge adds it.
	EventLogAcknowledged
	// EventProviderReplaced is the account's link to an OIDC provider the
	// site no longer uses deleted, as the operator gave the site another,
	// which its Detail names.
	EventProviderReplaced
)

// String returns k as the database spells it, as in method-added; "" for
// the zero EventKind and for any value that is not one of the constants.
func (k EventKind) String() string {
	switch k {
	case EventAccountCreated:
		return "account-created"
	case EventSignedIn:
		return "signed-in"
	case EventMethodAdded:
		return "method-added"
	case EventMethodRemoved:
		return "method-removed"
	case EventPasswordChanged:
		return "password-changed"
	case EventRecoveryCodesMade:
		return "recovery-codes-made"
	case EventRecoveryCodeUsed:
		return "recovery-code-used"
	case EventRecoveryCompleted:
		return "recovery-completed"
	case EventProviderLinked:
		return "provider-linked"
	case EventProviderUnlinked:
		return "provider-unlinked"
	case EventSessionRevoked:
		return "session-revoked"
	case EventOtherSessionsRevoked:
		return "other-sessions-revoked"
	case EventSignedOutEverywhere:
		return "signed-out-everywhere"
	case EventExported:
		return "exported"
	case EventRoleChanged:
		return "role-changed"
	case EventDisabled:
		return "disabled"
	case EventEnabled:
		return "enabled"
	case EventReset:
		return "reset"
	case EventBecameOwner:
		return "became-owner"
	case EventGaveOwnership:
		return "gave-ownership"
	case EventApproved:
		return "approved"
	case EventShareMade:
		return "share-made"
	case EventShareWithdrawn:
		return "share-withdrawn"
	case EventAddressAdded:
		return "address-added"
	case EventAddressChanged:
		return "address-changed"
	case EventAddressRemoved:
		return "address-removed"
	case EventAddressReported:
		return "address-reported"
	case EventPasswordReset:
		return "password-reset"
	case EventNewBlogsAllowed:
		return "new-blogs-allowed"
	case EventTokenMade:
		return "token-made"
	case EventTokenRevoked:
		return "token-revoked"
	case EventTokensEnded:
		return "tokens-ended"
	case EventAppApproved:
		return "app-approved"
	case EventAppSignedIn:
		return "app-signed-in"
	case EventTokenCodeReused:
		return "token-code-reused"
	case EventTokenRefused:
		return "token-refused"
	case EventLogAcknowledged:
		return "log-acknowledged"
	case EventProviderReplaced:
		return "provider-replaced"
	}
	return ""
}

// Notice returns the notice an event of kind k raises, and false for a
// kind that raises none: a change to the account's sign-in methods, a
// reset of its password by email among them, raises NoticeMethodChanged, a
// sign-in with a recovery code NoticeRecovery, and a change of its email
// address NoticeAddressChanged.
func (k EventKind) Notice() (NoticeKind, bool) {
	switch k {
	case EventMethodAdded, EventMethodRemoved, EventPasswordChanged, EventRecoveryCodesMade, EventProviderLinked,
		EventProviderUnlinked, EventReset, EventRecoveryCompleted, EventPasswordReset:
		return NoticeMethodChanged, true
	case EventRecoveryCodeUsed:
		return NoticeRecovery, true
	case EventAddressAdded, EventAddressChanged, EventAddressRemoved:
		return NoticeAddressChanged, true
	case EventAccountCreated, EventSignedIn, EventSessionRevoked, EventOtherSessionsRevoked, EventSignedOutEverywhere,
		EventExported, EventRoleChanged, EventDisabled, EventEnabled, EventBecameOwner, EventGaveOwnership,
		EventApproved, EventShareMade, EventShareWithdrawn, EventAddressReported, EventNewBlogsAllowed,
		EventTokenMade, EventTokenRevoked, EventTokensEnded, EventTokenRefused,
		EventAppApproved, EventAppSignedIn, EventTokenCodeReused, EventLogAcknowledged,
		EventProviderReplaced:
	}
	return 0, false
}

// NoticeKind is what a notice tells every session of its account. String
// spells each as the database holds it. The zero NoticeKind is none.
type NoticeKind uint8

// The kinds of notice.
const (
	// NoticeMethodChanged says the account's sign-in methods changed.
	NoticeMethodChanged NoticeKind = iota + 1
	// NoticeRecovery says someone signed in with a recovery code.
	NoticeRecovery
	// NoticeSecondStepFailed says someone gave the account's password, from
	// a browser it names, but not the code after it: the second step's
	// tries ran out, or it expired unused.
	NoticeSecondStepFailed
	// NoticeNewBrowser says the account signed in from a browser it had not
	// signed in from before, which it names.
	NoticeNewBrowser
	// NoticeAddressChanged says the account's email address was added,
	// changed or removed.
	NoticeAddressChanged
)

// String returns n as the database spells it, as in method-changed; ""
// for the zero NoticeKind and for any value that is not one of the
// constants.
func (n NoticeKind) String() string {
	switch n {
	case NoticeMethodChanged:
		return "method-changed"
	case NoticeRecovery:
		return "recovery"
	case NoticeSecondStepFailed:
		return "second-step-failed"
	case NoticeNewBrowser:
		return "new-browser"
	case NoticeAddressChanged:
		return "address-changed"
	}
	return ""
}

// mailKind returns the kind of message a notice of kind n sends to its
// account's confirmed address, and false for a kind that sends none: a
// changed address's notice, as the old address is told of the change and
// the new one asked to confirm it, each by a message of its own.
func (n NoticeKind) mailKind() (mail.Kind, bool) {
	switch n {
	case NoticeMethodChanged:
		return mail.KindMethodChanged, true
	case NoticeRecovery:
		return mail.KindRecoveryUsed, true
	case NoticeSecondStepFailed:
		return mail.KindSecondStepFailed, true
	case NoticeNewBrowser:
		return mail.KindNewBrowser, true
	case NoticeAddressChanged:
	}
	return 0, false
}

// namesAgent reports whether a notice of kind n names the browser and
// system of what it tells of.
func (n NoticeKind) namesAgent() bool {
	switch n {
	case NoticeSecondStepFailed, NoticeNewBrowser:
		return true
	case NoticeMethodChanged, NoticeRecovery, NoticeAddressChanged:
	}
	return false
}

// EventDetail is what an event names beyond its kind, its Method and its
// Factor: for role-changed, the role given; for reset, what was reset;
// for an event of the provider, the name the operator gave the provider
// when the event was written; for token-made, token-revoked and
// token-refused, the token's name. It is built from the values of closed
// sets, by DetailRole and DetailReset, from the provider's name, which
// the security log sets itself, or from a token's name, which
// apitoken.NewName checked when the token was made, by DetailToken; so
// the only text a request carried it holds is a token's name, one line
// of no control characters, and it names one thing at most. The zero
// EventDetail is none.
type EventDetail struct {
	role     account.Role
	reset    ResetKind
	provider string
	token    apitoken.Name
}

// DetailRole is the detail of a role-changed event: the role r given.
func DetailRole(r account.Role) EventDetail {
	return EventDetail{role: r}
}

// DetailReset is the detail of a reset event: k, what was reset.
func DetailReset(k ResetKind) EventDetail {
	return EventDetail{reset: k}
}

// DetailToken is the detail of an event of one token: n, its name.
func DetailToken(n apitoken.Name) EventDetail {
	return EventDetail{token: n}
}

// Token returns the token's name the detail holds, or false when it holds
// none.
func (d EventDetail) Token() (apitoken.Name, bool) {
	return d.token, d.token.String() != ""
}

// Role returns the role the detail names, or false when it names none.
func (d EventDetail) Role() (account.Role, bool) {
	return d.role, d.role != 0
}

// Reset returns what reset the detail names, or false when it names none.
func (d EventDetail) Reset() (ResetKind, bool) {
	return d.reset, d.reset != 0
}

// Provider returns the provider's name the detail holds, as it was when
// its event was written, or false when it holds none.
func (d EventDetail) Provider() (string, bool) {
	return d.provider, d.provider != ""
}

// String returns the detail as the database spells it, as in admin, in
// methods, the provider's name, or the token's; "" for the zero
// EventDetail.
func (d EventDetail) String() string {
	switch {
	case d.role != 0:
		return d.role.String()
	case d.provider != "":
		return d.provider
	case d.token.String() != "":
		return d.token.String()
	}
	return d.reset.String()
}

// providerName reports whether name may name the provider in an event: 1
// to config.MaxProviderNameChars characters of text, none of them a
// control character, as config takes a provider's name.
func providerName(name string) bool {
	return name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= config.MaxProviderNameChars &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

// ofToken reports whether e is an event of one token, which names it.
func (e Event) ofToken() bool {
	return e.Kind == EventTokenMade || e.Kind == EventTokenRevoked || e.Kind == EventTokenRefused ||
		e.Kind == EventAppApproved || e.Kind == EventAppSignedIn || e.Kind == EventTokenCodeReused
}

// ofProvider reports whether e is an event of the provider, which names
// it: a link, an unlink, a sign-in with the provider, or its taking the
// place of another.
func (e Event) ofProvider() bool {
	viaProvider := e.Method == auth.MethodProvider || e.Method == auth.MethodProviderMFA ||
		e.Method == auth.MethodProviderTOTP
	return e.Kind == EventProviderLinked || e.Kind == EventProviderUnlinked || e.Kind == EventProviderReplaced ||
		(e.Kind == EventSignedIn && viaProvider)
}

// Event is one entry of an account's security log: when it happened,
// what happened, with the sign-in Method of a signed-in, the Factor of a
// method-added or method-removed, and the Detail its kind names, who did
// it, and from which browser and system. The log records no IP address.
// An operator's action has no browser: its Agent is the zero Agent.
// Unproven, which only reading the log sets, says that the operator
// acknowledged that the log was changed outside Pisati after e: e may not
// be as Pisati wrote it.
type Event struct {
	At     time.Time
	Kind   EventKind
	Method auth.Method
	Factor auth.Factor
	Detail EventDetail
	Actor  Actor
	Agent  auth.Agent

	Unproven bool
}

// check returns an error unless e is an event that the log records, as
// its kind says: a kind and an actor that are constants; a sign-in Method
// on signed-in alone, and never enrolment or a recovered session, which
// are no sign-ins; a Factor on method-added and method-removed alone; a
// role on role-changed alone; and a reset's kind on reset alone. Each
// refusal is a bug in the caller.
func (e Event) check() error {
	errs := e.checkKindAndActor()
	errs = append(errs, e.checkMethodAndFactor()...)
	errs = append(errs, e.checkDetail()...)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("app.SecurityLog cannot record the event, %s: %w", bug, err)
	}
	return nil
}

// checkKindAndActor returns check's refusals of e's kind and actor: each
// must be a constant.
func (e Event) checkKindAndActor() []error {
	var errs []error
	if e.Kind.String() == "" {
		errs = append(errs, fmt.Errorf("the event kind %d is not one the security log records", e.Kind))
	}
	if e.Actor.String() == "" {
		errs = append(errs, fmt.Errorf("the actor %d is not one the security log records", e.Actor))
	}
	return errs
}

// checkMethodAndFactor returns check's refusals of e's sign-in Method,
// which signed-in alone has, and of its Factor, which method-added and
// method-removed alone have.
func (e Event) checkMethodAndFactor() []error {
	var errs []error
	signIn := e.Method.String() != "" && e.Method != auth.MethodEnrolment && e.Method != auth.MethodRecovered
	switch {
	case e.Kind == EventSignedIn && !signIn:
		errs = append(errs, fmt.Errorf("a sign-in is recorded with the method it signed in with, not %q", e.Method))
	case e.Kind != EventSignedIn && e.Method != 0:
		errs = append(errs, fmt.Errorf("an event of the kind %s has no sign-in method", e.Kind))
	}
	factored := e.Kind == EventMethodAdded || e.Kind == EventMethodRemoved
	switch {
	case factored && e.Factor.String() == "":
		errs = append(errs, fmt.Errorf("an event of the kind %s is recorded with the factor it adds or removes", e.Kind))
	case !factored && e.Factor != 0:
		errs = append(errs, fmt.Errorf("an event of the kind %s has no factor", e.Kind))
	}
	return errs
}

// checkDetail returns check's refusals of e's Detail: a role on
// role-changed alone, a reset's kind on reset alone, the provider's name
// on an event of the provider alone, and a token's name on an event of
// one token alone.
func (e Event) checkDetail() []error {
	var errs []error
	role, named := e.Detail.Role()
	switch {
	case e.Kind == EventRoleChanged && role.String() == "":
		errs = append(errs, errors.New("a role change is recorded with the role it gives"))
	case e.Kind != EventRoleChanged && named:
		errs = append(errs, fmt.Errorf("an event of the kind %s names no role", e.Kind))
	}
	reset, resets := e.Detail.Reset()
	switch {
	case e.Kind == EventReset && reset.String() == "":
		errs = append(errs, errors.New("a reset is recorded with what it reset"))
	case e.Kind != EventReset && resets:
		errs = append(errs, fmt.Errorf("an event of the kind %s names no reset", e.Kind))
	}
	name, named := e.Detail.Provider()
	switch {
	case e.ofProvider() && !providerName(name):
		errs = append(errs, fmt.Errorf("an event of the kind %s is recorded with the provider's name, 1 to %d "+
			"characters of text", e.Kind, config.MaxProviderNameChars))
	case !e.ofProvider() && named:
		errs = append(errs, fmt.Errorf("an event of the kind %s names no provider", e.Kind))
	}
	if err := e.checkToken(); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// checkToken returns checkDetail's refusal of e's token's name, which an
// event of one token alone has.
func (e Event) checkToken() error {
	if _, named := e.Detail.Token(); named != e.ofToken() {
		if named {
			return fmt.Errorf("an event of the kind %s names no token", e.Kind)
		}
		return fmt.Errorf("an event of the kind %s is recorded with the token's name", e.Kind)
	}
	return nil
}

// SecurityLog keeps each account's security log, chained under the
// site's LogKey, and raises the notices its events call for. Its methods
// are safe for concurrent use. The zero SecurityLog has no database: its
// methods return an error.
type SecurityLog struct {
	store  *store.Store
	key    auth.LogKey
	clock  func() time.Time
	rnd    io.Reader
	logger *slog.Logger
	// provider is the name each event of the provider records; "" for a
	// site with none.
	provider string
	// mail queues the mail an event's notice sends.
	mail MailQueue
	// mu guards checked, when CheckChains last checked every chain: the
	// zero time before it first has.
	mu      sync.Mutex
	checked time.Time
}

// SecurityLogDeps is what NewSecurityLog builds a SecurityLog from, each
// required: Store, where the log is kept; Key, the key its chains are
// under, which LoadLogKey gives; Clock, which the time is read from; Rand,
// which notices' public IDs are drawn from, safe for concurrent use, as
// crypto/rand's Reader is; and Logger, which takes the operator's record
// of a chain that does not hold. Provider, the one that may be "", is the
// name the site's OIDC provider goes by, which each event of the provider
// records as it is written, so that the event keeps it when the provider
// is renamed or removed; "" for a site with none, which writes no such
// event. Mail, which may be the zero MailQueue, queues the mail a notice
// sends: the zero MailQueue, mail off, queues none.
type SecurityLogDeps struct {
	Store    *store.Store
	Key      auth.LogKey
	Clock    func() time.Time
	Rand     io.Reader
	Logger   *slog.Logger
	Provider string
	Mail     MailQueue
}

// NewSecurityLog returns the security log d describes. It returns an
// error for a store Open did not return, the zero LogKey, or a nil clock,
// random source or logger.
func NewSecurityLog(d SecurityLogDeps) (*SecurityLog, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewSecurityLog was given a store that store.Open did not return, "+bug))
	}
	if d.Key.Raw() == nil {
		errs = append(errs, errors.New("app.NewSecurityLog was given no key to chain the log under, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewSecurityLog was given no clock, "+bug))
	}
	if d.Rand == nil {
		errs = append(errs, errors.New("app.NewSecurityLog was given no random source, "+bug))
	}
	if d.Logger == nil {
		errs = append(errs, errors.New("app.NewSecurityLog was given no logger, "+bug))
	}
	if d.Provider != "" && !providerName(d.Provider) {
		errs = append(errs, fmt.Errorf("app.NewSecurityLog was given a provider's name that is not 1 to %d characters "+
			"of text, which config refuses, %s", config.MaxProviderNameChars, bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &SecurityLog{
		store: d.Store, key: d.Key, clock: d.Clock, rnd: d.Rand, logger: d.Logger, provider: d.Provider, mail: d.Mail,
	}, nil
}

// Made returns nil for a SecurityLog that NewSecurityLog made, and an
// error for any other, the zero SecurityLog and a nil one among them,
// whose methods can do nothing: as a caller wiring it up checks.
func (l *SecurityLog) Made() error {
	if l == nil || l.store == nil {
		return errors.New("app.SecurityLog was used without app.NewSecurityLog, " + bug)
	}
	return nil
}

// logTx is the security log inside one write transaction, the one its
// Queries run in, and the operator's records of that transaction, ops,
// which are written once it commits. A use case makes one for its
// transaction, with in, and records every event of that transaction
// through it: so it raises at most one notice of each kind for each
// account, however many events of the transaction call for one, as two
// changes made together are one change to warn of.
type logTx struct {
	log *SecurityLog
	q   *storedb.Queries
	ops *opLog
	// raised holds each notice this transaction has raised.
	raised map[raisedNotice]bool
}

// raisedNotice is a notice of kind raised for user.
type raisedNotice struct {
	user auth.UserID
	kind NoticeKind
}

// in returns the security log inside the transaction q runs in, whose
// operator's records ops holds.
func (l *SecurityLog) in(q *storedb.Queries, ops *opLog) *logTx {
	return &logTx{log: l, q: q, ops: ops, raised: map[raisedNotice]bool{}}
}

// record adds e to the security log of user, which must be positive, in
// the transaction. An e whose At is zero happened now, by the log's clock.
// When e's kind raises a notice, record raises it too, at e's time, as
// notice does. An event that check refuses is a bug, and an error.
func (t *logTx) record(ctx context.Context, user auth.UserID, e Event) error {
	at, err := t.insert(ctx, user, e)
	if err != nil {
		return err
	}
	kind, ok := e.Kind.Notice()
	if !ok {
		return nil
	}
	return t.notice(ctx, user, kind, at, auth.Agent{})
}

// recordWithoutNotice adds e to the security log of user as record does,
// but raises no notice: for one part of a change whose last step, in a
// transaction of its own, raises the change's one notice, as an
// enrolment's password is followed by its authenticator app.
func (t *logTx) recordWithoutNotice(ctx context.Context, user auth.UserID, e Event) error {
	_, err := t.insert(ctx, user, e)
	return err
}

// insert adds e to the security log of user, as record describes, as the
// next entry of its chain, and moves the chain's head on to it, as append
// does, and returns its time.
func (t *logTx) insert(ctx context.Context, user auth.UserID, e Event) (time.Time, error) {
	if err := t.log.Made(); err != nil {
		return time.Time{}, err
	}
	if user <= 0 {
		return time.Time{}, fmt.Errorf("app.SecurityLog cannot record an event for the user ID %d, but a user ID is "+
			"above 0, %s", user, bug)
	}
	// An event of the provider names it as it is called now, which the
	// event keeps, MAC'd with the rest of it, when it is renamed.
	if e.ofProvider() {
		e.Detail = EventDetail{provider: t.log.provider}
	}
	if err := e.check(); err != nil {
		return time.Time{}, err
	}
	if e.At.IsZero() {
		e.At = t.log.clock()
	}
	c := eventColumns{
		Kind:   e.Kind.String(),
		Method: nullable(e.Method.String()),
		Factor: nullable(e.Factor.String()),
		Detail: nullable(e.Detail.String()),
		Actor:  e.Actor.String(),
		At:     e.At.UnixMilli(),
	}
	// The command line has no browser to record.
	if e.Actor == ActorAccount {
		c.AgentBrowser = nullable(e.Agent.Browser.String())
		c.AgentSystem = nullable(e.Agent.System.String())
	}
	if err := t.log.append(ctx, t.q, user, e.Kind, c); err != nil {
		return time.Time{}, fmt.Errorf("the event %s cannot be added to the security log: %w", e.Kind, err)
	}
	return e.At, nil
}

// notice raises a notice of kind for user, which must be positive, in the
// transaction, telling of what happened at at, the zero time for now by
// the log's clock, from agent's browser and system when kind names them,
// and expiring NoticeWindow after at: unless this transaction has raised
// one of that kind for user already, or user has not yet set up how it
// signs in. A first enrolment is no change to warn of, so the enrolment
// records its events before it marks the account set up. With the notice,
// it queues the message its kind sends (mailKind), naming the notice, as
// queueMail does: due at once. A kind that is not one of the constants is
// a bug, and an error.
func (t *logTx) notice(ctx context.Context, user auth.UserID, kind NoticeKind, at time.Time, agent auth.Agent) error {
	return t.raise(ctx, user, kind, at, agent, withdrawal{})
}

// withdrawal is the flow whose sign-in to a notice's account withdraws the
// notice, as signedInFrom does: the hash of its ID, and when it expires,
// until which the notice's message waits, so that a sign-in there
// withdraws the notice, and the message with it, before it is sent. The
// zero withdrawal is none.
type withdrawal struct {
	by    auth.Digest
	until time.Time
}

// raise is notice, for a notice that w withdraws, whose message waits
// until w.until.
func (t *logTx) raise(ctx context.Context, user auth.UserID, kind NoticeKind, at time.Time, agent auth.Agent,
	w withdrawal,
) error {
	if err := t.log.Made(); err != nil {
		return err
	}
	if user <= 0 || kind.String() == "" {
		return fmt.Errorf("app.SecurityLog cannot raise the notice %d for the user ID %d, but it takes a kind of notice "+
			"and a user ID above 0, %s", kind, user, bug)
	}
	if at.IsZero() {
		at = t.log.clock()
	}
	if t.raised[raisedNotice{user, kind}] {
		return nil
	}
	enrolled, err := t.q.UserEnrolled(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("whether the account has set up how it signs in cannot be read from the database: %w", err)
	}
	if !enrolled {
		return nil
	}
	var b [16]byte
	if _, err := io.ReadFull(t.log.rnd, b[:]); err != nil {
		return fmt.Errorf("the %d random bytes of a new notice's public ID cannot be read: %w", len(b), err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		return fmt.Errorf("a new notice's public ID cannot be made: %w", err)
	}
	p := storedb.InsertNoticeParams{
		PublicID:  id.String(),
		UserID:    int64(user),
		Kind:      kind.String(),
		CreatedAt: at.UnixMilli(),
		ExpiresAt: at.Add(NoticeWindow).UnixMilli(),
	}
	if kind.namesAgent() {
		p.AgentBrowser = nullable(agent.Browser.String())
		p.AgentSystem = nullable(agent.System.String())
	}
	if w.by != (auth.Digest{}) {
		p.WithdrawnBy = w.by[:]
	}
	notice, err := t.q.InsertNotice(ctx, p)
	if err != nil {
		return fmt.Errorf("the notice %s cannot be stored: %w", kind, err)
	}
	t.raised[raisedNotice{user, kind}] = true
	k, mails := kind.mailKind()
	if !mails {
		return nil
	}
	// Deleting the notice, as its withdrawal does, deletes its message.
	return t.queueMail(ctx, OutboxMessage{Kind: k, User: user, Notice: notice, NotBefore: w.until})
}

// queueMail queues m in the transaction, through the log's MailQueue, as
// MailQueue.queue says: nothing with mail off, or for a recipient who
// does not receive m's kind.
func (t *logTx) queueMail(ctx context.Context, m OutboxMessage) error {
	return t.log.mail.queue(ctx, t.q, t.ops, m)
}

// nullable returns s as a column that may be NULL: NULL for "".
func nullable(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// List returns the newest SecurityPageEvents events in the security log
// of user, newest first, of those within SecurityLogRetention: what the
// security page shows. It checks the account's chain as it reads them, in
// the same snapshot of the database, and when the chain does not hold, it
// returns the events all the same, writing nothing: the operator hears of
// a broken chain from CheckChains, once a day, however often the page is
// viewed. But it leaves out those it cannot read at or after
// the first entry the chain cannot vouch for, and those not proven, as
// someone may have changed them. An event it cannot read that the chain vouches for, while it holds
// or before its first bad entry, is an error, as Pisati wrote it, and
// writes none such.
// An account with no events, or no account, has an empty log.
func (l *SecurityLog) List(ctx context.Context, user auth.UserID) ([]Event, error) {
	if err := l.Made(); err != nil {
		return nil, err
	}
	var rows []storedb.NewestSecurityEventsRow
	var found chainFound
	err := l.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if found, err = l.checkIn(ctx, q, user); err != nil {
			return err
		}
		rows, err = q.NewestSecurityEvents(ctx, storedb.NewestSecurityEventsParams{
			UserID: int64(user), After: l.oldest(), Most: SecurityPageEvents,
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("the security log cannot be read from the database: %w", err)
	}
	all := make([]storedb.AllSecurityEventsRow, 0, len(rows))
	for _, r := range rows {
		all = append(all, storedb.AllSecurityEventsRow(r))
	}
	return readable(all, found)
}

// readable returns the events rows hold, in their order, as a check of
// their account's chain found it: while the chain is broken it leaves out
// a row it cannot read at or after the first entry the chain cannot vouch
// for, as someone may have changed it, and it always leaves out one it
// cannot read among those that are not proven, the others of which it
// marks Unproven; any other row it cannot read is an error, as Pisati
// wrote it, and writes none such.
func readable(rows []storedb.AllSecurityEventsRow, found chainFound) ([]Event, error) {
	events := make([]Event, 0, len(rows))
	for _, r := range rows {
		e, err := eventOf(r)
		seq := auth.LogSeq(r.Seq)
		e.Unproven = seq <= found.unproven
		if err != nil && (e.Unproven || found.broken && seq >= found.first) {
			continue
		}
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// allIn returns every event in the security log of user within
// SecurityLogRetention, oldest first, as readable gives them: what the
// account's export holds, which the retention bounds. It checks the
// account's chain in the transaction q runs in, the same snapshot, and
// returns what it found; it writes no operator's record, which its caller
// writes once the transaction has committed.
func (l *SecurityLog) allIn(ctx context.Context, q *storedb.Queries, user auth.UserID) ([]Event, chainFound, error) {
	found, err := l.checkIn(ctx, q, user)
	if err != nil {
		return nil, chainFound{}, err
	}
	rows, err := q.AllSecurityEvents(ctx, storedb.AllSecurityEventsParams{UserID: int64(user), After: l.oldest()})
	if err != nil {
		return nil, chainFound{}, fmt.Errorf("the security log cannot be read from the database: %w", err)
	}
	events, err := readable(rows, found)
	if err != nil {
		return nil, chainFound{}, err
	}
	for _, r := range rows {
		if !found.broken && found.unproven > 0 && auth.LogSeq(r.Seq) == found.unproven+1 {
			found.provenFrom = time.UnixMilli(r.At).UTC()
		}
	}
	return events, found, nil
}

// oldest returns the time, in Unix milliseconds, at or before which an
// event is past SecurityLogRetention.
func (l *SecurityLog) oldest() int64 {
	return l.clock().Add(-SecurityLogRetention).UnixMilli()
}

// eventOf returns the Event a row of the security log holds, or an error
// when the row holds a spelling this Pisati does not write, or a detail
// its kind does not have. List's rows
// are converted to All's, whose columns they share.
func eventOf(r storedb.AllSecurityEventsRow) (Event, error) {
	var errs []error
	e := Event{At: time.UnixMilli(r.At).UTC()}
	var err error
	if e.Kind, err = parseSpelt(r.Kind, EventAccountCreated, "a kind of security event"); err != nil {
		errs = append(errs, err)
	}
	if e.Actor, err = parseActor(r.Actor); err != nil {
		errs = append(errs, err)
	}
	if r.Method.Valid {
		if e.Method, err = auth.ParseMethod(r.Method.String); err != nil {
			errs = append(errs, err)
		}
	}
	if r.Factor.Valid {
		if e.Factor, err = auth.ParseFactor(r.Factor.String); err != nil {
			errs = append(errs, err)
		}
	}
	if e.Detail, err = eventDetailOf(e, r.Detail); err != nil {
		errs = append(errs, err)
	}
	if r.AgentBrowser.Valid {
		if e.Agent.Browser, err = auth.ParseBrowser(r.AgentBrowser.String); err != nil {
			errs = append(errs, err)
		}
	}
	if r.AgentSystem.Valid {
		if e.Agent.System, err = auth.ParseSystem(r.AgentSystem.String); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Event{}, fmt.Errorf("an event in the security log cannot be read: %w", err)
	}
	return e, nil
}

// eventDetailOf returns the EventDetail that detail, a row's detail
// column, holds for e, whose Kind and Method are read, or an error when
// detail is not what the kind says it is: a role-changed's role, a
// reset's kind, the provider's name of an event of the provider, the
// token's name of an event of one token, and nothing for any other kind.
func eventDetailOf(e Event, detail sql.NullString) (EventDetail, error) {
	switch {
	case e.Kind == EventRoleChanged && detail.Valid:
		role, err := account.ParseRole(detail.String)
		return DetailRole(role), err
	case e.Kind == EventRoleChanged:
		return EventDetail{}, errors.New("a role change holds no role")
	case e.Kind == EventReset && detail.Valid:
		k, err := parseSpelt(detail.String, ResetPassword, "a kind of reset")
		return DetailReset(k), err
	case e.Kind == EventReset:
		return EventDetail{}, errors.New("a reset holds no kind")
	case e.ofProvider() && detail.Valid && providerName(detail.String):
		return EventDetail{provider: detail.String}, nil
	case e.ofProvider():
		return EventDetail{}, fmt.Errorf("an event of the kind %s holds no provider's name of 1 to %d characters",
			e.Kind, config.MaxProviderNameChars)
	case e.ofToken():
		return tokenDetailOf(e, detail)
	case detail.Valid:
		return EventDetail{}, fmt.Errorf("an event of the kind %s holds a detail, which that kind does not have",
			e.Kind)
	}
	return EventDetail{}, nil
}

// tokenDetailOf returns the EventDetail that detail holds for e, an event
// of one token: the token's name, as apitoken.NewName takes it, or an
// error for none, or text that is not one.
func tokenDetailOf(e Event, detail sql.NullString) (EventDetail, error) {
	n, err := apitoken.NewName(detail.String)
	if !detail.Valid || err != nil || n.String() != detail.String {
		return EventDetail{}, fmt.Errorf("an event of the kind %s holds no token's name", e.Kind)
	}
	return DetailToken(n), nil
}

// Sweep deletes every event that is SecurityLogRetention old or older,
// and returns how many it deleted. It deletes each account's oldest first,
// by their numbers, at most 500 in each write transaction, and in that
// transaction moves the account's head on to say so, as sweepAccount
// does. An old event that a younger one comes ahead of waits for it, so
// that a chain loses only its start. On an error it returns the error and
// how many it had deleted before it.
func (l *SecurityLog) Sweep(ctx context.Context) (int, error) {
	if err := l.Made(); err != nil {
		return 0, err
	}
	before := l.oldest()
	n, err := sweepInBatches(ctx, l.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return l.sweepBatch(ctx, q, before)
	})
	if err != nil {
		return n, fmt.Errorf("the security events past their retention cannot be deleted from the database: %w", err)
	}
	return n, nil
}
