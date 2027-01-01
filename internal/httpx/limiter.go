// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/pisati-platform/pisati/internal/explain"
)

// ErrInvalid is a value its rule refuses: options given to NewLimiter.
// Every error the package returns for one wraps it and says which rule.
var ErrInvalid = errors.New("invalid")

// bug ends the message of what only a mistake in Pisati's code does.
const bug = "which is a bug in Pisati"

// badOptions is the error for options that the constructor named made
// gives, whose field breaks its rule, as format and args say: Pisati
// gives its options in code, so it is a bug.
func badOptions(made, format string, args ...any) error {
	return explain.New(ErrInvalid, "%s was given options whose %s, %s", made, fmt.Sprintf(format, args...), bug)
}

// Rate is how many events happen in a second.
type Rate float64

// networkFactor is how many times as many tokens an IPv6 /48's bucket
// holds, and how many times as fast it refills, as a client's.
const networkFactor = 8

// maxBurst is the largest Burst a Limiter takes: the largest for which a
// /48's bucket, networkFactor times as deep, still counts its tokens
// exactly in a float64, and holds them in an int.
const maxBurst = 1 << 50

// maxRate is the fastest Rate a Limiter takes: one at which even a /48's
// bucket gains at most one token a nanosecond.
const maxRate = Rate(time.Second) / networkFactor

// LimiterOptions are how a Limiter limits. NewLimiter refuses options with
// any field outside its range, the zero LimiterOptions included.
// PageLimiterOptions, CSPReportLimiterOptions, SignInLimiterOptions,
// SignInDailyLimiterOptions, NewAccountLimiterOptions,
// SetupLimiterOptions, ResetLimiterOptions, SubscribeLimiterOptions, AutosaveLimiterOptions, PreviewLimiterOptions,
// EditorOpenLimiterOptions, EditorDrawLimiterOptions, ShareLimiterOptions, UnlockLimiterOptions, SearchLimiterOptions,
// InboxLimiterOptions, InboxHostLimiterOptions, DocumentLimiterOptions,
// WebFingerLimiterOptions, FollowLimiterOptions, FollowHostLimiterOptions and ImportLimiterOptions return the values
// Pisati limits with.
type LimiterOptions struct {
	// Rate is how fast a client's bucket refills, in requests a second.
	// Positive, and at most 125,000,000 a second, so that a /48's bucket,
	// 8 times as fast, gains at most one token a nanosecond.
	Rate Rate
	// Burst is how many requests a client's full bucket holds: how many a
	// client that has rested may make at once. At least 1, and at most
	// 2^50, so that a /48's bucket, 8 times as deep, counts its tokens
	// exactly.
	Burst int
	// MaxEntries is how many buckets the Limiter keeps at most: one for
	// each IPv4 address, and one for each IPv6 /64 and each IPv6 /48 that
	// requests come from, and one for each key AdmitKey is given. At
	// least 2, room for an IPv6 client's two.
	MaxEntries int
	// Idle is how long a bucket goes unused before the Limiter forgets it.
	// At least Burst / Rate, how long an empty bucket takes to fill, so
	// that a bucket is only forgotten once it is full again.
	Idle time.Duration
}

// PageLimiterOptions returns the LimiterOptions Pisati limits its pages
// with: 10 requests a second, in bursts of up to 40, in up to 65,536
// buckets, each forgotten after 10 minutes unused.
func PageLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 10, Burst: 40, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// CSPReportLimiterOptions returns the LimiterOptions Pisati limits CSP
// violation reports with: 1 a second, in bursts of up to 5, in up to
// 65,536 buckets, each forgotten after 10 minutes unused.
func CSPReportLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1, Burst: 5, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// SignInLimiterOptions returns the LimiterOptions Pisati limits every step
// of a sign-in with, beside the page limiter: 25 requests in 5 minutes, a
// token every 12 seconds in bursts of up to 25, in up to 65,536 buckets,
// each forgotten after 10 minutes unused.
func SignInLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 12, Burst: 25, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// NewAccountLimiterOptions returns the LimiterOptions Pisati limits the
// forms that make an account with, beside the page limiter: 5 requests an
// hour, a token every 12 minutes in bursts of up to 5, in up to 65,536
// buckets, each forgotten after an hour unused.
func NewAccountLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 720, Burst: 5, MaxEntries: 1 << 16, Idle: time.Hour}
}

