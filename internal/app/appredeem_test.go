// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func (w *appWorld) grant(t *testing.T, ask string, allow ...string) indieauth.CodeRequest {
	t.Helper()
	q := appQuery()
	verifier := freshVerifier()
	digest := sha256.Sum256([]byte(verifier))
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(digest[:]))
	q.Set("scope", ask)
	c, err := w.apps.Begin(t.Context(), w.session, q)
	if err != nil {
		t.Fatal(err)
	}
	to, err := w.apps.Approve(t.Context(), w.session, app.ConsentDecision{
		Handle: c.Handle, Blog: w.alice.blog.PublicID, Scopes: allow, Life: "90",
	})
	if err != nil {
		t.Fatal(err)
	}
	return indieauth.CodeRequest{
		Code: appParams(t, to).Get("code"), ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), Verifier: verifier,
	}
}

func (w *appWorld) scoped(t *testing.T) indieauth.CodeRequest {
	t.Helper()
	return w.grant(t, "create update profile", "create", "update")
}

func (w *appWorld) exchange(t *testing.T, r indieauth.CodeRequest) app.Redeemed {
	t.Helper()
	got, err := w.apps.Redeem(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantBadCode(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[*app.InvalidError](err); !ok || !errors.Is(err, app.ErrBadCode) {
		t.Error("expected invalid code")
	}
}

func TestRedeemMakesAnAppToken(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	got := w.exchange(t, r)
	info := w.only(t, w.alice)
	if info.App.ClientID != r.ClientID || info.App.Name != "Pen" || info.Name.String() != "Pen (example.com)" ||
		info.AllBlogs || len(info.Blogs) != 1 || info.Blogs[0].PublicID != w.alice.blog.PublicID {
		t.Fatal("wrong grant")
	}
	if got.ExpiresIn != 90*24*time.Hour || got.Me != httpsBase+"/alice/" || got.Profile == nil ||
		got.Profile.Name != "alice" || got.Profile.URL != got.Me || len(got.Scopes.List()) != 2 {
		t.Fatal("wrong answer")
	}
	if count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='app-approved' AND detail='Pen (example.com)'") != 1 {
		t.Fatal("missing event")
	}
	w.wantMail(t, "after approval", w.alice.acct.ID, "token-made "+info.PublicID.String())
	parts, err := mailview.Account(msg.English, mail.KindTokenMade, mailview.AccountValues{Site: "Here", Base: httpsBase, Token: info})
	if err != nil || parts.Subject != "An app was approved on Here" ||
		!strings.Contains(strings.Join(strings.Fields(parts.Flowed), " "), `The app "Pen" (example.com) was approved to use your blog "alice". It may: create, update. Its token ends on`) {
		t.Fatal("wrong app mail")
	}
	if _, err := w.tokens.Caller(t.Context(), got.Secret.Reveal()); err != nil {
		t.Fatal(err)
	}
}

func TestEveryBadCodeIsOneError(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	synctest.Test(t, func(t *testing.T) {
		for _, why := range []string{"unknown", "used", "client", "redirect", "missing", "wrong", "late"} {
			r := w.scoped(t)
			switch why {
			case "unknown":
				r.Code = freshVerifier()
			case "used":
				bad := r
				bad.Verifier = ""
				wantBadCode(t, second(w.apps.Redeem(t.Context(), bad)))
			case "client":
				r.ClientID = strings.ToLower(r.ClientID)
			case "redirect":
				r.RedirectURI = strings.ToLower(r.RedirectURI)
			case "missing":
				r.Verifier = ""
			case "wrong":
				r.Verifier = freshVerifier()
			case "late":
				time.Sleep(61 * time.Second)
				w.clock.set(at.Add(61 * time.Second))
			}
			wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
		}
	})
	if trail(t, w.s, w.alice.acct.ID) != (tokenTrail{}) {
		t.Fatal("unexpected token")
	}
}

func TestWrongVerifierSpendsTheCode(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	bad := r
	bad.Verifier = freshVerifier()
	wantBadCode(t, second(w.apps.Redeem(t.Context(), bad)))
	wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
}

func TestSecondUseEndsTheFirstToken(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	got := w.exchange(t, r)
	for range 2 {
		wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
	}
	if _, err := w.tokens.Caller(t.Context(), got.Secret.Reveal()); err == nil ||
		w.only(t, w.alice).Standing != apitoken.Revoked || count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='token-code-reused'") != 1 {
		t.Fatal("reuse did not revoke exactly once")
	}
}

func TestScopelessCodeAtTheTokenEndpoint(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.grant(t, "profile")
	wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
	_, _, err := w.apps.RedeemProfile(t.Context(), r)
	wantBadCode(t, err)
}

func TestScopedCodeAtTheAuthorizationEndpoint(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	_, _, err := w.apps.RedeemProfile(t.Context(), r)
	wantBadCode(t, err)
	wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
}

func TestProfileOnlyWhenAsked(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	for _, ask := range []string{"profile", ""} {
		me, p, err := w.apps.RedeemProfile(t.Context(), w.grant(t, ask))
		if err != nil || me != httpsBase+"/alice/" || (p != nil) != (ask != "") || p != nil && (p.Name != "alice" || p.URL != me) {
			t.Fatal("wrong profile")
		}
	}
	if count(t, w.s, "SELECT count(*) FROM mail_outbox") != 0 || count(t, w.s, "SELECT count(*) FROM api_tokens") != 0 {
		t.Fatal("sign-in issued a token or mail")
	}
	if w.exchange(t, w.grant(t, "draft", "draft")).Profile != nil {
		t.Fatal("unexpected profile")
	}
}

