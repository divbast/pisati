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
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The fields of the form that makes a token, as it and the API name them.
const (
	// FieldTokenName is the token's name.
	FieldTokenName Field = "token-name"
	// FieldTokenScopes is what the token may do.
	FieldTokenScopes Field = "scopes"
	// FieldTokenBlogs is which blogs the token reaches.
	FieldTokenBlogs Field = "blogs"
	// FieldTokenLife is how long the token works.
	FieldTokenLife Field = "life"
)

// The ways the site refuses a new token, each wrapped in a
// *ConflictError.
var (
	// ErrTooManyTokens is a new token asked for by an account that has
	// apitoken.MaxLive live tokens.
	ErrTooManyTokens = errors.New("the account has as many live tokens as it may have")
	// ErrTokensOff is a new token asked for while the site has both its API
	// and writing apps off, so that nothing would take it.
	ErrTokensOff = errors.New("the API and writing apps are turned off on this site, so new tokens can't be made")
	// ErrTokenMade is a form sent again, by its key, after it made a token.
	ErrTokenMade = errors.New("this form already made a token")
)

// TokenRequest is the form that makes a token, as a request gave it: its
// name; the scopes, as apitoken.Scope spells them; whether it reaches
// every blog of the account, now and later, or only Blogs, by their
// public IDs; and its life, as apitoken.Life spells it. Key is the key
// the form holds, so that the same form sent twice makes one token; each
// request with the zero Key makes a token of its own.
type TokenRequest struct {
	Key      CreateKey
	Name     string
	Scopes   []string
	AllBlogs bool
	Blogs    []account.PublicID
	Life     string
}

// MadeToken is a token just made: its secret, which its writer sees
// once and the site never keeps, and when it stops working. The secret
// redacts itself wherever it is formatted.
type MadeToken struct {
	Secret apitoken.Secret
	Ends   time.Time
}

// TokenBlog is one blog a token is limited to: its public ID, which the
// API names it by, and its name, which the token pages and the export
// show. The editing defaults let a writing app make posts without
// permission to read the blog.
type TokenBlog struct {
	PublicID account.PublicID
	Name     blog.Name
	Lang     string             `json:"-"`
	Dir      render.Dir         `json:"-"`
	Maths    render.MathsSwitch `json:"-"`
	Zone     string             `json:"-"`
}

// TokenInfo is a token as its account sees it, never its secret or its
// digest: its public ID and name, what it may do, whether it reaches
// every blog of its account, or only Blogs, those of its blogs that
// still are, when it was made and when it ends, when it was last used,
// the zero time for never, and its Standing; EndedAt is when it stopped
// working, the zero time while it is Live.
type TokenInfo struct {
	App      ClientRef
	PublicID account.PublicID
	Name     apitoken.Name
	Scopes   apitoken.Scopes
	AllBlogs bool
	Blogs    []TokenBlog
	Made     time.Time
	Ends     time.Time
	LastUsed time.Time
	Standing apitoken.Standing
	EndedAt  time.Time
}

// TokenList is an account's tokens as List read them, live or ended, the
// newest first, and At, when it read them, by the use case's clock: the
// time the token pages say a last use was so long before.
type TokenList struct {
	Tokens []TokenInfo
	At     time.Time
}

// TokensDeps is what NewTokens builds Tokens from, each required: the
// store its transactions run in; Log, the security log a token's making,
// revocation and refused use are recorded in, whose MailQueue queues the
// mail that tells of a new token; Clock; Rand, which secrets and public
// IDs are drawn from, safe for concurrent use, as crypto/rand's Reader
// is; and Logger, the operator's log, which hears of every refused token.
type TokensDeps struct {
	Store  *store.Store
	Log    *SecurityLog
	Clock  func() time.Time
	Rand   io.Reader
	Logger *slog.Logger
}

// Tokens makes an account's personal tokens, lists and revokes those and
// its writing apps' tokens, finds the token a call presents, and sweeps
// the tokens long ended. A token is 256 random bits, of which the database
// holds only the SHA-256, so a copy of the database makes no call. Its
// methods are safe for concurrent use. The zero Tokens has no database:
// its methods return an error.
type Tokens struct {
	store  *store.Store
	log    *SecurityLog
	clock  func() time.Time
	rnd    io.Reader
	logger *slog.Logger
}