// SignInDailyLimiterOptions returns the LimiterOptions Pisati limits
// every step of a sign-in with over a day, beside SignInLimiterOptions'
// 5 minutes, as one Limiter of both, made with NewLimiterOf: 200 requests
// a day, a token every 432 seconds in bursts of up to 200, in up to
// 65,536 buckets, each forgotten after a day unused.
func SignInDailyLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 432, Burst: 200, MaxEntries: 1 << 16, Idle: 24 * time.Hour}
}

// AutosaveLimiterOptions returns the LimiterOptions Pisati limits the
// pad's autosaves with, beside the page limiter: a request a second, in
// bursts of up to 60, room for a save every 2 seconds from two tabs, in
// up to 65,536 buckets, each forgotten after 10 minutes unused.
func AutosaveLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1, Burst: 60, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// PreviewLimiterOptions returns the LimiterOptions Pisati limits a
// writer's previews with, beside the page limiter, as each may draw
// maths: a request every 2 seconds, in bursts of up to 20, in up to
// 65,536 buckets, each forgotten after 10 minutes unused.
func PreviewLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.5, Burst: 20, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// EditorOpenLimiterOptions limits document and check calls by account:
// one token every 2 seconds, in bursts of up to 40, in up to 65,536
// buckets, each forgotten after 10 minutes unused.
func EditorOpenLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.5, Burst: 40, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// EditorDrawLimiterOptions limits drawing calls by account: two tokens
// a second, in bursts of up to 60, in up to 65,536 buckets, each forgotten
// after 10 minutes unused.
func EditorDrawLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 2, Burst: 60, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// ShareLimiterOptions returns the LimiterOptions Pisati limits the views
// of share links with, beside the page limiter: 30 requests in 5
// minutes, a token every 10 seconds in bursts of up to 30, in up to
// 65,536 buckets, each forgotten after 10 minutes unused.
func ShareLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.1, Burst: 30, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// UnlockLimiterOptions returns the LimiterOptions Pisati limits the
// guesses at a password blog's password with, beside the page limiter
// and each blog's own slowing: a guess every 10 seconds, in bursts of up
// to 10, room for a person who mistypes a few times, in up to 65,536
// buckets, each forgotten after 10 minutes unused.
func UnlockLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// SearchLimiterOptions returns the LimiterOptions Pisati limits searches
// with, beside the page limiter, as each reads the full-text indexes for
// up to 2 seconds: a search a second, in bursts of up to 10, in up to
// 65,536 buckets, each forgotten after 10 minutes unused.
func SearchLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1, Burst: 10, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// SetupLimiterOptions returns the LimiterOptions Pisati limits the setup
// page with, beside the page limiter: 5 requests in 5 minutes, a token a
// minute in bursts of up to 5, in up to 65,536 buckets, each forgotten
// after 10 minutes unused.
func SetupLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 60, Burst: 5, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// ResetLimiterOptions returns the LimiterOptions Pisati limits the form
// that asks for a password reset link with, by the visitor's address,
// beside the page limiter, as a person resets rarely: a request a minute,
// in bursts of up to 5, in up to 65,536 buckets, each forgotten after 10
// minutes unused.
func ResetLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 60, Burst: 5, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// SubscribeLimiterOptions returns the LimiterOptions Pisati limits a
// blog's subscribe form with, by the visitor's address, beside the page
// limiter, as Follow's: a request every 10 seconds, in bursts of up to
// 10, in up to 65,536 buckets, each forgotten after 10 minutes unused.
func SubscribeLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// InboxLimiterOptions returns the LimiterOptions Pisati limits the posts
// to its inboxes with, by the address they come from, in place of the
// page limiter, as a busy server delivers in bursts from one address: 20
// requests a second, in bursts of up to 200, in up to 65,536 buckets,
// each forgotten after 10 minutes unused.
func InboxLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 20, Burst: 200, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// InboxHostLimiterOptions returns the LimiterOptions Pisati limits the
// posts to its inboxes with by the host of the server that signed them,
// beside InboxLimiterOptions, so that one server spread over many
// addresses is bounded too: 10 requests a second, in bursts of up to 100,
// in up to 4,096 buckets, one for each host (AdmitKey), each forgotten
// after 10 minutes unused.
func InboxHostLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 10, Burst: 100, MaxEntries: 1 << 12, Idle: 10 * time.Minute}
}

