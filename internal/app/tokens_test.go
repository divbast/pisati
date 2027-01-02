// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// tokenWorld is a post world with its tokens, whose operator's log logs
// holds, and alice, a writer with a confirmed address.
type tokenWorld struct {
	*postWorld
	tokens *app.Tokens
	logs   *logBuffer
	alice  blogWriter
}

// newTokenWorld returns a token world on a new store.
func newTokenWorld(t *testing.T) *tokenWorld {
	t.Helper()
	w := &tokenWorld{postWorld: newPostWorld(t), logs: &logBuffer{}}
	var err error
	if w.tokens, err = app.NewTokens(app.TokensDeps{
		Store: w.s, Log: w.log, Clock: w.now, Rand: rand.Reader, Logger: slog.New(slog.NewJSONHandler(w.logs, nil)),
	}); err != nil {
		t.Fatalf("NewTokens: %v", err)
	}
	w.alice = w.writer(t, "alice", account.RoleUser)
	w.mail.address(t, w.alice.acct.ID, "alice@example.org")
	return w
}

// readAll is the form of a token named name that may read every blog,
// for 90 days.
func readAll(name string) app.TokenRequest {
	return app.TokenRequest{Name: name, Scopes: []string{"read"}, AllBlogs: true, Life: "90"}
}

// make makes a token of bw from r, failing the test on an error.
func (w *tokenWorld) make(t *testing.T, bw blogWriter, r app.TokenRequest) app.MadeToken {
	t.Helper()
	m, err := w.tokens.Make(t.Context(), w.sess(t, bw), r)
	if err != nil {
		t.Fatalf("Make(%q): %v", r.Name, err)
	}
	return m
}

// only returns the one token of bw, failing the test unless there is
// exactly one.
func (w *tokenWorld) only(t *testing.T, bw blogWriter) app.TokenInfo {
	t.Helper()
	list, err := w.tokens.List(t.Context(), w.sess(t, bw))
	if err != nil || len(list.Tokens) != 1 {
		t.Fatalf("List = %d tokens, %v; want 1", len(list.Tokens), err)
	}
	return list.Tokens[0]
}

// tokenTrail is what making a token leaves: its rows, its events and its
// mail.
type tokenTrail struct{ rows, events, mail int }