// NewTokens returns the Tokens d describes, or an error naming each of
// d's fields that is missing.
func NewTokens(d TokensDeps) (*Tokens, error) {
	if err := missingDeps("app.NewTokens", "TokensDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Log", "a SecurityLog that NewSecurityLog made", d.Log.Made() != nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Rand", "a random source", d.Rand == nil},
		depNeed{"Logger", "a logger", d.Logger == nil},
	); err != nil {
		return nil, err
	}
	return &Tokens{store: d.Store, log: d.Log, clock: d.Clock, rnd: d.Rand, logger: d.Logger}, nil
}

// Made returns nil for Tokens that NewTokens made, and an error for any
// other, the zero Tokens and a nil one among them.
func (t *Tokens) Made() error {
	if t == nil || t.store == nil {
		return errors.New("app.Tokens was used without app.NewTokens, " + bug)
	}
	return nil
}

// tokenForm is a TokenRequest parsed: the token's name, scopes, life,
// and the public IDs of its blogs, each once, none when it reaches all.
type tokenForm struct {
	name   apitoken.Name
	scopes apitoken.Scopes
	life   apitoken.Life
	all    bool
	blogs  []account.PublicID
}

// parseTokenRequest returns r parsed, or the *InvalidError of the first
// field it refuses: a name that is not one, no scope or one that is
// none, all blogs and some blogs together or neither, and a life that is
// not offered.
func parseTokenRequest(r TokenRequest) (tokenForm, error) {
	var f tokenForm
	var err error
	if f.name, err = apitoken.NewName(r.Name); err != nil {
		reason := Malformed
		switch trimmed := strings.TrimSpace(r.Name); {
		case trimmed == "":
			reason = Required
		case utf8.RuneCountInString(trimmed) > apitoken.MaxNameChars:
			reason = TooLong
		}
		return tokenForm{}, &InvalidError{Field: FieldTokenName, Reason: reason}
	}
	scopes := make([]apitoken.Scope, 0, len(r.Scopes))
	for _, s := range r.Scopes {
		sc, ok := apitoken.ParseScope(s)
		if !ok {
			return tokenForm{}, &InvalidError{Field: FieldTokenScopes, Reason: NotAllowed}
		}
		scopes = append(scopes, sc)
	}
	if f.scopes, err = apitoken.NewScopes(scopes...); err != nil {
		return tokenForm{}, &InvalidError{Field: FieldTokenScopes, Reason: Required}
	}
	switch f.all = r.AllBlogs; {
	case f.all && len(r.Blogs) > 0:
		return tokenForm{}, &InvalidError{Field: FieldTokenBlogs, Reason: NotAllowed}
	case !f.all && len(r.Blogs) == 0:
		return tokenForm{}, &InvalidError{Field: FieldTokenBlogs, Reason: Required}
	}
	for _, id := range r.Blogs {
		if !slices.Contains(f.blogs, id) {
			f.blogs = append(f.blogs, id)
		}
	}
	var ok bool
	if f.life, ok = apitoken.ParseLife(r.Life); !ok {
		return tokenForm{}, &InvalidError{Field: FieldTokenLife, Reason: NotAllowed}
	}
	return f, nil
}

// Make makes a token of the account of s from r, which needs a full
// session that signed in within auth.StepUpWindow and has not ended
// since it was loaded: *UnauthenticatedError for none, or one ended,
// *ForbiddenError for one that may do less, and
// *StepUpRequiredError for one that signed in longer ago. Each field r
// gives that its rule refuses is an *InvalidError of that field: a name
// that is not 1 to apitoken.MaxNameChars characters of one line; no
// scope, or one that is none; all blogs and some together, or neither,
// and among some a blog that is not the account's own, alike with none;
// and a life that is not offered. With the site's API and writing apps off it is a
// *ConflictError wrapping ErrTokensOff, and with apitoken.MaxLive live
// tokens one wrapping ErrTooManyTokens. A request whose Key made a token
// of the account before, while that token is kept, live or ended, is
// one wrapping ErrTokenMade. In one write transaction it
// stores the token's digest, never the token, records token-made in the
// account's security log, and queues the mail that tells the account's
// confirmed address of it; a refusal writes none of them.
func (t *Tokens) Make(ctx context.Context, s Session, r TokenRequest) (MadeToken, error) {
	if err := t.Made(); err != nil {
		return MadeToken{}, err
	}
	now := t.clock()
	if err := sensitive(s, now); err != nil {
		return MadeToken{}, err
	}
	user, _ := s.User()
	f, err := parseTokenRequest(r)
	if err != nil {
		return MadeToken{}, err
	}
	var public account.PublicID
	if r.Key != (CreateKey{}) {
		// The token's own row records that the form was sent. The hash
		// keeps the browser from choosing a public ID, and the account in
		// it keeps one account's key from another's tokens.
		if public, err = account.NewPublicID(CreateKeyOf(s.Account().PublicID, string(r.Key[:]))); err != nil {
			return MadeToken{}, fmt.Errorf("a new token's public ID cannot be made: %w", err)
		}
	}
	var made MadeToken
	err = inTx(ctx, t.store, func(q *storedb.Queries, ops *opLog) error {
		if err := sessionLiveIn(ctx, q, s); err != nil {
			return err
		}
		if err := tokenNotMade(ctx, q, user, public); err != nil {
			return err
		}
		blogs, err := tokenMayBegin(ctx, q, user, f, now)
		if err != nil {
			return err
		}
		made, _, err = t.makeIn(ctx, t.log.in(q, ops), tokenGrant{
			public: public, form: f, user: user, blogs: blogs, agent: s.Agent(),
		}, now)
		return err
	})
	if err != nil {
		return MadeToken{}, err
	}
	return made, nil
}