// DocumentLimiterOptions returns the LimiterOptions Pisati limits the
// requests for its ActivityPub documents with, in place of the page
// limiter: the page limiter's 10 requests a second, in deeper bursts of
// up to 100, in up to 65,536 buckets, each forgotten after 10 minutes
// unused.
func DocumentLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 10, Burst: 100, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// WebFingerLimiterOptions returns the LimiterOptions Pisati limits
// WebFinger and NodeInfo with, in place of the page limiter, as a lookup
// is one request for each account searched: 5 requests a second, in
// bursts of up to 50, in up to 65,536 buckets, each forgotten after 10
// minutes unused.
func WebFingerLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 5, Burst: 50, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// FollowLimiterOptions returns the LimiterOptions Pisati limits a
// reader's follows of a blog from another server with, by the reader's
// address, beside the page limiter, as a person follows a few blogs at a
// time: a follow every 10 seconds, in bursts of up to 10, in up to 65,536
// buckets, each forgotten after 10 minutes unused.
func FollowLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// FollowHostLimiterOptions returns the LimiterOptions Pisati limits the
// Follow form's lookups of one reader's server with, by the server's host
// (AdmitKey), so that Pisati never sends one server more than a reader
// would: a lookup a second, in bursts of up to 30, in up to 4,096
// buckets, one for each host, each forgotten after 10 minutes unused.
func FollowHostLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1, Burst: 30, MaxEntries: 1 << 12, Idle: 10 * time.Minute}
}

// APITokenLimiterOptions returns the LimiterOptions Pisati limits the
// calls made with each API token with, by the token (AdmitKey), beside
// the page limiter, room for a script that syncs a blog: 5 calls a
// second, in bursts of up to 100, in up to 65,536 buckets, each
// forgotten after 10 minutes unused.
func APITokenLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 5, Burst: 100, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// APIBadTokenLimiterOptions returns the LimiterOptions Pisati limits the
// API calls that bring no token, or one that is no use, with, by the
// caller's address, beside the page limiter, as SignInLimiterOptions
// limits sign-ins: a call every 12 seconds, in bursts of up to 25, in up
// to 65,536 buckets, each forgotten after 10 minutes unused.
func APIBadTokenLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 12, Burst: 25, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// ImportLimiterOptions returns the LimiterOptions Pisati limits the
// imports of files with, by the account that sends them (AdmitKey),
// beside the page limiter: an import a minute, in bursts of up to 10, in
// up to 65,536 buckets, each forgotten after 10 minutes unused.
func ImportLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 60, Burst: 10, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}

// rule is how one kind of bucket fills: limit tokens a second, to as many
// as burst holds.
type rule struct {
	limit rate.Limit
	burst int
}

// newRule returns the rule of a bucket that holds factor times burst
// tokens and gains factor times r of them a second. r and burst are in
// their ranges, and factor is positive.
func newRule(r Rate, burst, factor int) rule {
	return rule{limit: rate.Limit(float64(r) * float64(factor)), burst: burst * factor}
}

// fillTime returns how long an empty bucket of Rate r and the given burst
// takes to fill, as x/time/rate counts it: cut to a whole nanosecond, and
// false when a Duration cannot hold it. r and burst are in their ranges.
func fillTime(r Rate, burst int) (time.Duration, bool) {
	d := float64(burst) / float64(r) * float64(time.Second)
	// float64(math.MaxInt64) is 2⁶³, which no Duration holds, and which
	// a conversion would wrap or saturate.
	if !(d < float64(math.MaxInt64)) {
		return 0, false
	}
	return time.Duration(d), true
}

