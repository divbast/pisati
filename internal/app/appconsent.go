// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

const appCodeLife = 60 * time.Second

func (a *Apps) enabled(ctx context.Context) error {
	on, err := a.On(ctx)
	if err != nil {
		return err
	}
	if !on {
		return &NotFoundError{}
	}
	return nil
}

// Begin looks up the app only for a fresh, active owner. Only a proven
// return address can receive an error about the rest of the request.
func (a *Apps) Begin(ctx context.Context, s Session, q url.Values) (Consent, error) {
	if err := a.enabled(ctx); err != nil {
		return Consent{}, err
	}
	id, r, err := appAddresses(q)
	if err != nil {
		return Consent{}, err
	}
	if err := sensitive(s, a.clock()); err != nil {
		return Consent{}, err
	}
	c, err := a.choices(ctx, s)
	if err != nil {
		return Consent{}, err
	}
	if !id.HTTPS() && !id.Loopback() {
		return Consent{}, &ConsentPageError{Why: AppFaultClientID}
	}
	details := a.clients.details(ctx, id)
	if err := ctx.Err(); err != nil {
		return Consent{}, err
	}
	to, ok := details.Client.Approve(id, r)
	if !ok {
		return Consent{}, &ConsentPageError{Why: AppFaultRedirect}
	}
	req, err := indieauth.ParseAuthRequest(q)
	if e, ok := errors.AsType[*indieauth.RedirectError](err); ok {
		var state string
		if len(q["state"]) == 1 {
			state = q.Get("state")
		}
		return Consent{}, &ConsentRedirectError{To: indieauth.ErrorRedirect(to, e.Code, e.Description, state, a.Issuer())}
	}
	if err != nil {
		return Consent{}, err
	}
	c.describe(req, details)
	c.AtLimit = c.AtLimit && !c.SignInOnly
	return a.wait(s, q, req, to, c)
}

func (a *Apps) wait(s Session, q url.Values, req indieauth.AuthRequest, to indieauth.ApprovedRedirect, c Consent) (Consent, error) {
	user, _ := s.User()
	p := &pendingApp{
		user: user, request: req, to: to, clientID: q.Get("client_id"), redirectURI: q.Get("redirect_uri"),
		name: c.App.Name, profile: c.Profile,
	}
	hint, hintErr := indieauth.ParseClientID(req.Me)
	for i, b := range c.Blogs {
		c.Blogs[i].Hinted = hintErr == nil && strings.TrimSuffix(hint.String(), "/") == strings.TrimSuffix(a.Me(b.Name), "/")
		p.blogs = append(p.blogs, b.ID)
	}
	handle, err := drawToken(a.rnd, "a consent handle")
	if err != nil {
		return Consent{}, err
	}
	if err := a.waiting.put(a.clock(), handle, p); err != nil {
		return Consent{}, err
	}
	c.Handle = handle.Reveal()
	return c, nil
}

func (a *Apps) choices(ctx context.Context, s Session) (Consent, error) {
	var c Consent
	user, _ := s.User()
	err := a.store.InReadTx(ctx, func(q *storedb.Queries) error {
		blogs, err := identityBlogs(ctx, q, s)
		if err != nil {
			return err
		}
		for _, b := range blogs {
			c.Blogs = append(c.Blogs, b.view)
		}
		c.AtLimit, err = appLimit(ctx, q, user, a.clock())
		return err
	})
	return c, err
}