// tokenNotMade returns nil when user has no token whose public ID is
// public, the zero one among them, and a *ConflictError wrapping
// ErrTokenMade when there is one.
func tokenNotMade(ctx context.Context, q *storedb.Queries, user auth.UserID, public account.PublicID) error {
	_, err := q.TokenOfUser(ctx, storedb.TokenOfUserParams{PublicID: public.String(), UserID: int64(user)})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a token cannot be looked up in the database: %w", err)
	}
	return fmt.Errorf("%w: %w", &ConflictError{}, ErrTokenMade)
}

// tokenGrant is a token to make: public is its public ID, the zero one to
// draw it.
type tokenGrant struct {
	public account.PublicID
	form   tokenForm
	user   auth.UserID
	blogs  []int64
	agent  auth.Agent
	app    ClientRef
}

// makeIn writes the same grant and notification for either kind of token.
// The caller has checked ownership and the live limit in this transaction.
func (t *Tokens) makeIn(ctx context.Context, log *logTx, g tokenGrant, now time.Time) (MadeToken, int64, error) {
	f, user := g.form, g.user
	ends := f.life.End(now)
	if ends.Sub(now) > apitoken.LongestLife {
		return MadeToken{}, 0, fmt.Errorf("a token's life of %s is longer than the longest, %s", ends.Sub(now), bug)
	}
	secret, public, err := t.draw()
	if err != nil {
		return MadeToken{}, 0, err
	}
	if g.public != (account.PublicID{}) {
		public = g.public
	}
	digest := secret.Digest()
	p := storedb.InsertTokenParams{
		PublicID: public.String(), UserID: int64(user), Name: f.name.String(), Digest: digest[:],
		MayRead: f.mayFlag(apitoken.ScopeRead), MayCreate: f.mayFlag(apitoken.ScopeCreate),
		MayUpdate: f.mayFlag(apitoken.ScopeUpdate), MayDelete: f.mayFlag(apitoken.ScopeDelete),
		MayDraft:  f.mayFlag(apitoken.ScopeDraft),
		CreatedAt: now.UnixMilli(), ExpiresAt: ends.UnixMilli(),
	}
	if g.app.ClientID != "" {
		p.AppClientID = sql.NullString{String: g.app.ClientID, Valid: true}
		p.AppName = sql.NullString{String: g.app.Name, Valid: true}
	}
	if f.all {
		p.AllBlogs = 1
	}
	id, err := log.q.InsertToken(ctx, p)
	if err != nil {
		return MadeToken{}, 0, fmt.Errorf("a token cannot be stored in the database: %w", err)
	}
	for _, b := range g.blogs {
		if err := log.q.InsertTokenBlog(ctx, storedb.InsertTokenBlogParams{TokenID: id, BlogID: b}); err != nil {
			return MadeToken{}, 0, fmt.Errorf("a token's blog cannot be stored in the database: %w", err)
		}
	}
	kind := EventTokenMade
	if g.app.ClientID != "" {
		kind = EventAppApproved
	}
	ev := Event{Kind: kind, Detail: DetailToken(f.name), Actor: ActorAccount, Agent: g.agent}
	if err := log.record(ctx, user, ev); err != nil {
		return MadeToken{}, 0, err
	}
	err = log.queueMail(ctx, OutboxMessage{Kind: mail.KindTokenMade, User: user, Detail: public.String()})
	if err != nil {
		return MadeToken{}, 0, err
	}
	return MadeToken{Secret: secret, Ends: ends.UTC()}, id, nil
}