// problems returns an error for each field of o outside its range, o
// being given to the constructor made.
func (o LimiterOptions) problems(made string) []error {
	var errs []error
	// NaN fails both comparisons, and +Inf the second.
	rateOK := o.Rate > 0 && o.Rate <= maxRate
	if !rateOK {
		errs = append(errs, badOptions(made, "Rate is %v, but it must be above 0 and at most %v", o.Rate, maxRate))
	}
	burstOK := o.Burst >= 1 && o.Burst <= maxBurst
	if !burstOK {
		errs = append(errs, badOptions(made, "Burst is %d, but it must be at least 1 and at most %d, so that "+
			"a /48's bucket counts its tokens exactly", o.Burst, maxBurst))
	}
	if o.MaxEntries < 2 {
		errs = append(errs, badOptions(made, "MaxEntries is %d, but it must be at least 2, room for the two buckets "+
			"of an IPv6 client", o.MaxEntries))
	}
	switch {
	case o.Idle <= 0:
		errs = append(errs, badOptions(made, "Idle is %v, but it must be longer than 0", o.Idle))
	case rateOK && burstOK:
		// A /48's bucket fills as fast as a /64's: 8 times the tokens
		// at 8 times the rate.
		if fill, ok := fillTime(o.Rate, o.Burst); !ok || o.Idle < fill {
			errs = append(errs, badOptions(made, "Idle is %v, but it must be no shorter than Burst / Rate, the time "+
				"an empty bucket takes to fill", o.Idle))
		}
	}
	return errs
}

// Limiter limits how often each client is served, with token buckets: a
// request takes a token from each of its client's buckets, and one that
// finds any of them empty is refused. An IPv4 client has one bucket, its
// address's, which holds LimiterOptions.Burst tokens and refills at Rate.
// An IPv6 client has two. Its /64's bucket is like an IPv4 address's,
// as a client can move freely within its /64. Its /48's, which every /64
// in the /48 shares, holds and refills 8 times as many, so that one
// holder of a /48 cannot spend a burst for each of its /64s. Requests
// with no client address, or an invalid one, share one bucket. A refused
// request makes no bucket, so that a client refused cannot crowd others
// out of the table with buckets for addresses it never had served. Make
// a Limiter with NewLimiter, or one of several bands with NewLimiterOf.
// The zero Limiter limits nothing: its Middleware is a bug, and panics.
//
// A Limiter made with NewLimiterOf limits by several bands at once, each
// with buckets of its own as LimiterOptions describe, such as a few
// minutes' and a day's: a request is served only when every band's
// buckets of its client have a token, a refused one takes a token from
// none of them, and it is told to wait the longest of the waits that
// refused it, so that the stricter limit answers.
//
// The table of buckets is bounded, and starts no goroutine to keep it
// so. Each band holds at most its MaxEntries buckets, of both kinds, in a
// list of its own, so that no band's buckets crowd another's. A bucket
// unused for its band's Idle is forgotten, which costs its client
// nothing, as it is full by then: each request forgets up to 64 such
// buckets of each band, those used longest ago first. A new bucket that
// finds its band full of buckets used within Idle takes the place of the
// band's one used longest ago, which is full again if its client
// returns, so that new clients are never all refused.
//
// A Limiter may also limit by a key of the caller's, such as the host of
// the server that signed a request, with AdmitKey: each key has a bucket
// of its own in each band, as an IPv4 address does, apart from every
// client's, and counted in the band's MaxEntries with them.
type Limiter struct {
	// bands are how the Limiter's buckets fill, and where each band's are
	// listed, one band for each LimiterOptions it was made with.
	bands []*band
	clock func() time.Time

	mu sync.Mutex
	// now is the Limiter's own time, which moves on as far as the clock
	// has moved forward since read, its last reading, and never goes back.
	// ticked is whether the clock has been read yet.
	read, now time.Time
	ticked    bool
	buckets   map[bucketKey]*bucket
}

// band is one LimiterOptions of a Limiter: client is how a bucket of an
// IPv4 address or an IPv6 /64 fills, and network how an IPv6 /48's does;
// idle is how long a bucket of the band goes unused before it is
// forgotten, and maxEntries how many it holds at most. count is how many
// it holds, and newest and oldest end the list of them in the order they
// were last used, which is also the order of their seen times. Its
// buckets are changed with the Limiter's mutex held.
type band struct {
	client, network rule
	idle            time.Duration
	maxEntries      int
	count           int
	newest, oldest  *bucket
}

// bucketKey names a bucket: the band it is of, and the client or network
// it counts, or, when keyed, the key AdmitKey was given, so that no key,
// the empty one included, shares a bucket with a client.
type bucketKey struct {
	band   int
	prefix netip.Prefix
	keyed  bool
	key    string
}