func (c *Consent) describe(req indieauth.AuthRequest, d ClientDetails) {
	name := strings.TrimSpace(d.Client.Name())
	// The security log and token must be able to name the app as shown.
	// A client can publish text that a token name cannot hold.
	if _, err := appTokenName(name, req.ClientID.Host()); err != nil {
		name = ""
	}
	c.App = ClientShown{Name: name, Host: req.ClientID.Host(), Loopback: d.Loopback, Unnamed: name == ""}
	if d.Client.URIElsewhere(req.ClientID) {
		if home, err := url.Parse(d.Client.URI()); err == nil {
			c.App.ElsewhereHost = home.Host
		}
	}
	_, target, _ := strings.Cut(req.Redirect.String(), "://")
	c.Return, _, _ = strings.Cut(target, "?")
	c.SignInOnly = true
	seen := make(map[string]bool)
	for _, name := range req.Scopes {
		if name == "profile" {
			c.Profile = true
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		scope, known := apitoken.ParseScope(name)
		c.Asked = append(c.Asked, AskedScope{Name: name, Known: known, Scope: scope})
		if known {
			c.SignInOnly = false
		}
	}
}

type identityBlog struct {
	id   int64
	view ConsentBlog
}

func identityBlogs(ctx context.Context, q *storedb.Queries, s Session) ([]identityBlog, error) {
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return nil, err
	}
	if set.Apps != site.On {
		return nil, &NotFoundError{}
	}
	if err := sessionLiveIn(ctx, q, s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	return ownedIdentities(ctx, q, user, set)
}

func ownedIdentities(ctx context.Context, q *storedb.Queries, user auth.UserID, set site.Settings) ([]identityBlog, error) {
	owner, err := q.UserStanding(ctx, int64(user))
	if err != nil {
		return nil, fmt.Errorf("read the app owner's account: %w", err)
	}
	if owner.State != account.StateActive.String() {
		return nil, &ForbiddenError{}
	}
	if set.MembersOnly == site.On {
		return nil, &ConsentPageError{Why: AppFaultNoBlog}
	}
	rows, err := q.BlogsOfUser(ctx, int64(user))
	if err != nil {
		return nil, fmt.Errorf("read the app owner's blogs: %w", err)
	}
	return eligibleBlogs(rows)
}

func eligibleBlogs(rows []storedb.BlogsOfUserRow) ([]identityBlog, error) {
	var list []identityBlog
	fault := AppFaultNoBlog
	for _, row := range rows {
		b, err := summaryOf(row)
		if err != nil {
			return nil, err
		}
		if b.Visibility != blog.VisibilityPublic && b.Visibility != blog.VisibilityUnlisted {
			continue
		}
		standing, err := standingIn(row.Standing)
		if err != nil {
			return nil, err
		}
		if standing == blog.StandingSuspended {
			fault = AppFaultSuspended
			continue
		}
		list = append(list, identityBlog{id: row.ID, view: ConsentBlog{ID: b.PublicID, Name: b.Name, Title: b.Title.String()}})
	}
	if len(list) == 0 {
		return nil, &ConsentPageError{Why: fault}
	}
	return list, nil
}

func appLimit(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time) (bool, error) {
	live, err := q.CountLiveTokens(ctx, storedb.CountLiveTokensParams{UserID: int64(user), Now: now.UnixMilli()})
	if err != nil {
		return false, fmt.Errorf("count the account's live tokens: %w", err)
	}
	return live >= apitoken.MaxLive, nil
}

// Refuse consumes the writer's handle and returns the verified refusal address.
func (a *Apps) Refuse(ctx context.Context, s Session, handle string) (string, error) {
	if err := a.enabled(ctx); err != nil {
		return "", err
	}
	acct, err := writerOf(s)
	if err != nil {
		return "", err
	}
	p, err := a.waiting.take(a.clock(), acct.ID, handle)
	if err != nil {
		return "", err
	}
	return indieauth.ErrorRedirect(p.to, indieauth.ErrAccessDenied, "The writer refused", p.request.State, a.Issuer()), nil
}

// Approve consumes a fresh writer's request exactly once. A scoped grant
// still needs an exchange before it can make a token.
func (a *Apps) Approve(ctx context.Context, s Session, d ConsentDecision) (string, error) {
	if err := a.enabled(ctx); err != nil {
		return "", err
	}
	now := a.clock()
	if err := sensitive(s, now); err != nil {
		return "", err
	}
	user, _ := s.User()
	p, err := a.waiting.take(now, user, d.Handle)
	if err != nil {
		return "", err
	}
	f, err := p.decision(d)
	if err != nil {
		return "", err
	}
	code, err := drawToken(a.rnd, "an app sign-in code")
	if err != nil {
		return "", err
	}
	err = inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		blogs, err := identityBlogs(ctx, q, s)
		if err != nil {
			return err
		}
		for _, b := range blogs {
			if b.view.ID == d.Blog {
				return a.issue(ctx, q, ops, s, p.row(code, b.id, f, a.clock()), f)
			}
		}
		return &ConsentPageError{Why: AppFaultEnded}
	})
	if errors.Is(err, ErrTooManyTokens) {
		return "", a.retryConsent(ctx, s, p, err)
	}
	if err != nil {
		return "", err
	}
	a.logger.InfoContext(ctx, "approved a writing app", "host", p.request.ClientID.Host(), "account", user)
	return indieauth.CodeRedirect(p.to, code.Reveal(), p.request.State, a.Issuer()), nil
}

