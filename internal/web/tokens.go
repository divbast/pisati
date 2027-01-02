// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The token pages: the list of the account's tokens, which the form that
// makes one posts to; the page of that form; and the route of the form
// that revokes one, by its public ID, which the wildcard tokenIDValue
// names. A token's public ID is no secret, so the path is not one of
// TokenPaths.
const (
	accountTokensPath         = "/account/tokens"
	accountTokenNewPath       = accountTokensPath + "/new"
	accountTokenRevokePattern = accountTokensPath + "/{" + tokenIDValue + "}/revoke"
	tokenIDValue              = "id"
)

// The fields of the form that makes a token: its key, its name, what it may do,
// whether it reaches all the account's blogs or only those ticked, the
// blogs ticked, by their public IDs, and how long it lasts.
const (
	tokenKeyField    = app.Field("key")
	tokenNameField   = app.FieldTokenName
	tokenScopesField = app.FieldTokenScopes
	tokenReachField  = app.Field("reach")
	tokenBlogsField  = app.FieldTokenBlogs
	tokenLifeField   = app.FieldTokenLife
)

// The values of the reach field: every blog of the account, now and
// later, or only the blogs ticked.
const (
	reachAll  = "all"
	reachOnly = "only"
)

// tokenRevokePath returns the path the form that revokes the token id
// posts to.
func tokenRevokePath(id string) string {
	return accountTokensPath + "/" + id + "/revoke"
}

// tokenScopes returns the scopes the form offers, in their order.
func tokenScopes() []apitoken.Scope {
	return []apitoken.Scope{
		apitoken.ScopeRead, apitoken.ScopeCreate,
		apitoken.ScopeUpdate, apitoken.ScopeDelete, apitoken.ScopeDraft,
	}
}

// tokenLives returns the lives the form offers, the shortest first.
func tokenLives() []apitoken.Life {
	return []apitoken.Life{apitoken.Life30Days, apitoken.Life90Days, apitoken.Life1Year}
}

// tokenRow is one token as the list shows it, each part in the
// catalogue's words: its public ID, its name, what it may do, which blogs
// it reaches, when it was made and last used, and when it ends or how it
// ended; live says whether it still works, and so has a Revoke button.
type tokenRow struct {
	id, name, scopes, reach, made, used, end string
	appsOff                                  bool
	live                                     bool
}

// tokensView is what the list of tokens shows: note, which it says above
// them, "" for nothing; whether the site's API and
// writing apps are both off, which it says in place of the link to the
// form, and the account's tokens, the live ones first, then those that
// ended.
type tokensView struct {
	note        string
	tokensOff   bool
	live, ended []tokenRow
}

// tokenBlog is a blog of the account as the form offers it: its public
// ID, its name, and whether it is ticked.
type tokenBlog struct {
	id, name string
	ticked   bool
}

// tokenForm is the form that makes a token, as it is shown: its key, so
// that it makes one token however often it is sent; what it holds,
// as typed or as the page first ticks it; problem, what was wrong with the
// form as a whole, "" for nothing; and refusal, what was wrong with the
// field refused, said beside it, "" for nothing.
type tokenForm struct {
	key, name        string
	scopes           []apitoken.Scope
	all              bool
	blogs            []tokenBlog
	life             apitoken.Life
	problem, refusal string
	refused          app.Field
}

// problemOf returns what was wrong with field, "" for nothing.
func (f tokenForm) problemOf(field app.Field) string {
	if f.refusal == "" || f.refused != field {
		return ""
	}
	return f.refusal
}

// tokenShown is the page that shows a new token, this once: the token, as
// it is spelt, and when it ends.
type tokenShown struct {
	token string
	ends  time.Time
}

// tokensOff reports whether no token can be made on the site, for the answer to
// r: its API and writing apps are both off.
func (s *Site) tokensOff(r *http.Request) bool {
	set := s.siteSettings(r)
	return set.API != site.On && set.Apps != site.On
}

// tokensPage serves the list of the signed-in account's tokens.
func (s *Site) tokensPage(w http.ResponseWriter, r *http.Request) {
	s.showTokens(w, r, "")
}