// bucket is one token bucket: x/time/rate's, which counts the tokens, and
// the links of its band's list, which keep the band bounded. Every call
// on lim is made with the Limiter's own time, as rate's methods that read
// the clock are banned.
type bucket struct {
	key          bucketKey
	lim          *rate.Limiter
	seen         time.Time
	newer, older *bucket
}

// claim is a bucket a request needs a token from, and how it fills.
type claim struct {
	key  bucketKey
	rule rule
}

// NewLimiter returns a Limiter that limits by o, reading the time from
// clock. The Limiter reads clock once for each request, from the
// request's goroutine, so it must be safe for concurrent use, as time.Now
// is. The Limiter's own time moves on as far as clock moves forward: a
// clock that goes back hands out no token, and from where it went back
// to, time counts again.
//
// NewLimiter returns an error wrapping ErrInvalid, naming every problem
// at once, when clock is nil or o has a field outside its range.
func NewLimiter(o LimiterOptions, clock func() time.Time) (*Limiter, error) {
	return newLimiter("httpx.NewLimiter", clock, []LimiterOptions{o})
}

// NewLimiterOf returns a Limiter that limits by every one of bands at
// once, as Limiter describes, reading the time from clock, as NewLimiter
// does. It returns an error wrapping ErrInvalid, naming every problem at
// once, when clock is nil, bands holds none, or a band has a field outside
// its range.
func NewLimiterOf(clock func() time.Time, bands ...LimiterOptions) (*Limiter, error) {
	return newLimiter("httpx.NewLimiterOf", clock, bands)
}