func (p pendingApp) decision(d ConsentDecision) (tokenForm, error) {
	if !slices.Contains(p.blogs, d.Blog) {
		return tokenForm{}, &ConsentPageError{Why: AppFaultEnded}
	}
	for _, scope := range d.Scopes {
		if !slices.Contains(p.request.Scopes, scope) {
			return tokenForm{}, &ConsentPageError{Why: AppFaultEnded}
		}
	}
	name, err := appTokenName(p.name, p.request.ClientID.Host())
	if err != nil {
		return tokenForm{}, err
	}
	// An unmodified HTML form still sends its default life after the
	// writer clears every scope.
	if len(d.Scopes) == 0 {
		return tokenForm{name: name}, nil
	}
	f, err := parseTokenRequest(TokenRequest{Name: name.String(), Blogs: []account.PublicID{d.Blog}, Scopes: d.Scopes, Life: d.Life})
	if err != nil {
		return tokenForm{}, &ConsentPageError{Why: AppFaultEnded}
	}
	return f, nil
}

// appTokenName names the token of the app at host that calls itself name.
// The name is the app's own claim, so a label too long is cut there; a
// host too long alone keeps its end, which says whose it is.
func appTokenName(name, host string) (apitoken.Name, error) {
	at := []rune(host)
	at = at[max(0, len(at)-apitoken.MaxNameChars):]
	label := string(at)
	chars := []rune(name)
	if room := apitoken.MaxNameChars - len(at) - len(" ()"); room > 0 && name != "" {
		label = strings.TrimSpace(string(chars[:min(len(chars), room)])) + " (" + label + ")"
	}
	return apitoken.NewName(label)
}

func (p pendingApp) row(code auth.Token, blogID int64, f tokenForm, now time.Time) storedb.InsertAppCodeParams {
	digest := code.Digest()
	row := storedb.InsertAppCodeParams{
		Digest: digest[:], UserID: int64(p.user), BlogID: blogID,
		ClientID: p.clientID, ClientName: p.name, RedirectUri: p.redirectURI, Challenge: p.request.Challenge,
		MayRead: f.mayFlag(apitoken.ScopeRead), MayCreate: f.mayFlag(apitoken.ScopeCreate),
		MayUpdate: f.mayFlag(apitoken.ScopeUpdate), MayDelete: f.mayFlag(apitoken.ScopeDelete),
		MayDraft:  f.mayFlag(apitoken.ScopeDraft),
		Life:      sql.NullString{String: f.life.String(), Valid: f.life != 0},
		CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(appCodeLife).UnixMilli(),
	}
	if p.profile {
		row.Profile = 1
	}
	return row
}

func (a *Apps) issue(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, row storedb.InsertAppCodeParams, f tokenForm) error {
	user, _ := s.User()
	if row.Life.Valid {
		limit, err := appLimit(ctx, q, user, a.clock())
		if err != nil {
			return err
		}
		if limit {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrTooManyTokens)
		}
	}
	if _, err := q.InsertAppCode(ctx, row); err != nil {
		return fmt.Errorf("store an app sign-in code: %w", err)
	}
	if row.Life.Valid {
		return nil
	}
	ev := Event{Kind: EventAppSignedIn, Detail: DetailToken(f.name), Actor: ActorAccount, Agent: s.Agent()}
	return a.log.in(q, ops).record(ctx, user, ev)
}

// ConsentLimitError carries a fresh form when the last token slot was
// taken while the writer was deciding. The original handle is spent.
type ConsentLimitError struct {
	Consent Consent
	cause   error
}

func (e *ConsentLimitError) Error() string { return e.cause.Error() }
func (e *ConsentLimitError) Unwrap() error { return e.cause }

func (a *Apps) retryConsent(ctx context.Context, s Session, p pendingApp, cause error) error {
	// Recheck only values the server held under the consumed handle.
	q := url.Values{
		"client_id": {p.clientID}, "redirect_uri": {p.redirectURI},
		"response_type": {"code"}, "state": {p.request.State},
		"code_challenge": {p.request.Challenge}, "code_challenge_method": {"S256"},
		"scope": {strings.Join(p.request.Scopes, " ")},
	}
	if p.request.Me != "" {
		q.Set("me", p.request.Me)
	}
	c, err := a.Begin(ctx, s, q)
	if err != nil {
		return err
	}
	return &ConsentLimitError{Consent: c, cause: cause}
}