// showTokens answers 200 with the list of the account's tokens, as
// app.Tokens.List gives them, saying so when no new one can be made, and
// note above them, "" for nothing.
func (s *Site) showTokens(w http.ResponseWriter, r *http.Request, note string) {
	l := msg.English
	sess, _ := SessionFrom(r.Context())
	list, err := s.tokens.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v := tokensView{note: note, tokensOff: s.tokensOff(r)}
	appsOff := s.siteSettings(r).Apps != site.On
	for _, info := range list.Tokens {
		row, err := tokenRowOf(l, info, list.At)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		row.appsOff = appsOff && info.App.ClientID != ""
		if row.live {
			v.live = append(v.live, row)
		} else {
			v.ended = append(v.ended, row)
		}
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.TokensTitle(l), tokensContent(l, v))
}

// tokenRowOf returns info as the list shows it, read at now, or an error
// for a standing web does not know, which is a bug.
func tokenRowOf(l msg.Lang, info app.TokenInfo, now time.Time) (tokenRow, error) {
	row := tokenRow{
		id: info.PublicID.String(), name: info.Name.String(), scopes: msg.TokenScopes(l, info.Scopes),
		reach: msg.TokenAllBlogs(l), made: msg.TokenMade(l, info.Made, now), used: msg.TokenNeverUsed(l),
	}
	if info.App.ClientID != "" {
		// A token name may be shortened. Always show the whole host.
		client, err := indieauth.ParseClientID(info.App.ClientID)
		if err != nil {
			return tokenRow{}, fmt.Errorf("read the app address for a token: %w", err)
		}
		row.name = msg.AppTokenName(l, info.App.Name, client.Host())
	}
	if !info.AllBlogs {
		row.reach = msg.TokenBlogNames(l, info.Blogs)
	}
	if !info.LastUsed.IsZero() {
		row.used = msg.TokenLastUsed(l, info.LastUsed, now)
	}
	switch info.Standing {
	case apitoken.Live:
		row.end, row.live = msg.TokenEnds(l, info.Ends, now), true
	case apitoken.Expired:
		row.end = msg.TokenExpired(l, info.EndedAt, now)
	case apitoken.Revoked:
		row.end = msg.TokenRevoked(l, info.EndedAt, now)
	case apitoken.EndedByReset:
		row.end = msg.TokenEndedByReset(l, info.EndedAt, now)
	default:
		return tokenRow{}, fmt.Errorf("a token has the standing %d, which web does not know, which is a bug in Pisati",
			info.Standing)
	}
	return row, nil
}