// sessionLiveIn returns nil when s, a session Load returned, is there
// still, through q, and *UnauthenticatedError once it has ended: a reset
// that ends the account's sessions and tokens while a request of s runs
// leaves that request nothing to make or revoke a token with.
func sessionLiveIn(ctx context.Context, q *storedb.Queries, s Session) error {
	live, err := q.SessionExists(ctx, s.id)
	if err != nil {
		return fmt.Errorf("the session cannot be read from the database: %w", err)
	}
	if live != 1 {
		return &UnauthenticatedError{}
	}
	return nil
}

// tokenMayBegin returns, through q, the row IDs of the blogs f limits a
// new token of user to, at now, or why the token may not be made: the
// API and writing apps off, as many live tokens as an account may have, or a blog f names
// that is not the account's own, the same *InvalidError as no blog.
func tokenMayBegin(ctx context.Context, q *storedb.Queries, user auth.UserID, f tokenForm, now time.Time,
) ([]int64, error) {
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return nil, err
	}
	if set.API != site.On && set.Apps != site.On {
		return nil, fmt.Errorf("%w: %w", &ConflictError{}, ErrTokensOff)
	}
	live, err := q.CountLiveTokens(ctx, storedb.CountLiveTokensParams{UserID: int64(user), Now: now.UnixMilli()})
	if err != nil {
		return nil, fmt.Errorf("an account's live tokens cannot be counted in the database: %w", err)
	}
	if live >= apitoken.MaxLive {
		return nil, fmt.Errorf("%w: %w", &ConflictError{}, ErrTooManyTokens)
	}
	// Each blog is read until the first that is not the account's, so
	// a form that names many reads no more than the account has, and one.
	ids := make([]int64, 0, len(f.blogs))
	for _, id := range f.blogs {
		row, err := q.OwnedBlog(ctx, storedb.OwnedBlogParams{PublicID: id.String(), UserID: int64(user)})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, &InvalidError{Field: FieldTokenBlogs, Reason: Required}
		}
		if err != nil {
			return nil, fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// draw returns a new token's secret and public ID, from the random source.
func (t *Tokens) draw() (apitoken.Secret, account.PublicID, error) {
	var b [32]byte
	if _, err := io.ReadFull(t.rnd, b[:]); err != nil {
		return apitoken.Secret{}, account.PublicID{}, fmt.Errorf("the random bytes of a new token cannot be read: %w", err)
	}
	secret, err := apitoken.NewSecret(b)
	if err != nil {
		return apitoken.Secret{}, account.PublicID{}, fmt.Errorf("a new token cannot be made: %w", err)
	}
	var p [16]byte
	if _, err := io.ReadFull(t.rnd, p[:]); err != nil {
		return apitoken.Secret{}, account.PublicID{}, fmt.Errorf("the random bytes of a new token's public ID cannot "+
			"be read: %w", err)
	}
	public, err := account.NewPublicID(p)
	if err != nil {
		return apitoken.Secret{}, account.PublicID{}, fmt.Errorf("a new token's public ID cannot be made: %w", err)
	}
	return secret, public, nil
}

// mayFlag returns whether f's token may do sc as the database holds it:
// 1 or 0.
func (f tokenForm) mayFlag(sc apitoken.Scope) int64 {
	if f.scopes.Has(sc) {
		return 1
	}
	return 0
}

// List returns every token of the account of s the database still holds,
// live or ended, the newest first, and when it read them, with a full
// session: writerOf's errors otherwise. The sweep removes an ended token
// apitoken.KeptAfterEnd after it ended.
func (t *Tokens) List(ctx context.Context, s Session) (TokenList, error) {
	if err := t.Made(); err != nil {
		return TokenList{}, err
	}
	acct, err := writerOf(s)
	if err != nil {
		return TokenList{}, err
	}
	now := t.clock()
	var list []TokenInfo
	err = t.store.InReadTx(ctx, func(q *storedb.Queries) error {
		rows, err := q.TokensOfUser(ctx, int64(acct.ID))
		if err != nil {
			return fmt.Errorf("an account's tokens cannot be read from the database: %w", err)
		}
		list = make([]TokenInfo, 0, len(rows))
		for _, r := range rows {
			info, err := tokenInfoIn(ctx, q, r, now)
			if err != nil {
				return err
			}
			list = append(list, info)
		}
		return nil
	})
	if err != nil {
		return TokenList{}, err
	}
	return TokenList{Tokens: list, At: now.UTC()}, nil
}

// tokenInfoIn returns the TokenInfo of the token row r, at now, with its
// blogs read through q.
func tokenInfoIn(ctx context.Context, q *storedb.Queries, r storedb.TokensOfUserRow, now time.Time) (TokenInfo, error) {
	var blogs []storedb.TokenBlogsRow
	if r.AllBlogs == 0 {
		var err error
		if blogs, err = q.TokenBlogs(ctx, r.ID); err != nil {
			return TokenInfo{}, fmt.Errorf("a token's blogs cannot be read from the database: %w", err)
		}
	}
	return tokenInfoOf(r, blogs, now)
}

// tokenInfoOf returns the TokenInfo of the token row r, limited to the
// blogs rows, at now, or an error when a row holds a value this Pisati
// does not write.
func tokenInfoOf(r storedb.TokensOfUserRow, blogs []storedb.TokenBlogsRow, now time.Time) (TokenInfo, error) {
	var errs []error
	public, err := parsePublicID(r.PublicID)
	if err != nil {
		errs = append(errs, err)
	}
	name, err := apitoken.NewName(r.Name)
	if err != nil {
		errs = append(errs, err)
	}
	scopes, err := scopesOf(r)
	if err != nil {
		errs = append(errs, err)
	}
	why, err := endedWhyOf(r.EndedAt, r.EndedWhy)
	if err != nil {
		errs = append(errs, err)
	}
	if r.AllBlogs != 0 && r.AllBlogs != 1 {
		errs = append(errs, fmt.Errorf("its all_blogs is %d, not 0 or 1", r.AllBlogs))
	}
	tb, err := tokenBlogsOf(blogs)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return TokenInfo{}, fmt.Errorf("a token in the database cannot be read: %w", err)
	}
	info := TokenInfo{
		App: ClientRef{ClientID: r.AppClientID.String, Name: r.AppName.String}, PublicID: public, Name: name, Scopes: scopes, AllBlogs: r.AllBlogs == 1, Blogs: tb,
		Made: time.UnixMilli(r.CreatedAt).UTC(), Ends: time.UnixMilli(r.ExpiresAt).UTC(),
	}
	if r.LastUsedAt.Valid {
		info.LastUsed = time.UnixMilli(r.LastUsedAt.Int64).UTC()
	}
	var endedAt time.Time
	if r.EndedAt.Valid {
		endedAt = time.UnixMilli(r.EndedAt.Int64).UTC()
	}
	info.Standing = apitoken.StandingAt(now, info.Ends, endedAt, why)
	switch info.Standing {
	case apitoken.Live:
	case apitoken.Expired:
		info.EndedAt = info.Ends
	case apitoken.Revoked, apitoken.EndedByReset:
		info.EndedAt = endedAt
	}
	return info, nil
}