// newLimiter is NewLimiter and NewLimiterOf, named made in their errors.
func newLimiter(made string, clock func() time.Time, bands []LimiterOptions) (*Limiter, error) {
	var errs []error
	if len(bands) == 0 {
		errs = append(errs, explain.New(ErrInvalid, "%s was given no options to limit by, %s", made, bug))
	}
	l := &Limiter{clock: clock, buckets: make(map[bucketKey]*bucket)}
	for _, o := range bands {
		errs = append(errs, o.problems(made)...)
		l.bands = append(l.bands, &band{
			client: newRule(o.Rate, o.Burst, 1), network: newRule(o.Rate, o.Burst, networkFactor), idle: o.Idle,
			maxEntries: o.MaxEntries,
		})
	}
	if clock == nil {
		errs = append(errs, explain.New(ErrInvalid, "%s was given no clock, %s", made, bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return l, nil
}

// Middleware returns the middleware that serves a request only when each
// of its client's buckets, as ip finds the client, has a token to spend.
// A request refused gets Cache-Control: no-store, as the refusal answers
// that client alone, and a Retry-After of the whole seconds, rounded up,
// until every bucket that refused it has a token again; refuse then
// answers it as RefusedTooMany, and it never reaches the handler. A
// refused request takes no token from any bucket. A nil ip or refuse, or
// a Limiter not made by NewLimiter, is a bug, and Middleware panics on it.
func (l *Limiter) Middleware(ip ClientIP, refuse Refuser) Middleware {
	return l.middleware("httpx.Limiter.Middleware", ip, refuse, func(*http.Request) bool { return false })
}

// MiddlewareSkipping returns the middleware Middleware returns, but for
// the requests skip reports true for, which it serves at once, taking no
// token and refusing none: for routes that a limiter of their own limits
// in place of l. A nil ip, refuse or skip, or a Limiter not made by
// NewLimiter, is a bug, and MiddlewareSkipping panics on it.
func (l *Limiter) MiddlewareSkipping(ip ClientIP, refuse Refuser, skip func(*http.Request) bool) Middleware {
	if skip == nil {
		panic("httpx.Limiter.MiddlewareSkipping was given no skip, " + bug)
	}
	return l.middleware("httpx.Limiter.MiddlewareSkipping", ip, refuse, skip)
}

// middleware is Middleware and MiddlewareSkipping, named made in their
// panics.
func (l *Limiter) middleware(made string, ip ClientIP, refuse Refuser, skip func(*http.Request) bool) Middleware {
	if l == nil || l.buckets == nil {
		panic(made + " was called on a Limiter that httpx.NewLimiter did not make, " + bug)
	}
	if ip == nil {
		panic(made + " was given no ClientIP, " + bug)
	}
	if refuse == nil {
		panic(made + " was given no Refuser, " + bug)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skip(r) {
				next.ServeHTTP(w, r)
				return
			}
			if wait, ok := l.admit(r, ip); !ok {
				RefuseTooMany(w, r, wait, refuse)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RefuseTooMany answers r, which a limiter refused, as Middleware answers
// one: with a Retry-After of wait's whole seconds, rounded up, and
// Cache-Control: no-store, as the refusal answers that client alone; then
// refuse answers it as RefusedTooMany. It is for a handler that spends
// from a Limiter itself, with Admit or AdmitKey. A nil refuse is a bug,
// and RefuseTooMany panics on it.
func RefuseTooMany(w http.ResponseWriter, r *http.Request, wait time.Duration, refuse Refuser) {
	if refuse == nil {
		panic("httpx.RefuseTooMany was given no Refuser, " + bug)
	}
	w.Header().Set("Retry-After", strconv.FormatInt(wholeSeconds(wait), 10))
	w.Header().Set("Cache-Control", "no-store")
	refuse.Refuse(w, r, RefusedTooMany)
}

// Admit takes a token from each of r's client's buckets, as ip finds the
// client, and reports whether it took them, as Middleware does before it
// serves a request: for a handler that spends from l only on one of its
// outcomes, as when a sign-in makes an account. When it refuses, it
// returns how long until every bucket that refused has a token again, and
// takes none. A nil ip, or a Limiter not made by NewLimiter, is a bug,
// and Admit panics on it.
func (l *Limiter) Admit(r *http.Request, ip ClientIP) (time.Duration, bool) {
	if l == nil || l.buckets == nil {
		panic("httpx.Limiter.Admit was called on a Limiter that httpx.NewLimiter did not make, " + bug)
	}
	if ip == nil {
		panic("httpx.Limiter.Admit was given no ClientIP, " + bug)
	}
	return l.admit(r, ip)
}

// AdmitKey takes a token from each band's bucket of key, and reports
// whether it took them: for a limit by something other than the client's
// address, such as the host of the server that signed a request. Each key
// has buckets of its own, as LimiterOptions describe an IPv4 address's,
// apart from every other key's and from every client's. When it refuses,
// it returns how long until every bucket that refused has a token again,
// and takes none. A Limiter not made by NewLimiter is a bug, and
// AdmitKey panics on it.
func (l *Limiter) AdmitKey(key string) (time.Duration, bool) {
	if l == nil || l.buckets == nil {
		panic("httpx.Limiter.AdmitKey was called on a Limiter that httpx.NewLimiter did not make, " + bug)
	}
	claims := make([]claim, 0, len(l.bands))
	for i, b := range l.bands {
		claims = append(claims, claim{key: bucketKey{band: i, keyed: true, key: key}, rule: b.client})
	}
	return l.take(claims...)
}

// Len returns how many buckets l keeps, of every band: never more than
// the sum of its bands' MaxEntries. The zero Limiter keeps none.
func (l *Limiter) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// admit takes a token from each bucket of r's client, as ip finds it, in
// every band, and reports whether each had one. When one did not, it
// returns how long until all do.
func (l *Limiter) admit(r *http.Request, ip ClientIP) (time.Duration, bool) {
	a, ok := ip(r)
	a = plain(a)
	claims := make([]claim, 0, 2*len(l.bands))
	for i, b := range l.bands {
		at := func(p netip.Prefix, rl rule) claim {
			return claim{key: bucketKey{band: i, prefix: p}, rule: rl}
		}
		switch {
		case !ok || !a.IsValid():
			claims = append(claims, at(netip.Prefix{}, b.client))
		case a.Is4():
			claims = append(claims, at(netip.PrefixFrom(a, 32), b.client))
		default:
			claims = append(claims, at(netip.PrefixFrom(a, 64).Masked(), b.client),
				at(netip.PrefixFrom(a, 48).Masked(), b.network))
		}
	}
	return l.take(claims...)
}

// sweepBatch bounds how many idle buckets one request forgets, so that no
// request pays for a long quiet spell at once.
const sweepBatch = 64

// take spends a token from the bucket of each claim, when every one has
// a token, and reports whether they did. When one did not, it takes none,
// and returns how long until every one has a token. A claim with no
// bucket yet has a full one, which is made only when the request is let
// through.
func (l *Limiter) take(claims ...claim) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.tick()
	l.sweep(now)
	held := make([]*bucket, len(claims))
	var reserved []*rate.Reservation
	var wait time.Duration
	for i, c := range claims {
		if b, ok := l.buckets[c.key]; ok {
			held[i] = b
			// Rate gives every reservation its token, to be waited
			// for, so that the wait is the reservation's delay.
			r := b.lim.ReserveN(now, 1)
			reserved = append(reserved, r)
			wait = max(wait, r.DelayFrom(now))
		}
	}
	// Buckets that exist are used, refused or not, so that a busy
	// client's are kept, and the list stays in the order of seen.
	for _, b := range held {
		if b != nil {
			l.use(b, now)
		}
	}
	if wait > 0 {
		// Nothing else can touch the buckets while l.mu is held, so
		// each cancelled reservation gives back all of its token.
		for _, r := range reserved {
			r.CancelAt(now)
		}
		return wait, false
	}
	for i, c := range claims {
		if held[i] == nil {
			// Every bucket held was just used, so this evicts none of
			// them: each band's MaxEntries leaves room for the two a
			// request may claim of it.
			l.add(c, now)
		}
	}
	return 0, true
}

// tick reads the clock, and returns the Limiter's time: moved on as far as
// the clock has moved forward since its last reading, if it has. It is
// called with l.mu held, so that readings are ordered as the requests
// that make them.
func (l *Limiter) tick() time.Time {
	c := l.clock()
	if !l.ticked {
		l.read, l.now, l.ticked = c, c, true
		return c
	}
	if d := c.Sub(l.read); d > 0 {
		l.now = l.now.Add(d)
	}
	l.read = c
	return l.now
}

// use makes b the bucket of its band used last, at now.
func (l *Limiter) use(b *bucket, now time.Time) {
	l.unlink(b)
	b.seen = now
	l.pushNewest(b)
}

// add makes the bucket of c, used at now, and spends its first token:
// it starts full, and holds at least one. It forgets the bucket of c's
// band used longest ago when the band is full.
func (l *Limiter) add(c claim, now time.Time) {
	if bd := l.bands[c.key.band]; bd.count >= bd.maxEntries {
		l.remove(bd.oldest)
	}
	b := &bucket{key: c.key, lim: rate.NewLimiter(c.rule.limit, c.rule.burst), seen: now}
	b.lim.AllowN(now, 1)
	l.buckets[c.key] = b
	l.pushNewest(b)
}

// sweep forgets, in each band, up to sweepBatch of its buckets unused for
// its idle by now, those used longest ago first.
func (l *Limiter) sweep(now time.Time) {
	for _, bd := range l.bands {
		for range sweepBatch {
			b := bd.oldest
			if b == nil || now.Sub(b.seen) < bd.idle {
				break
			}
			l.remove(b)
		}
	}
}

// remove forgets b.
func (l *Limiter) remove(b *bucket) {
	l.unlink(b)
	delete(l.buckets, b.key)
}

// unlink takes b out of its band's list.
func (l *Limiter) unlink(b *bucket) {
	bd := l.bands[b.key.band]
	if b.newer != nil {
		b.newer.older = b.older
	} else {
		bd.newest = b.older
	}
	if b.older != nil {
		b.older.newer = b.newer
	} else {
		bd.oldest = b.newer
	}
	b.newer, b.older = nil, nil
	bd.count--
}

// pushNewest puts b at the newest end of its band's list.
func (l *Limiter) pushNewest(b *bucket) {
	bd := l.bands[b.key.band]
	b.older = bd.newest
	if bd.newest != nil {
		bd.newest.newer = b
	}
	bd.newest = b
	if bd.oldest == nil {
		bd.oldest = b
	}
	bd.count++
}

// wholeSeconds returns d, which is positive, in whole seconds, rounded
// up.
func wholeSeconds(d time.Duration) int64 {
	s := int64(d / time.Second)
	if d%time.Second != 0 {
		s++
	}
	return s
}

// AppEndpointLimiterOptions limits code exchanges and revocations by address.
func AppEndpointLimiterOptions() LimiterOptions {
	return LimiterOptions{Rate: 1.0 / 12, Burst: 25, MaxEntries: 1 << 16, Idle: 10 * time.Minute}
}