func TestRedeemAtTheLimit(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	for range apitoken.MaxLive {
		w.make(t, w.alice, readAll("script"))
	}
	wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
	if count(t, w.s, "SELECT count(*) FROM app_codes WHERE used_at IS NOT NULL") != 1 {
		t.Fatal("not spent")
	}
}

func TestRedeemAfterTheBlogIsGone(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	for _, change := range []string{
		"UPDATE blogs SET standing='suspended'", "UPDATE users SET state='disabled'", "UPDATE blogs SET visibility='private'", "DELETE FROM blogs",
	} {
		r := w.scoped(t)
		exec(t, w.s, change)
		wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
		exec(t, w.s, "UPDATE blogs SET standing='normal',visibility='public'")
		exec(t, w.s, "UPDATE users SET state='active'")
	}
}

func TestRedeemSwitch(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	p := w.grant(t, "profile")
	w.switchApps(t, site.Off)
	_, _, err := w.apps.RedeemProfile(t.Context(), p)
	for _, e := range []error{err, second(w.apps.Redeem(t.Context(), r))} {
		if _, ok := errors.AsType[*app.NotFoundError](e); !ok {
			t.Error("expected missing endpoint")
		}
	}
	w.switchApps(t, site.On)
	w.exchange(t, r)
}

func TestApprovedTwiceKeepsBoth(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	one := w.exchange(t, w.scoped(t))
	two := w.exchange(t, w.scoped(t))
	for _, got := range []app.Redeemed{one, two} {
		if _, err := w.tokens.Caller(t.Context(), got.Secret.Reveal()); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='app-approved'") != 2 ||
		count(t, w.s, "SELECT count(*) FROM api_tokens") != 2 || count(t, w.s, "SELECT count(*) FROM mail_outbox WHERE kind='token-made'") != 2 {
		t.Fatal("expected two approvals")
	}
}

func TestExportNamesTheApp(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	w.exchange(t, r)
	e, err := w.accounts.Export(t.Context(), w.session)
	if err != nil {
		t.Fatal(err)
	}
	list := unzip(t, e).document(t).Tokens
	if len(list) != 1 || list[0].App == nil || list[0].App.ClientID != r.ClientID || list[0].App.Name != "Pen" {
		t.Fatal("missing exported app")
	}
}

func TestCodesAreSwept(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	w.exchange(t, w.scoped(t))
	w.scoped(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		for _, want := range []int{0, 2} {
			time.Sleep(12*time.Hour + time.Second)
			w.clock.set(at.Add(time.Since(start)))
			if n, err := w.apps.Sweep(t.Context()); err != nil || n != want {
				t.Fatalf("swept %d, want %d: %v", n, want, err)
			}
		}
	})
}

func freshVerifier() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func TestSurfaces(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	personal := w.make(t, w.alice, readAll("mine")).Secret.Reveal()
	exec(t, w.s, "UPDATE site_settings SET api=0")
	approved := w.exchange(t, w.scoped(t)).Secret.Reveal()
	for _, tc := range []struct {
		api, apps                          int
		personalAPI, approvedAPI, micropub bool
	}{
		{0, 0, false, false, false},
		{0, 1, false, false, true},
		{1, 0, true, false, false},
		{1, 1, true, true, true},
	} {
		exec(t, w.s, "UPDATE site_settings SET api=?,apps=?", tc.api, tc.apps)
		for _, token := range []struct {
			presented string
			api       bool
			clientID  string
		}{
			{personal, tc.personalAPI, ""},
			{approved, tc.approvedAPI, appQuery().Get("client_id")},
		} {
			for _, on := range []app.TokenSurface{app.SurfaceAPI, app.SurfaceMicropub} {
				want := token.api
				if on == app.SurfaceMicropub {
					want = tc.micropub
				}
				c, err := w.tokens.CallerFor(t.Context(), token.presented, on)
				if want {
					if err != nil || w.tokens.Info(c).App.ClientID != token.clientID {
						t.Errorf("expected access for %q on %d with %+v", token.clientID, on, tc)
					}
				} else if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
					t.Errorf("expected refusal for %q on %d with %+v", token.clientID, on, tc)
				}
				if on == app.SurfaceAPI {
					if _, err := w.tokens.Caller(t.Context(), token.presented); (err == nil) != want {
						t.Error("Caller and API disagree")
					}
				}
			}
		}
	}
}

func TestRevokePresented(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	r := w.scoped(t)
	made := w.exchange(t, r).Secret.Reveal()
	for _, presented := range []string{apitoken.Prefix + freshVerifier(), "malformed", made, made} {
		if err := w.tokens.RevokePresented(t.Context(), presented); err != nil {
			t.Fatal(err)
		}
		if presented != made && w.only(t, w.alice).Standing != apitoken.Live {
			t.Fatal("unknown token ended another token")
		}
	}
	if w.only(t, w.alice).Standing != apitoken.Revoked || count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='token-revoked'") != 1 {
		t.Fatal("expected one revocation")
	}
	wantBadCode(t, second(w.apps.Redeem(t.Context(), r)))
	if count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='token-code-reused'") != 0 {
		t.Fatal("replay ended an ended token")
	}
	personal := w.make(t, w.alice, readAll("mine"))
	exec(t, w.s, "UPDATE site_settings SET api=0")
	if err := w.tokens.RevokePresented(t.Context(), personal.Secret.Reveal()); err != nil || count(t, w.s, "SELECT count(*) FROM api_tokens WHERE ended_why='revoked'") != 2 {
		t.Fatal("held personal token not revoked")
	}
}