// scopesOf returns the scopes the may_ flags of a token's row say
// it has, or an error for none, or a flag that is not 0 or 1.
func scopesOf(r storedb.TokensOfUserRow) (apitoken.Scopes, error) {
	var set []apitoken.Scope
	for _, f := range []struct {
		flag  int64
		scope apitoken.Scope
	}{
		{r.MayRead, apitoken.ScopeRead},
		{r.MayCreate, apitoken.ScopeCreate},
		{r.MayUpdate, apitoken.ScopeUpdate},
		{r.MayDelete, apitoken.ScopeDelete},
		{r.MayDraft, apitoken.ScopeDraft},
	} {
		switch f.flag {
		case 1:
			set = append(set, f.scope)
		case 0:
		default:
			return apitoken.Scopes{}, fmt.Errorf("its flag of the scope %s is %d, not 0 or 1", f.scope, f.flag)
		}
	}
	s, err := apitoken.NewScopes(set...)
	if err != nil {
		return apitoken.Scopes{}, fmt.Errorf("it has no scope: %w", err)
	}
	return s, nil
}

// endedWhyOf returns why a token ended, as its row's ended_at and
// ended_why hold it: apitoken.NotEnded for neither, and an error for one
// without the other, or an end at the zero time, which apitoken reads as
// no end.
func endedWhyOf(at sql.NullInt64, why sql.NullString) (apitoken.EndedWhy, error) {
	switch {
	case !at.Valid && !why.Valid:
		return apitoken.NotEnded, nil
	case at.Valid != why.Valid, time.UnixMilli(at.Int64).IsZero():
		return 0, errors.New("it ended at a time with no reason, or for a reason at no time")
	}
	w, ok := apitoken.ParseEndedWhy(why.String)
	if !ok {
		return 0, errors.New("it ended for a reason this version of Pisati does not write")
	}
	return w, nil
}