// trail returns what tokens have left of user so far.
func trail(t *testing.T, s *store.Store, user auth.UserID) tokenTrail {
	t.Helper()
	return tokenTrail{
		rows:   count(t, s, `SELECT count(*) FROM api_tokens WHERE user_id = ?`, user),
		events: count(t, s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind LIKE 'token%'`, user),
		mail:   count(t, s, `SELECT count(*) FROM mail_outbox WHERE user_id = ? AND kind = 'token-made'`, user),
	}
}

// TestMakeNeedsFreshSignIn: a session that signed in longer ago than
// auth.StepUpWindow makes no token.
func TestMakeNeedsFreshSignIn(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.clock.set(at.Add(auth.StepUpWindow + time.Minute))
	_, err := w.tokens.Make(t.Context(), w.sess(t, w.alice), readAll("script"))
	if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
		t.Errorf("Make = %v, want *app.StepUpRequiredError", err)
	}
	if got := trail(t, w.s, w.alice.acct.ID); got != (tokenTrail{}) {
		t.Errorf("a refused Make left %+v", got)
	}
}

// TestSameFormMakesOneToken: a form sent twice, with the key it holds,
// makes one token, and the second leaves nothing; another account's form
// with the same key makes a token of its own.
func TestSameFormMakesOneToken(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	r := readAll("script")
	r.Key = newKey(t)
	w.make(t, w.alice, r)
	before := trail(t, w.s, w.alice.acct.ID)
	_, err := w.tokens.Make(t.Context(), w.sess(t, w.alice), r)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrTokenMade) {
		t.Errorf("the form sent again = %v, want *app.ConflictError wrapping ErrTokenMade", err)
	}
	want := tokenTrail{rows: 1, events: 1, mail: 1}
	if got := trail(t, w.s, w.alice.acct.ID); before != want || got != want {
		t.Errorf("the form left %+v, then %+v; want %+v both times", before, got, want)
	}
	w.make(t, w.writer(t, "bob", account.RoleUser), r)
}

// TestRevokeNeedsFreshSignIn: a session that signed in longer ago than
// auth.StepUpWindow revokes nothing.
func TestRevokeNeedsFreshSignIn(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.make(t, w.alice, readAll("script"))
	id := w.only(t, w.alice).PublicID
	w.clock.set(at.Add(auth.StepUpWindow + time.Minute))
	err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), id)
	if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
		t.Errorf("Revoke = %v, want *app.StepUpRequiredError", err)
	}
	if got := w.only(t, w.alice).Standing; got != apitoken.Live {
		t.Errorf("after a refused Revoke the token is %d, want live", got)
	}
}

// TestEndedSessionMakesNoToken: a session loaded before its account's
// sessions were ended, as a reset ends them, makes no token and revokes
// none.
func TestEndedSessionMakesNoToken(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.make(t, w.alice, readAll("kept"))
	id := w.only(t, w.alice).PublicID
	before := trail(t, w.s, w.alice.acct.ID)
	s := w.sess(t, w.alice)
	if _, err := w.s.DB().ExecContext(t.Context(), `DELETE FROM sessions WHERE user_id = ?`, w.alice.acct.ID); err != nil {
		t.Fatal(err)
	}
	_, err := w.tokens.Make(t.Context(), s, readAll("script"))
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("Make = %v, want *app.UnauthenticatedError", err)
	}
	err = w.tokens.Revoke(t.Context(), s, id)
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("Revoke = %v, want *app.UnauthenticatedError", err)
	}
	if got := trail(t, w.s, w.alice.acct.ID); got != before {
		t.Errorf("an ended session left %+v, want %+v", got, before)
	}
}

// TestMakeRefusesHandBuiltForms: each form a page never sends, and each
// state that refuses a new token, makes no token, records nothing and
// mails nothing.
func TestMakeRefusesHandBuiltForms(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	own := w.alice.blog.PublicID
	invalid := func(f app.Field, r app.Reason) func(*testing.T, error) {
		return func(t *testing.T, err error) {
			t.Helper()
			if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != f || inv.Reason != r {
				t.Errorf("Make = %v, want *app.InvalidError of %s that %s", err, f, r)
			}
		}
	}
	conflict := func(cause error) func(*testing.T, error) {
		return func(t *testing.T, err error) {
			t.Helper()
			if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, cause) {
				t.Errorf("Make = %v, want *app.ConflictError wrapping %v", err, cause)
			}
		}
	}
	for _, c := range []struct {
		name string
		form func(*app.TokenRequest)
		want func(*testing.T, error)
	}{
		{"another account's blog among the chosen", func(r *app.TokenRequest) {
			r.AllBlogs, r.Blogs = false, []account.PublicID{own, bob.blog.PublicID}
		}, invalid(app.FieldTokenBlogs, app.Required)},
		{"a blog that is none", func(r *app.TokenRequest) {
			r.AllBlogs, r.Blogs = false, []account.PublicID{newPublicID(t)}
		}, invalid(app.FieldTokenBlogs, app.Required)},
		{
			"all and chosen blogs", func(r *app.TokenRequest) { r.Blogs = []account.PublicID{own} },
			invalid(app.FieldTokenBlogs, app.NotAllowed),
		},
		{"no blog", func(r *app.TokenRequest) { r.AllBlogs = false }, invalid(app.FieldTokenBlogs, app.Required)},
		{"no scope", func(r *app.TokenRequest) { r.Scopes = nil }, invalid(app.FieldTokenScopes, app.Required)},
		{
			"a scope that is none", func(r *app.TokenRequest) { r.Scopes = []string{"read", "admin"} },
			invalid(app.FieldTokenScopes, app.NotAllowed),
		},
		{"a life not offered", func(r *app.TokenRequest) { r.Life = "7" }, invalid(app.FieldTokenLife, app.NotAllowed)},
		{"no name", func(r *app.TokenRequest) { r.Name = " " }, invalid(app.FieldTokenName, app.Required)},
		{
			"a name too long", func(r *app.TokenRequest) { r.Name = strings.Repeat("n", apitoken.MaxNameChars+1) },
			invalid(app.FieldTokenName, app.TooLong),
		},
		{
			"a name of two lines", func(r *app.TokenRequest) { r.Name = "two\nlines" },
			invalid(app.FieldTokenName, app.Malformed),
		},
	} {
		r := readAll("script")
		c.form(&r)
		_, err := w.tokens.Make(t.Context(), w.sess(t, w.alice), r)
		t.Run(c.name, func(t *testing.T) { c.want(t, err) })
	}
	if got := trail(t, w.s, w.alice.acct.ID); got != (tokenTrail{}) {
		t.Errorf("the refused forms left %+v", got)
	}

	exec(t, w.s, `UPDATE site_settings SET api = 0`)
	_, err := w.tokens.Make(t.Context(), w.sess(t, w.alice), readAll("script"))
	conflict(app.ErrTokensOff)(t, err)
	if got := trail(t, w.s, w.alice.acct.ID); got != (tokenTrail{}) {
		t.Errorf("a token asked for with the API and apps off left %+v", got)
	}
	exec(t, w.s, `UPDATE site_settings SET api = 1`)

	for range apitoken.MaxLive {
		w.make(t, w.alice, readAll("script"))
	}
	before := trail(t, w.s, w.alice.acct.ID)
	_, err = w.tokens.Make(t.Context(), w.sess(t, w.alice), readAll("one too many"))
	conflict(app.ErrTooManyTokens)(t, err)
	if got := trail(t, w.s, w.alice.acct.ID); got != before {
		t.Errorf("one token too many left %+v, want %+v as before", got, before)
	}
}

// TestMakeWritesEventAndMail: a token made records one token-made event,
// with its name, and queues one token-made message; neither, nor the
// operator's log, holds the token or its digest, which the database
// holds alone.
func TestMakeWritesEventAndMail(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	m := w.make(t, w.alice, readAll("laptop script"))
	if m.Ends != at.Add(90*24*time.Hour) {
		t.Errorf("the token ends %v, want 90 days on", m.Ends)
	}
	user := w.alice.acct.ID
	if got := w.eventsOf(t, user); !slices.Contains(got, "token-made") {
		t.Errorf("events %q, want token-made", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'token-made'
		AND detail = 'laptop script'`, user); n != 1 {
		t.Errorf("%d token-made events naming the token, want 1", n)
	}
	info := w.only(t, w.alice)
	w.wantMail(t, "after Make", user, "token-made "+info.PublicID.String())
	digest := m.Secret.Digest()
	if n := count(t, w.s, `SELECT count(*) FROM api_tokens WHERE digest = ?`, digest[:]); n != 1 {
		t.Error("the database does not hold the token's digest")
	}
	var held bytes.Buffer
	for _, q := range []string{
		`SELECT group_concat(coalesce(detail, ''), ' ') FROM security_events`,
		`SELECT group_concat(detail, ' ') FROM mail_outbox`,
	} {
		var s string
		if err := w.s.DB().QueryRowContext(t.Context(), q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		held.WriteString(s)
	}
	held.WriteString(w.logs.String())
	secrets := append(encodings([]byte(m.Secret.Reveal())), encodings(digest[:])...)
	secrets = append(secrets, []byte(strings.TrimPrefix(m.Secret.Reveal(), apitoken.Prefix)))
	for _, s := range secrets {
		if bytes.Contains(held.Bytes(), s) {
			t.Fatalf("the events, the mail or the log hold the token or its digest: %s", held.String())
		}
	}
}

// TestCallerRefusals: a live token is its account's caller; an unknown
// or malformed one, one expired, revoked or ended by a reset, one whose
// account is off or not approved, or held in a row no Pisati writes, and
// any with the API off are each the same *app.UnauthenticatedError.
func TestCallerRefusals(t *testing.T) {
	t.Parallel()
	unknown := func(t *testing.T) string {
		t.Helper()
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatal(err)
		}
		s, err := apitoken.NewSecret(b)
		if err != nil {
			t.Fatal(err)
		}
		return s.Reveal()
	}
	for _, c := range []struct {
		name string
		// spoil returns the token to present once made is the live one.
		spoil func(t *testing.T, w *tokenWorld, made string) string
	}{
		{"unknown", func(t *testing.T, _ *tokenWorld, _ string) string { return unknown(t) }},
		{"malformed", func(_ *testing.T, _ *tokenWorld, made string) string { return made[:len(made)-1] }},
		{"without its prefix", func(_ *testing.T, _ *tokenWorld, made string) string {
			return strings.TrimPrefix(made, apitoken.Prefix)
		}},
		{"expired", func(_ *testing.T, w *tokenWorld, made string) string {
			w.clock.set(at.Add(90 * 24 * time.Hour))
			return made
		}},
		{"revoked", func(t *testing.T, w *tokenWorld, made string) string {
			if err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), w.only(t, w.alice).PublicID); err != nil {
				t.Fatal(err)
			}
			return made
		}},
		{"ended by a reset", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE api_tokens SET ended_at = ?, ended_why = 'reset'`, ms(at))
			return made
		}},
		{"ended for a reason at no time", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE api_tokens SET ended_at = ?, ended_why = 'revoked'`, ms(time.Time{}))
			return made
		}},
		{"an account row no Pisati writes", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE users SET public_id = 'not an ID' WHERE id = ?`, w.alice.acct.ID)
			return made
		}},
		{"account off", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, w.alice.acct.ID)
			return made
		}},
		{"account not approved", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE users SET state = 'pending' WHERE id = ?`, w.alice.acct.ID)
			return made
		}},
		{"API off", func(t *testing.T, w *tokenWorld, made string) string {
			exec(t, w.s, `UPDATE site_settings SET api = 0`)
			return made
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newTokenWorld(t)
			made := w.make(t, w.alice, readAll("script")).Secret.Reveal()
			live, err := w.tokens.Caller(t.Context(), made)
			if err != nil || live.Account().ID != w.alice.acct.ID || !live.Grant().Scopes.Has(apitoken.ScopeRead) ||
				!live.Grant().Reach.All() {
				t.Fatalf("Caller of the live token = %+v, %v; want alice's, to read every blog", live.Account(), err)
			}
			if got := w.tokens.Info(live); got.Name.String() != "script" || got.Standing != apitoken.Live {
				t.Errorf("Info = %+v, want the live token named script", got)
			}
			_, err = w.tokens.Caller(t.Context(), c.spoil(t, w, made))
			if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
				t.Errorf("Caller = %v, want *app.UnauthenticatedError", err)
			}
			if strings.Contains(w.logs.String(), strings.TrimPrefix(made, apitoken.Prefix)[:20]) {
				t.Errorf("the operator's log holds the token: %s", w.logs.String())
			}
		})
	}
}