// newTokenPage serves the form that makes a token, with a fresh key:
// every scope unticked,
// all the account's blogs chosen, and 90 days. A session that is not
// fresh is sent to confirm it is its user first, and back here, as the
// form's answer would be; with the site's API and apps off, the list of tokens
// says so in its place.
func (s *Site) newTokenPage(w http.ResponseWriter, r *http.Request) {
	if s.tokensOff(r) {
		s.showTokens(w, r, "")
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.tokens.Fresh(sess); err != nil {
		s.WriteError(w, r, err)
		return
	}
	s.showTokenForm(w, r, tokenForm{key: newDraftKey(), all: true, life: apitoken.Life90Days}, nil)
}

// showTokenForm answers 200 with the form that makes a token, as f holds
// it, offering the account's blogs, those of chosen ticked.
func (s *Site) showTokenForm(w http.ResponseWriter, r *http.Request, f tokenForm, chosen []string) {
	l := msg.English
	sess, _ := SessionFrom(r.Context())
	blogs, err := s.blogs.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	f.blogs = make([]tokenBlog, 0, len(blogs))
	for _, b := range blogs {
		id := b.PublicID.String()
		f.blogs = append(f.blogs, tokenBlog{id: id, name: b.Name.String(), ticked: slices.Contains(chosen, id)})
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.NewTokenTitle(l), newTokenContent(l, f))
}

// makeToken answers the form that makes a token: its fields go to
// app.Tokens.Make, by the signed-in account. The token made, the answer
// is the page that shows it, this once, with status 200 and never a
// redirect, so that the token is in no URL and no cookie, and no cache
// keeps it. Sent again, as a reload does, the form makes no other: the
// list of tokens says so. A form with no key a page gave it is 400. A
// field refused is the form again, as typed, saying why beside it; as
// many tokens as an account may have, the form again, saying so; a life
// the form does not offer, 400. A session that has not just stepped up
// is sent to confirm it is its user, and back to the form, as WriteError
// sends it. With the site's API and apps off, the list of tokens says so.
func (s *Site) makeToken(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, tokenKeyField, tokenNameField, tokenScopesField, tokenReachField, tokenBlogsField,
		tokenLifeField)
	if !ok {
		return
	}
	key, ok := parseDraftKey(form.Get(string(tokenKeyField)))
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: tokenKeyField, Reason: app.Malformed})
		return
	}
	if s.tokensOff(r) {
		s.showTokens(w, r, "")
		return
	}
	l := msg.English
	req := app.TokenRequest{
		Key: key, Name: form.Get(string(tokenNameField)), Scopes: form[string(tokenScopesField)],
		AllBlogs: form.Get(string(tokenReachField)) == reachAll, Life: form.Get(string(tokenLifeField)),
	}
	typed := tokenForm{key: form.Get(string(tokenKeyField)), name: req.Name, all: req.AllBlogs}
	for _, sc := range tokenScopes() {
		if slices.Contains(req.Scopes, sc.String()) {
			typed.scopes = append(typed.scopes, sc)
		}
	}
	typed.life, _ = apitoken.ParseLife(req.Life)
	// The blogs ticked count only while the form chooses some: a browser
	// sends them with all chosen too, as no script unticks them.
	var chosen []string
	if form.Get(string(tokenReachField)) == reachOnly {
		chosen = form[string(tokenBlogsField)]
		for _, raw := range chosen {
			id, ok := account.ParsePublicID(raw)
			if !ok {
				typed.refused, typed.refusal = tokenBlogsField, msg.TokenNoBlog(l)
				s.showTokenForm(w, r, typed, chosen)
				return
			}
			req.Blogs = append(req.Blogs, id)
		}
	}
	sess, _ := SessionFrom(r.Context())
	made, err := s.tokens.Make(r.Context(), sess, req)
	if err == nil {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showMadeToken(w, r, made)
		return
	}
	if again, ok := tokenRefusal(l, err, typed); ok {
		s.showTokenForm(w, r, again, chosen)
		return
	}
	if errors.Is(err, app.ErrTokenMade) {
		s.showTokens(w, r, msg.TokenMadeAlready(l))
		return
	}
	if errors.Is(err, app.ErrTokensOff) {
		s.showTokens(w, r, "")
		return
	}
	s.WriteError(w, r, err)
}

// tokenRefusal returns typed, saying why err refused it, when err is one
// the form says beside a field or above it, and true; or false for any
// other, which WriteError answers. Of the fields, the life alone has no
// line: only a form built by hand sends one the form does not offer.
func tokenRefusal(l msg.Lang, err error, typed tokenForm) (tokenForm, bool) {
	if errors.Is(err, app.ErrTooManyTokens) {
		typed.problem = msg.TokenTooMany(l, apitoken.MaxLive)
		return typed, true
	}
	inv, ok := errors.AsType[*app.InvalidError](err)
	if !ok {
		return tokenForm{}, false
	}
	line, ok := map[app.Field]string{
		tokenNameField:   msg.TokenBadName(l, apitoken.MaxNameChars),
		tokenScopesField: msg.TokenNoScope(l),
		tokenBlogsField:  msg.TokenNoBlog(l),
	}[inv.Field]
	if !ok {
		return tokenForm{}, false
	}
	typed.refused, typed.refusal = inv.Field, line
	return typed, true
}

// showMadeToken answers 200 with the page that shows made's token, this
// once, sent with Referrer-Policy: no-referrer, as a page that holds a
// secret is.
func (s *Site) showMadeToken(w http.ResponseWriter, r *http.Request, made app.MadeToken) {
	l := msg.English
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.render(w, r, http.StatusOK, msg.TokenShownTitle(l),
		tokenShownContent(l, tokenShown{token: made.Secret.Reveal(), ends: made.Ends}))
}

// revokeToken answers the form that revokes one of the signed-in
// account's tokens, by its public ID in the path, as app.Tokens.Revoke
// does, and sends the browser back to the list, with the API on or off.
// An ID of no token of the account's is 404; a session that has not just
// stepped up is sent to confirm it is its user, and back to the list, as
// WriteError sends it.
func (s *Site) revokeToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue(tokenIDValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.tokens.Revoke(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountTokensPath)
}