// tokenBlogsOf returns the blogs rows hold.
func tokenBlogsOf(rows []storedb.TokenBlogsRow) ([]TokenBlog, error) {
	out := make([]TokenBlog, 0, len(rows))
	for _, r := range rows {
		id, err := parsePublicID(r.PublicID)
		if err != nil {
			return nil, err
		}
		name, err := blog.ParseName(r.Name)
		if err != nil {
			return nil, fmt.Errorf("a token's blog has a name this version of Pisati does not write: %w", err)
		}
		dir, ok := render.ParseDir(r.Dir)
		if !ok {
			return nil, errors.New("a token blog has an unknown direction")
		}
		maths := render.MathsOff
		if r.Maths != 0 {
			maths = render.MathsOn
		}
		out = append(out, TokenBlog{PublicID: id, Name: name, Lang: r.Lang, Dir: dir, Maths: maths, Zone: r.TimeZone})
	}
	return out, nil
}

// Fresh returns nil when s may make or revoke a token now: a full session
// that signed in within auth.StepUpWindow. It returns the errors Make
// returns for any other session, so that the page with the form that
// makes a token sends a session that is not fresh to confirm it is its
// user first, as the form's answer would.
func (t *Tokens) Fresh(s Session) error {
	if err := t.Made(); err != nil {
		return err
	}
	return sensitive(s, t.clock())
}

// Revoke ends the token id of the account of s, which needs the session
// Make needs, with its errors, in one write transaction that records
// token-revoked in the account's security log. A token of another
// account, or none, is *NotFoundError; one that has ended already changes
// nothing and records nothing. The API's switch does not matter: a token
// is revoked with the API off.
func (t *Tokens) Revoke(ctx context.Context, s Session, id account.PublicID) error {
	if err := t.Made(); err != nil {
		return err
	}
	now := t.clock()
	if err := sensitive(s, now); err != nil {
		return err
	}
	user, _ := s.User()
	return inTx(ctx, t.store, func(q *storedb.Queries, ops *opLog) error {
		if err := sessionLiveIn(ctx, q, s); err != nil {
			return err
		}
		row, err := q.TokenOfUser(ctx, storedb.TokenOfUserParams{PublicID: id.String(), UserID: int64(user)})
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("a token cannot be read from the database: %w", err)
		}
		return revokeIn(ctx, t.log.in(q, ops), user, storedb.TokensOfUserRow(row), now, s.Agent())
	})
}

// RevokePresented ends a live token by its secret. Unknown and ended tokens
// have no effect. An API switch cannot prevent a holder ending a token.
func (t *Tokens) RevokePresented(ctx context.Context, presented string) error {
	if err := t.Made(); err != nil {
		return err
	}
	secret, ok := apitoken.ParseSecret(presented)
	if !ok {
		return nil
	}
	digest := secret.Digest()
	return inTx(ctx, t.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := q.TokenByDigest(ctx, digest[:])
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read a token for revocation: %w", err)
		}
		return revokeIn(ctx, t.log.in(q, ops), auth.UserID(row.UserID), tokenRowOf(row), t.clock(), auth.Agent{})
	})
}

func revokeIn(ctx context.Context, log *logTx, user auth.UserID, row storedb.TokensOfUserRow, now time.Time, agent auth.Agent) error {
	info, err := tokenInfoOf(row, nil, now)
	if err != nil || info.Standing != apitoken.Live {
		return err
	}
	switch n, err := log.q.RevokeToken(ctx, storedb.RevokeTokenParams{
		Now: now.UnixMilli(), PublicID: row.PublicID, UserID: int64(user),
	}); {
	case err != nil:
		return fmt.Errorf("a token cannot be revoked in the database: %w", err)
	case n != 1:
		return fmt.Errorf("the token %d, which the transaction read, was not revoked, %s", row.ID, bug)
	}
	return log.record(ctx, user, Event{
		Kind: EventTokenRevoked, Detail: DetailToken(info.Name), Actor: ActorAccount, Agent: agent,
	})
}

// What the operator's log is told of a refused token, by Caller.
const (
	tokenUnknownMsg = "a call was refused, as the token it gave is not one"
	tokenEndedMsg   = "a call was refused, as the token it gave has ended"
	tokenHeldMsg    = "a call was refused, as the token's account is turned off or not yet approved, or the requested service is off"
	tokenUsedMsg    = "the last use of a token cannot be stored"
	tokenMarkMsg    = "a token's refused use cannot be recorded"
	tokenBadRowMsg  = "a call was refused, as the database holds its token or the token's account in a form " +
		"this Pisati does not write"
)