// TestListRefusesAnUnreadableToken: a token whose row says it ended for
// a reason, at the zero time, which no Pisati writes, makes List an
// error, never a panic.
func TestListRefusesAnUnreadableToken(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.make(t, w.alice, readAll("script"))
	exec(t, w.s, `UPDATE api_tokens SET ended_at = ?, ended_why = 'revoked'`, ms(time.Time{}))
	if list, err := w.tokens.List(t.Context(), w.sess(t, w.alice)); err == nil {
		t.Errorf("List = %+v, nil; want an error", list)
	}
}

// giveTokenPair stores a personal token and an app token as recovery finds them.
func (w *signInWorld) giveTokenPair(t *testing.T, user auth.UserID) func() error {
	t.Helper()
	s, now := w.s, w.now()
	tokens, err := app.NewTokens(app.TokensDeps{Store: s, Log: w.log, Clock: w.now, Rand: rand.Reader, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	secret, err := apitoken.NewSecret(raw)
	if err != nil {
		t.Fatal(err)
	}
	digest := secret.Digest()
	exec(t, s, "UPDATE site_settings SET apps=1")
	exec(t, s, `INSERT INTO blogs(public_id,user_id,name,title,visibility,renderer_version,renderer_fingerprint,rendered_role,render_stamp,created_at)
		VALUES (?,?,'notes','Notes','public',0,'','user','old',1)`, newPublicID(t).String(), user)
	exec(t, s, `INSERT INTO api_tokens (public_id,user_id,name,digest,may_read,may_create,may_update,may_delete,
        all_blogs,created_at,expires_at,app_client_id,app_name)
        VALUES (?,?,'script',randomblob(32),1,0,0,0,1,?,?,NULL,NULL),
               (?,?,'Pen',?,1,0,0,0,0,?,?,'https://example.com/','Pen')`,
		newPublicID(t).String(), user, ms(now), ms(now.Add(24*time.Hour)),
		newPublicID(t).String(), user, digest[:], ms(now), ms(now.Add(24*time.Hour)))
	exec(t, s, `INSERT INTO api_token_blogs(token_id,blog_id)
		SELECT t.id,b.id FROM api_tokens t JOIN blogs b ON t.user_id=b.user_id WHERE t.digest=? AND b.name='notes'`, digest[:])
	call := func() error {
		_, err := tokens.CallerFor(t.Context(), secret.Reveal(), app.SurfaceMicropub)
		return err
	}
	if err := call(); err != nil {
		t.Fatal("app token refused before recovery")
	}
	return call
}

// tokenCounts returns how many tokens of user are live, how many ended
// by a reset, and how many tokens-ended events its log holds.
func tokenCounts(t *testing.T, s *store.Store, user auth.UserID) [3]int {
	t.Helper()
	return [3]int{
		count(t, s, `SELECT count(*) FROM api_tokens WHERE user_id = ? AND ended_at IS NULL`, user),
		count(t, s, `SELECT count(*) FROM api_tokens WHERE user_id = ? AND ended_why = 'reset'`, user),
		count(t, s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'tokens-ended'`, user),
	}
}

// wantTokensEnded fails the test unless both tokens giveTokenPair gave user
// ended by a reset, and one tokens-ended was recorded.
func wantTokensEnded(t *testing.T, s *store.Store, user auth.UserID, call func() error) {
	t.Helper()
	if got, want := tokenCounts(t, s, user), [3]int{0, 2, 1}; got != want {
		t.Errorf("live, ended by a reset, tokens-ended events = %v, want %v", got, want)
	}
	if _, ok := errors.AsType[*app.UnauthenticatedError](call()); !ok {
		t.Error("Micropub did not refuse the recovered account's token")
	}
}

// wantTokensKept fails the test unless both tokens giveTokenPair gave user
// are live, and no tokens-ended was recorded.
func wantTokensKept(t *testing.T, s *store.Store, user auth.UserID, call func() error) {
	t.Helper()
	if got, want := tokenCounts(t, s, user), [3]int{2, 0, 0}; got != want {
		t.Errorf("live, ended by a reset, tokens-ended events = %v, want %v", got, want)
	}
	if call() != nil {
		t.Error("Micropub refused the app token")
	}
}

// TestRecoveriesEndTokens: a password reset by email, a recovery code
// used at sign-in or to prove the app while setting up, and the
// operator's reset each end every token of the account and record one
// tokens-ended; a password change and a sign-out everywhere end none.
func TestRecoveriesEndTokens(t *testing.T) {
	t.Parallel()
	t.Run("pending app grants", func(t *testing.T) {
		testtier.Slow(t)
		for _, live := range []int{0, 1} {
			w := newAppWorld(t)
			if live == 1 {
				w.exchange(t, w.scoped(t))
			}
			scoped, identity := w.scoped(t), w.grant(t, "profile")
			if _, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, w.alice.acct.Username, app.ResetPassword, app.ResetAtOnce); err != nil {
				t.Fatal(err)
			}
			if got := tokenCounts(t, w.s, w.alice.acct.ID); got != [3]int{0, live, live} {
				t.Errorf("unexpected recovery counts %v", got)
			}
			if count(t, w.s, "SELECT count(*) FROM app_codes WHERE token_id IS NOT NULL") != live {
				t.Error("lost spent code association")
			}
			wantBadCode(t, second(w.apps.Redeem(t.Context(), scoped)))
			_, _, err := w.apps.RedeemProfile(t.Context(), identity)
			wantBadCode(t, err)
		}
	})
	t.Run("password reset by email", func(t *testing.T) {
		t.Parallel()
		w := newMailResetWorld(t)
		alice, key, _ := w.alice(t)
		call := w.giveTokenPair(t, alice.ID)
		w.mustReset(t, "the reset", w.link(t, alice.ID), codeAt(t, key, w.now()).Reveal())
		wantTokensEnded(t, w.s, alice.ID, call)
	})
	t.Run("recovery code at sign-in", func(t *testing.T) {
		t.Parallel()
		w := newSignInWorld(t)
		alice, _, codes := w.alice(t)
		call := w.giveTokenPair(t, alice.ID)
		w.second(t, w.toSecondStep(t, "alice", auth.Token{}), &app.RecoveryCode{Code: codes[0]}, firefoxOnMac)
		wantTokensEnded(t, w.s, alice.ID, call)
	})
	t.Run("recovery code proving the app while setting up", func(t *testing.T) {
		t.Parallel()
		w := newEnrolWorld(t)
		alice, _, codes := w.alice(t)
		exec(t, w.s, `UPDATE users SET password_hash = NULL WHERE id = ?`, alice.ID)
		value := renewWith(t, w.sessions, alice.ID, auth.MethodEnrolment, firefoxOnMac).Value
		w.setPassword(t, value)
		call := w.giveTokenPair(t, alice.ID)
		if _, err := w.enrol.ProveTOTP(t.Context(), w.session(t, value), &app.RecoveryCode{Code: codes[0]},
			app.DeviceCookie{}, auth.Token{}); err != nil {
			t.Fatalf("ProveTOTP: %v", err)
		}
		wantTokensEnded(t, w.s, alice.ID, call)
	})
	t.Run("the operator's reset", func(t *testing.T) {
		t.Parallel()
		w := newSignInWorld(t)
		alice, _, _ := w.alice(t)
		call := w.giveTokenPair(t, alice.ID)
		if _, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, alice.Username, app.ResetPassword,
			app.ResetAtOnce); err != nil {
			t.Fatalf("Reset: %v", err)
		}
		wantTokensEnded(t, w.s, alice.ID, call)
	})
	t.Run("password change", func(t *testing.T) {
		t.Parallel()
		w := newManageWorld(t)
		alice, _, _ := w.alice(t)
		call := w.giveTokenPair(t, alice.ID)
		if _, err := w.manage.ChangePassword(t.Context(), loaded(t, w.sessions, w.signedIn(t, alice), "alice's session"),
			aliceTyped, newPhrase, newPhrase, app.DeviceCookie{}); err != nil {
			t.Fatalf("ChangePassword: %v", err)
		}
		wantTokensKept(t, w.s, alice.ID, call)
	})
	t.Run("sign out everywhere", func(t *testing.T) {
		t.Parallel()
		w := newSignInWorld(t)
		alice, _, _ := w.alice(t)
		call := w.giveTokenPair(t, alice.ID)
		if _, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, alice.Username); err != nil {
			t.Fatalf("SignOutUser: %v", err)
		}
		wantTokensKept(t, w.s, alice.ID, call)
	})
}

// TestRefusedUseLoggedOnceADay: each use of a revoked token is told to
// the operator's log, naming the token by its public ID; two in a day
// record one token-refused, with the token's name, and one a day later a
// second. An unknown token records none.
func TestRefusedUseLoggedOnceADay(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	made := w.make(t, w.alice, readAll("laptop script")).Secret.Reveal()
	id := w.only(t, w.alice).PublicID
	if err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), id); err != nil {
		t.Fatal(err)
	}
	refused := func() int {
		t.Helper()
		return count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'token-refused'
			AND detail = 'laptop script'`, w.alice.acct.ID)
	}
	use := func(token string, after time.Duration) {
		t.Helper()
		w.clock.set(at.Add(after))
		if _, err := w.tokens.Caller(t.Context(), token); !errors.As(err, new(*app.UnauthenticatedError)) {
			t.Fatalf("Caller = %v, want *app.UnauthenticatedError", err)
		}
	}
	use(made, time.Minute)
	use(made, time.Hour)
	if n := refused(); n != 1 {
		t.Errorf("after two uses in a day, %d token-refused events, want 1", n)
	}
	use(made, 25*time.Hour)
	if n := refused(); n != 2 {
		t.Errorf("after a use a day later, %d token-refused events, want 2", n)
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	other, err := apitoken.NewSecret(b)
	if err != nil {
		t.Fatal(err)
	}
	before := count(t, w.s, `SELECT count(*) FROM security_events`)
	use(other.Reveal(), 26*time.Hour)
	if n := count(t, w.s, `SELECT count(*) FROM security_events`); n != before {
		t.Errorf("an unknown token recorded %d events, want none", n-before)
	}
	logged := w.logs.String()
	if n := strings.Count(logged, `"msg":"a call was refused, as the token it gave has ended","token":"`+id.String()+`"`); n != 3 {
		t.Errorf("the operator's log tells of %d uses of the revoked token by its public ID, want 3:\n%s", n, logged)
	}
	if n := strings.Count(logged, `"msg":"a call was refused, as the token it gave is not one","why":"unknown"`); n != 1 {
		t.Errorf("the operator's log tells of %d uses of an unknown token, want 1:\n%s", n, logged)
	}
	if strings.Contains(w.logs.String(), strings.TrimPrefix(made, apitoken.Prefix)) ||
		strings.Contains(w.logs.String(), strings.TrimPrefix(other.Reveal(), apitoken.Prefix)) {
		t.Errorf("the operator's log holds a token: %s", w.logs.String())
	}
}

// TestRefusedUseUnmarkedIsStillOneAnswer: when a refused use cannot be
// marked in the database, the call is still refused as every other
// unusable token is, and the operator's log says the mark failed,
// naming the token by its public ID alone.
func TestRefusedUseUnmarkedIsStillOneAnswer(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	made := w.make(t, w.alice, readAll("script")).Secret.Reveal()
	id := w.only(t, w.alice).PublicID
	if err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), id); err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `CREATE TRIGGER refuse_mark BEFORE UPDATE OF refused_logged_at ON api_tokens
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	_, err := w.tokens.Caller(t.Context(), made)
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok || err.Error() != (&app.UnauthenticatedError{}).Error() {
		t.Errorf("Caller = %v, want the one *app.UnauthenticatedError, saying nothing more", err)
	}
	logged := w.logs.String()
	if n := strings.Count(logged, `"msg":"a token's refused use cannot be recorded","token":"`+id.String()+`"`); n != 1 {
		t.Errorf("the operator's log tells of %d failed marks of the token, want 1:\n%s", n, logged)
	}
	if strings.Contains(logged, strings.TrimPrefix(made, apitoken.Prefix)) {
		t.Errorf("the operator's log holds the token: %s", logged)
	}
}

// TestLastUseWrittenRarely: a token's last use is stored at its first
// use, kept through a use 5 minutes later, and moved by one 11 minutes on.
func TestLastUseWrittenRarely(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	made := w.make(t, w.alice, readAll("script")).Secret.Reveal()
	use := func(after time.Duration) time.Time {
		t.Helper()
		w.clock.set(at.Add(after))
		c, err := w.tokens.Caller(t.Context(), made)
		if err != nil {
			t.Fatalf("Caller: %v", err)
		}
		w.tokens.Used(t.Context(), c)
		return w.only(t, w.alice).LastUsed
	}
	if got := w.only(t, w.alice).LastUsed; !got.IsZero() {
		t.Errorf("a token never used was last used at %v", got)
	}
	if got := use(time.Minute); !got.Equal(at.Add(time.Minute)) {
		t.Errorf("after the first use, last used at %v, want %v", got, at.Add(time.Minute))
	}
	if got := use(6 * time.Minute); !got.Equal(at.Add(time.Minute)) {
		t.Errorf("after a use 5 minutes on, last used at %v, want it kept at %v", got, at.Add(time.Minute))
	}
	if got := use(12 * time.Minute); !got.Equal(at.Add(12 * time.Minute)) {
		t.Errorf("after a use 11 minutes on, last used at %v, want %v", got, at.Add(12*time.Minute))
	}
}

// TestChosenBlogDeleted: a token of two chosen blogs keeps working on one
// when the other is deleted; once both are, it reaches no blog, and is
// still listed, live.
func TestChosenBlogDeleted(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.perAccount(t, "3")
	ctx := t.Context()
	var chosen []account.PublicID
	for _, name := range []string{"notes", "travel"} {
		b, err := w.blogs.Make(ctx, w.sess(t, w.alice), name)
		if err != nil {
			t.Fatalf("Make(%s): %v", name, err)
		}
		chosen = append(chosen, b.PublicID)
	}
	r := readAll("script")
	r.AllBlogs, r.Blogs = false, chosen
	made := w.make(t, w.alice, r).Secret.Reveal()
	reads := func(id account.PublicID) error {
		t.Helper()
		c, err := w.tokens.Caller(ctx, made)
		if err != nil {
			t.Fatalf("Caller: %v", err)
		}
		_, err = w.blogs.Get(ctx, c, id)
		return err
	}
	if err := w.blogs.Delete(ctx, w.sess(t, w.alice), chosen[0], "notes"); err != nil {
		t.Fatalf("Delete(notes): %v", err)
	}
	if err := reads(chosen[1]); err != nil {
		t.Errorf("the token on its blog left: %v", err)
	}
	if err := w.blogs.Delete(ctx, w.sess(t, w.alice), chosen[1], "travel"); err != nil {
		t.Fatalf("Delete(travel): %v", err)
	}
	if err := reads(w.alice.blog.PublicID); !errors.As(err, new(*app.NotFoundError)) {
		t.Errorf("the token with no blog left, on its account's first blog: %v, want *app.NotFoundError", err)
	}
	if info := w.only(t, w.alice); info.AllBlogs || len(info.Blogs) != 0 || info.Standing != apitoken.Live {
		t.Errorf("the token with no blog left is listed as %+v, want live, with no blog", info)
	}
}

// TestSweepRemovesLongEnded: the sweep deletes a token
// apitoken.KeptAfterEnd after it was revoked, and keeps a live one.
func TestSweepRemovesLongEnded(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.make(t, w.alice, readAll("revoked"))
	if err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), w.only(t, w.alice).PublicID); err != nil {
		t.Fatal(err)
	}
	w.make(t, w.alice, readAll("live"))
	w.clock.set(at.Add(apitoken.KeptAfterEnd - time.Minute))
	if n, err := w.tokens.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("Sweep before its time = %d, %v; want 0", n, err)
	}
	w.clock.set(at.Add(apitoken.KeptAfterEnd + time.Minute))
	if n, err := w.tokens.Sweep(t.Context()); err != nil || n != 1 {
		t.Errorf("Sweep = %d, %v; want 1", n, err)
	}
	if got := schemaNames(t, w.s); !slices.Equal(got, []string{"live"}) {
		t.Errorf("the tokens left are %q, want the live one", got)
	}
}

// schemaNames returns the names of every token s holds, in their order.
func schemaNames(t *testing.T, s *store.Store) []string {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT name FROM api_tokens ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestExportListsTokensWithoutSecrets: account.json lists each live token
// by its name, scopes, blogs and dates, leaves out a revoked one, and
// the zip holds neither token nor digest.
func TestExportListsTokensWithoutSecrets(t *testing.T) {
	w := newTokenWorld(t)
	gone := w.make(t, w.alice, readAll("revoked"))
	if err := w.tokens.Revoke(t.Context(), w.sess(t, w.alice), w.only(t, w.alice).PublicID); err != nil {
		t.Fatal(err)
	}
	r := app.TokenRequest{
		Name: "laptop script", Scopes: []string{"create", "read", "draft"}, Blogs: []account.PublicID{w.alice.blog.PublicID},
		Life: "30",
	}
	kept := w.make(t, w.alice, r)
	e, err := w.accounts.Export(t.Context(), w.sess(t, w.alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	u := unzip(t, e)
	want := []exportedToken{{
		Name: "laptop script", Scopes: []string{"read", "create", "draft"}, AllBlogs: false, Blogs: []string{"alice"},
		Made: at, Ends: at.Add(30 * 24 * time.Hour),
	}}
	if got := u.document(t).Tokens; !slices.EqualFunc(got, want, func(a, b exportedToken) bool {
		return a.Name == b.Name && slices.Equal(a.Scopes, b.Scopes) && a.AllBlogs == b.AllBlogs &&
			slices.Equal(a.Blogs, b.Blogs) && a.Made.Equal(b.Made) && a.Ends.Equal(b.Ends) && a.LastUsed == nil
	}) {
		t.Errorf("account.json lists the tokens %+v, want %+v", got, want)
	}
	for _, m := range []app.MadeToken{gone, kept} {
		digest := m.Secret.Digest()
		for _, s := range append(encodings([]byte(m.Secret.Reveal())), encodings(digest[:])...) {
			for name, f := range u.files {
				if bytes.Contains(f, s) {
					t.Fatalf("the export's %s holds a token or its digest", name)
				}
			}
		}
	}
}

func (w *tokenWorld) draftCaller(t *testing.T, more ...string) app.TokenCaller {
	t.Helper()
	r := readAll("drafts")
	r.Scopes = append([]string{"draft"}, more...)
	m := w.make(t, w.alice, r)
	c, err := w.tokens.Caller(t.Context(), m.Secret.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDraftTokenMakesDraftsOnly(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newTokenWorld(t)
	c := w.draftCaller(t)
	ctx, blog, key := t.Context(), w.alice.blog.PublicID, newKey(t)
	e := text("Draft")
	made, err := w.posts.Create(ctx, c, blog, key, e, app.HowSave)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := w.posts.Create(ctx, c, blog, key, e, app.HowSave); err != nil || !again.Again || again.ID != made.ID {
		t.Fatalf("draft replay = %+v, %v", again, err)
	}
	written := func() [4]int {
		return [4]int{
			w.count(t, "SELECT count(*) FROM posts"), w.count(t, "SELECT count(*) FROM revisions"),
			len(w.postJobs.args), len(w.postJobs.at),
		}
	}
	before := written()
	for _, date := range []string{"", at.Add(24 * time.Hour).UTC().Format("2006-01-02T15:04")} {
		if date != "" {
			e.Date = formDate(date)
		}
		_, err := w.posts.Create(ctx, c, blog, newKey(t), e, app.HowPublish)
		if _, ok := errors.AsType[*app.ForbiddenError](err); !ok {
			t.Errorf("publish with date %q: %v, want ForbiddenError", date, err)
		}
		if written() != before || w.row(t, made.ID).state != "draft" {
			t.Errorf("publish with date %q changed the draft, posts, revisions or jobs", date)
		}
	}
}

func TestDraftWithUpdatePublishes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newTokenWorld(t)
	c := w.draftCaller(t, "update")
	e := text("Draft")
	made, err := w.posts.Create(t.Context(), c, w.alice.blog.PublicID, newKey(t), e, app.HowSave)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.posts.Save(t.Context(), c, made.ID, 1, e, app.HowPublish); err != nil {
		t.Fatal(err)
	}
	if got := w.row(t, made.ID).state; got != "published" {
		t.Errorf("after publish: %q", got)
	}
}