// TokenSurface names the service on which a token is presented.
type TokenSurface uint8

const (
	// SurfaceAPI is Pisati's /api/v1.
	SurfaceAPI TokenSurface = iota + 1
	// SurfaceMicropub is the site's Micropub endpoint.
	SurfaceMicropub
)

// Caller authenticates a token for /api/v1.
func (t *Tokens) Caller(ctx context.Context, presented string) (TokenCaller, error) {
	return t.CallerFor(ctx, presented, SurfaceAPI)
}

func (on TokenSurface) enabled(row storedb.TokenByDigestRow) bool {
	switch on {
	case SurfaceAPI:
		return row.SiteAPI == 1 && (!row.AppClientID.Valid || row.SiteApps == 1)
	case SurfaceMicropub:
		return row.SiteApps == 1
	}
	return false
}

// CallerFor returns the TokenCaller of the token presented, as the
// Authorization header gave it, as the database holds it now, read in
// one read transaction: when it is spelt as a token, a token of the site
// has it, that token is live, its account is active, and the site permits
// this token on the requested service. Every other token is the same
// *UnauthenticatedError, which says
// nothing of why; the operator's log tells why each time, naming the
// token by its public ID, never the token, and nothing of a token the
// site does not know. A token whose row, or its account's, holds a value
// this Pisati does not write is refused the same way, and the operator's
// log tells the error. A use of a token that has ended, by its end, its
// revocation or a reset, is also recorded in its account's security log,
// once in apitoken.RefusedLogEvery for each token.
func (t *Tokens) CallerFor(ctx context.Context, presented string, on TokenSurface) (TokenCaller, error) {
	if err := t.Made(); err != nil {
		return TokenCaller{}, err
	}
	secret, ok := apitoken.ParseSecret(presented)
	if !ok {
		t.logger.InfoContext(ctx, tokenUnknownMsg, "why", "malformed")
		return TokenCaller{}, &UnauthenticatedError{}
	}
	now := t.clock()
	digest := secret.Digest()
	var row storedb.TokenByDigestRow
	var blogs []storedb.TokenBlogsRow
	err := t.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if row, err = q.TokenByDigest(ctx, digest[:]); err != nil {
			return err
		}
		if row.AllBlogs == 0 {
			blogs, err = q.TokenBlogs(ctx, row.ID)
		}
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		t.logger.InfoContext(ctx, tokenUnknownMsg, "why", "unknown")
		return TokenCaller{}, &UnauthenticatedError{}
	}
	if err != nil {
		return TokenCaller{}, fmt.Errorf("a token cannot be read from the database: %w", err)
	}
	info, err := tokenInfoOf(tokenRowOf(row), blogs, now)
	if err != nil {
		t.logger.ErrorContext(ctx, tokenBadRowMsg, "token", row.PublicID, "error", err)
		return TokenCaller{}, &UnauthenticatedError{}
	}
	acct, err := accountOf(storedb.ListAccountsRow{
		ID: row.UserID, PublicID: row.UserPublicID, Username: row.UserUsername, Role: row.UserRole,
		State: row.UserState, CreatedAt: row.UserCreatedAt,
	})
	if err != nil {
		t.logger.ErrorContext(ctx, tokenBadRowMsg, "token", info.PublicID.String(), "error", err)
		return TokenCaller{}, &UnauthenticatedError{}
	}
	switch info.Standing {
	case apitoken.Live:
	case apitoken.Expired, apitoken.Revoked, apitoken.EndedByReset:
		return TokenCaller{}, t.refused(ctx, row, info, now)
	}
	switch {
	case acct.State != account.StateActive:
		t.logger.InfoContext(ctx, tokenHeldMsg, "token", info.PublicID.String(), "why", "account "+acct.State.String())
		return TokenCaller{}, &UnauthenticatedError{}
	case !on.enabled(row):
		t.logger.InfoContext(ctx, tokenHeldMsg, "token", info.PublicID.String(), "why", "service off", "surface", on)
		return TokenCaller{}, &UnauthenticatedError{}
	}
	reach := apitoken.AllBlogs()
	if !info.AllBlogs {
		ids := make([]int64, 0, len(blogs))
		for _, b := range blogs {
			ids = append(ids, b.ID)
		}
		reach = apitoken.OnlyBlogs(ids...)
	}
	c := newTokenCaller(acct, apitoken.Grant{Scopes: info.Scopes, Reach: reach}, row.ID, info.PublicID, info.Name)
	c.info = info
	c.surface = on
	return c, nil
}

// tokenRowOf returns the columns of r that TokensOfUser reads too.
func tokenRowOf(r storedb.TokenByDigestRow) storedb.TokensOfUserRow {
	return storedb.TokensOfUserRow{
		ID: r.ID, PublicID: r.PublicID, Name: r.Name, AppClientID: r.AppClientID, AppName: r.AppName, MayRead: r.MayRead, MayCreate: r.MayCreate,
		MayUpdate: r.MayUpdate, MayDelete: r.MayDelete, MayDraft: r.MayDraft, AllBlogs: r.AllBlogs, CreatedAt: r.CreatedAt,
		ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt, EndedAt: r.EndedAt, EndedWhy: r.EndedWhy,
	}
}

// refused tells the operator's log of a use, at now, of the token row,
// which info says has ended, and records token-refused in its account's
// security log unless that log has had one of the token's within
// apitoken.RefusedLogEvery. It returns the *UnauthenticatedError every
// unusable token gets, even when the use cannot be recorded: that error
// is the operator's log's, so that a caller is never told more of a
// token than that it is not usable.
func (t *Tokens) refused(ctx context.Context, row storedb.TokenByDigestRow, info TokenInfo, now time.Time) error {
	why := "expired"
	switch info.Standing {
	case apitoken.Revoked:
		why = "revoked"
	case apitoken.EndedByReset:
		why = "ended by a recovery or reset of its account"
	case apitoken.Live, apitoken.Expired:
	}
	t.logger.WarnContext(ctx, tokenEndedMsg, "token", info.PublicID.String(), "why", why)
	// A use within apitoken.RefusedLogEvery of the last one recorded
	// records nothing, so it opens no write transaction: the token is
	// refused before its address's budget is spent. The query's own bound
	// still decides between two uses that both read an older mark.
	bound := now.Add(-apitoken.RefusedLogEvery).UnixMilli()
	if row.RefusedLoggedAt.Valid && row.RefusedLoggedAt.Int64 >= bound {
		return &UnauthenticatedError{}
	}
	err := inTx(ctx, t.store, func(q *storedb.Queries, ops *opLog) error {
		n, err := q.MarkTokenRefused(ctx, storedb.MarkTokenRefusedParams{
			Now: now.UnixMilli(), ID: row.ID, Bound: bound,
		})
		if err != nil {
			return fmt.Errorf("a token's refused use cannot be marked in the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		return t.log.in(q, ops).record(ctx, auth.UserID(row.UserID), Event{
			At: now, Kind: EventTokenRefused, Detail: DetailToken(info.Name), Actor: ActorAccount,
		})
	})
	if err != nil {
		t.logger.ErrorContext(ctx, tokenMarkMsg, "token", info.PublicID.String(), "error", err)
	}
	return &UnauthenticatedError{}
}

// Used stores that the token of c was used, at the clock's now, unless
// its last use, as Caller read it, is within apitoken.LastUseEvery: so
// that a read is not a write on every call. It runs in a statement of its
// own, after the call's use case, never in its transaction; an error is
// the operator's log's, never the call's.
func (t *Tokens) Used(ctx context.Context, c TokenCaller) {
	if t.Made() != nil || c.id <= 0 {
		return
	}
	now := t.clock()
	if last := c.info.LastUsed; !last.IsZero() && !last.Before(now.Add(-apitoken.LastUseEvery)) {
		return
	}
	if err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		return q.TouchToken(ctx, storedb.TouchTokenParams{
			Now: now.UnixMilli(), ID: c.id, Bound: now.Add(-apitoken.LastUseEvery).UnixMilli(),
		})
	}); err != nil {
		t.logger.WarnContext(ctx, tokenUsedMsg, "token", c.publicID.String(), "error", err)
	}
}

// Info returns the token of c as Caller read it, with no secret: the
// zero TokenInfo for a TokenCaller that Caller did not return.
func (*Tokens) Info(c TokenCaller) TokenInfo {
	info := c.info
	info.Blogs = slices.Clone(info.Blogs)
	return info
}

// madeTokenOf returns, through q, the token of the account user whose
// public ID is public, at now, as the mail that tells of its making
// names it.
func madeTokenOf(ctx context.Context, q *storedb.Queries, user int64, public string, now time.Time) (TokenInfo, error) {
	row, err := q.TokenOfUser(ctx, storedb.TokenOfUserParams{PublicID: public, UserID: user})
	if err != nil {
		return TokenInfo{}, fmt.Errorf("a token cannot be read from the database: %w", err)
	}
	return tokenInfoIn(ctx, q, storedb.TokensOfUserRow(row), now)
}
