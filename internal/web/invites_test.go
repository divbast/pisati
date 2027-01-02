// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// operatorInvite makes an invite of uses uses, as pisati invite create
// does, failing the test on an error, and returns it and its token.
func (p *pisati) operatorInvite(uses int) (app.Invite, auth.Token) {
	p.t.Helper()
	inv, tok, err := p.invites.Make(p.t.Context(), &app.MakerOperator{}, app.InviteSpec{Uses: uses})
	if err != nil {
		p.t.Fatalf("Make: %v", err)
	}
	return inv, tok
}

// maker makes the active account name of role r, set up, and returns it
// and the cookie of a session of it that has just signed in with a
// passkey, so that it is full and fresh.
func (p *pisati) maker(name string, r account.Role) (account.Account, *http.Cookie) {
	p.t.Helper()
	a := p.account(name, r)
	p.exec(`UPDATE users SET enrolled_at = created_at WHERE id = ?`, a.ID)
	return a, p.signIn(a, auth.MethodPasskey, firefoxOnMac)
}

// inviteForm is the form that makes an invite: expires and uses as typed.
func inviteForm(expires, uses string) url.Values {
	return url.Values{"expires": {expires}, "uses": {uses}}
}

// fromInvites is the header a form posted from the invites page sends.
var fromInvites = map[string]string{"Referer": origin + "/account/invites"}

// postInvites posts form to target from the invites page, with cookie
// alone.
func (p *pisati) postInvites(target string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: target, body: form.Encode(), header: fromInvites,
		cookies: []*http.Cookie{cookie}, remote: newAddress(),
	})
}

// postInvite posts form to the invites page's form from that page, with
// the browser's cookies, as a browser at the address remote does.
func (b *browser) postInvite(remote string, form url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.do(request{
		method: http.MethodPost, target: "/account/invites", body: form.Encode(), header: fromInvites,
		cookies: b.sent(), remote: remote,
	}))
}

// madeInvite makes an invite with form, as a browser holding the session
// cookie cookie does: the invites page, which begins its step; the form,
// which must send the browser back to that page; and the page, which it
// returns, parsed, with the link it shows once.
func (p *pisati) madeInvite(t *testing.T, form url.Values, cookie *http.Cookie) *html.Node {
	t.Helper()
	b := p.newBrowser(t, cookie)
	b.page("/account/invites", http.StatusOK)
	wantRedirect(t, b.postInvite(newAddress(), form), "/account/invites", "the invites form")
	return b.page("/account/invites", http.StatusOK)
}

// linkRE is the invite link the invites page shows once.
var linkRE = regexp.MustCompile(`^https://blog\.example\.org/invite/([A-Za-z0-9_-]{43})$`)

// shownLink returns the token of the invite link the page doc shows,
// failing the test unless it shows one, in a field to copy it from,
// labelled as shown once.
func shownLink(t *testing.T, doc *html.Node) auth.Token {
	t.Helper()
	l := msg.English
	field := one(t, byAttr(doc, "input", "id", "invite-link"), "the invite link's field")
	if _, ok := attr(field, "readonly"); !ok {
		t.Error("the invite link's field can be typed in")
	}
	label := one(t, byAttr(doc, "label", "for", "invite-link"), "the invite link's label")
	if text(label) != msg.InviteLinkShownOnce(l) {
		t.Errorf("the invite link is labelled %q, want %q", text(label), msg.InviteLinkShownOnce(l))
	}
	v, _ := attr(field, "value")
	m := linkRE.FindStringSubmatch(v)
	if m == nil {
		t.Fatalf("the invite link is %q, want the site's /invite/ and a token", v)
	}
	tok, ok := auth.ParseToken(m[1])
	if !ok {
		t.Fatalf("the invite link's token is no token")
	}
	return tok
}

// wantInvitesForm fails the test unless doc offers the form that makes an
// invite, posting to /account/invites: how long it works, chosen chosen,
// and how many accounts it makes, 1 to 100, uses given, with the field at
// fault, if any, saying problem beside it.
func wantInvitesForm(t *testing.T, doc *html.Node, chosen app.InviteExpiry, uses, problem, what string) {
	t.Helper()
	l := msg.English
	form := one(t, byAttr(doc, "form", "action", "/account/invites"), what+": the form that makes an invite")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("%s: the form's method is %q, want post", what, m)
	}
	sel := one(t, byAttr(form, "select", "name", "expires"), what+": the expiry's field")
	var options []string
	for _, o := range all(sel, "option") {
		v, _ := attr(o, "value")
		_, chosen := attr(o, "selected")
		options = append(options, v+" "+text(o)+map[bool]string{true: " chosen", false: ""}[chosen])
	}
	want := []string{"1d " + msg.Expiry1Day(l), "7d " + msg.Expiry7Days(l), "30d " + msg.Expiry30Days(l)}
	for i, e := range []app.InviteExpiry{app.Expiry1Day, app.Expiry7Days, app.Expiry30Days} {
		if e == chosen {
			want[i] += " chosen"
		}
	}
	if !slices.Equal(options, want) {
		t.Errorf("%s: the expiries are %q, want %q", what, options, want)
	}
	id, _ := attr(sel, "id")
	if label := one(t, byAttr(doc, "label", "for", id), what+": the expiry's label"); text(label) != msg.ExpiresLabel(l) {
		t.Errorf("%s: the expiry is labelled %q", what, text(label))
	}
	field := one(t, byAttr(form, "input", "name", "uses"), what+": the uses' field")
	for key, want := range map[string]string{"type": "number", "min": "1", "max": "100", "value": uses, "id": "invite-uses"} {
		if got, _ := attr(field, key); got != want {
			t.Errorf("%s: the uses' field has %s %q, want %q", what, key, got, want)
		}
	}
	if label := one(t, byAttr(doc, "label", "for", "invite-uses"), what+": the uses' label"); text(label) != msg.UsesLabel(l) {
		t.Errorf("%s: the uses' field is labelled %q", what, text(label))
	}
	wantFieldProblem(t, doc, field, "invite-uses-error", problem, what)
	if got := text(one(t, all(form, "button"), what+": the form's buttons")); got != msg.MakeInviteButton(l) {
		t.Errorf("%s: the button says %q", what, got)
	}
}

// listedInvites returns what the invites page doc says of each invite, in
// its order, and whether each offers to withdraw it.
func listedInvites(t *testing.T, doc *html.Node) []string {
	t.Helper()
	list := byAttr(doc, "ul", "class", "invites")
	if len(list) == 0 {
		return nil
	}
	var out []string
	for _, li := range all(one(t, list, "the list of invites"), "li") {
		var said []string
		for _, p := range all(li, "p") {
			said = append(said, text(p))
		}
		for _, b := range all(li, "button") {
			said = append(said, "["+text(b)+"]")
		}
		out = append(out, strings.Join(said, " "))
	}
	return out
}

// TestInviteMake: an admin, signed in and just stepped up, makes an invite
// on its invites page: the form gives 7 days and one use, which the
// answer makes, showing its link once, to copy, and the invite in the
// list; the page shown again holds no link. Uses outside 1 to 100 are the
// form again, saying so beside the field. A session that has not just
// stepped up is sent to confirm it is its user, and back to the page. A
// user may only while every account may.
func TestInviteMake(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	_, cookie := p.maker("ada", account.RoleAdmin)
	w, doc := p.page("/account/invites", http.StatusOK, cookie)
	wantCache(t, w, noStore, "GET /account/invites")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("GET /account/invites: Cross-Origin-Embedder-Policy %q, want require-corp", got)
	}
	if h := text(one(t, all(doc, "h1"), "h1")); h != msg.InvitesTitle(l) {
		t.Errorf("the invites page is headed %q", h)
	}
	wantInvitesForm(t, doc, app.Expiry7Days, "1", "", "GET /account/invites")
	if listed := listedInvites(t, doc); len(listed) != 0 {
		t.Errorf("a new admin lists invites: %q", listed)
	}

	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("GET /account/invites: Referrer-Policy %q, want no-referrer", got)
	}

	// The form, sent twice, makes one invite, and sends the browser to the
	// page, which shows its link once.
	b := p.newBrowser(t, cookie)
	b.page("/account/invites", http.StatusOK)
	for i := range 2 {
		wantRedirect(t, b.postInvite(newAddress(), inviteForm("7d", "1")), "/account/invites",
			"the invites form, sent "+strconv.Itoa(i+1)+" times")
	}
	if n := p.count(`SELECT count(*) FROM invites`); n != 1 {
		t.Errorf("the form sent twice made %d invites, want 1", n)
	}
	w = b.get("/account/invites")
	if w.Code != http.StatusOK || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("the page of the invite made = %d, Referrer-Policy %q; want 200, no-referrer", w.Code,
			w.Header().Get("Referrer-Policy"))
	}
	wantCache(t, w, noStore, "the invite made")
	doc = parse(t, w)
	tok := shownLink(t, doc)
	if v, err := p.invites.Check(t.Context(), tok); err != nil || !v.Expires.Equal(clock.now().Add(7*24*time.Hour)) {
		t.Errorf("the invite shown = %+v, %v; want one that works for 7 days", v, err)
	}
	wantInvitesForm(t, doc, app.Expiry7Days, "1", "", "the invite made")
	wantListed := []string{msg.InviteExpires(l, clock.now().Add(7*24*time.Hour)) + " " + msg.InviteMade(l, 0) + " [" +
		msg.WithdrawButton(l) + "]"}
	if got := listedInvites(t, doc); !slices.Equal(got, wantListed) {
		t.Errorf("the invites listed are %q, want %q", got, wantListed)
	}
	w = b.get("/account/invites")
	if doc = parse(t, w); len(byAttr(doc, "input", "id", "invite-link")) != 0 || strings.Contains(w.Body.String(), tok.Reveal()) {
		t.Error("the invites page shown again holds the link")
	}
	if strings.Contains(w.Header().Get("Location"), tok.Reveal()) {
		t.Error("an answer's Location holds the invite's token")
	}
	if n := p.count(`SELECT count(*) FROM invites`); n != 1 {
		t.Errorf("the page shown again made %d invites, want 1", n)
	}
	if got := listedInvites(t, doc); !slices.Equal(got, wantListed) {
		t.Errorf("the invites listed are %q, want %q", got, wantListed)
	}
	if strings.Contains(p.logs.String(), tok.Reveal()) {
		t.Errorf("the log holds the invite's token:\n%s", p.logs)
	}

	for uses, problem := range map[string]string{
		"0": msg.InvalidReason(l, app.NotAllowed), "101": msg.InvalidReason(l, app.NotAllowed),
		"x": msg.InvalidReason(l, app.Malformed), "": msg.InvalidReason(l, app.Malformed),
		"+5": msg.InvalidReason(l, app.Malformed), "1000": msg.InvalidReason(l, app.Malformed),
	} {
		w := p.postInvites("/account/invites", inviteForm("30d", uses), cookie)
		if w.Code != http.StatusOK {
			t.Errorf("uses %q = %d, want 200", uses, w.Code)
			continue
		}
		doc := parse(t, w)
		wantInvitesForm(t, doc, app.Expiry30Days, uses, problem, "uses "+uses)
		if len(byAttr(doc, "input", "id", "invite-link")) != 0 {
			t.Errorf("uses %q made an invite", uses)
		}
	}
	if w := p.postInvites("/account/invites", inviteForm("2d", "1"), cookie); w.Code != http.StatusBadRequest {
		t.Errorf("an expiry of 2 days = %d, want 400", w.Code)
	}

	// Ten minutes on, a step-up first, which comes back to the page.
	clock.set(clock.now().Add(auth.StepUpWindow + time.Second))
	wantRedirect(t, p.postInvites("/account/invites", inviteForm("7d", "1"), cookie), "/account/confirm?next=%2Faccount%2Finvites",
		"a stale session")
	clock.set(clock.now().Add(-auth.StepUpWindow - time.Second))

	// A user, while admins alone make invites, sees no form, and may not.
	_, user := p.maker("ula", account.RoleUser)
	_, doc = p.page("/account/invites", http.StatusOK, user)
	if len(byAttr(doc, "form", "action", "/account/invites")) != 0 {
		t.Error("a user is offered the form while admins alone make invites")
	}
	if w := p.postInvites("/account/invites", inviteForm("7d", "1"), user); w.Code != http.StatusForbidden {
		t.Errorf("a user's invite while admins alone make them = %d, want 403", w.Code)
	}
	p.mode(account.SignupClosed, account.InvitesByEveryone)
	shownLink(t, p.madeInvite(t, inviteForm("1d", "2"), user))

	if w := p.do(request{target: "/account/invites"}); w.Code != http.StatusSeeOther {
		t.Errorf("GET /account/invites signed out = %d, want 303 to sign in", w.Code)
	}
	// A session that may only set its account up does that first.
	enrolling := p.signIn(p.account("ena", account.RoleAdmin), auth.MethodEnrolment, firefoxOnMac)
	wantRedirect(t, p.do(request{target: "/account/invites", cookies: []*http.Cookie{enrolling}}), "/enrol",
		"GET /account/invites by a session that may only enrol")
}

// TestInviteStepEnded: the form sent with no step of the invites page,
// as once its 30 minutes have run out, makes nothing, and is the page
// again, saying to start again, its form keeping what was posted, with a
// new step, whose form then makes the invite.
func TestInviteStepEnded(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	_, cookie := p.maker("ada", account.RoleAdmin)
	b := p.newBrowser(t, cookie)
	w := b.postInvite(newAddress(), inviteForm("30d", "3"))
	if w.Code != http.StatusOK {
		t.Fatalf("the form with no step = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	if got := alert(doc); got != msg.StartOverBody(l) {
		t.Errorf("the page says %q, want %q", got, msg.StartOverBody(l))
	}
	wantInvitesForm(t, doc, app.Expiry30Days, "3", "", "the form with no step")
	if n := p.count(`SELECT count(*) FROM invites`); n != 0 {
		t.Errorf("the form with no step made %d invites", n)
	}
	wantRedirect(t, b.postInvite(newAddress(), inviteForm("30d", "3")), "/account/invites", "the form sent again")
	shownLink(t, b.page("/account/invites", http.StatusOK))
}

// TestInviteRedeem: an invite's page, which anyone may open, asks for a
// username, and changes nothing, however often it is shown; it is sent
// as every page that holds a token is, and its theme form comes back to
// the home page. Its form makes an active account, even while sign-up is
// closed, and sends the browser to set it up; the maker's page counts it.
func TestInviteRedeem(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	_, cookie := p.maker("ada", account.RoleAdmin)
	tok := shownLink(t, p.madeInvite(t, inviteForm("7d", "2"), cookie))
	path := "/invite/" + tok.Reveal()
	for range 2 {
		w, doc := p.page(path, http.StatusOK)
		wantTokenPage(t, w, "GET the invite")
		if w.Header().Get("Cross-Origin-Embedder-Policy") != "require-corp" {
			t.Error("the invite's page is not isolated")
		}
		if h := text(one(t, all(doc, "h1"), "h1")); h != msg.InviteTitle(l) {
			t.Errorf("the invite's page is headed %q", h)
		}
		if intro := byAttr(doc, "p", "id", "invite-intro"); len(intro) != 1 || text(intro[0]) != msg.InviteIntro(l) {
			t.Error("the invite's page does not say what to do")
		}
		forms := slices.DeleteFunc(all(doc, "form"), func(f *html.Node) bool {
			action, _ := attr(f, "action")
			return action == "/_/theme"
		})
		form := one(t, forms, "the invite's forms")
		if _, ok := attr(form, "action"); ok {
			t.Error("the invite's form names an action, want none: it posts to the page itself")
		}
		if got := text(one(t, all(form, "button"), "the form's buttons")); got != msg.ContinueButton(l) {
			t.Errorf("the button says %q", got)
		}
		wantUsernameField(t, doc, "", "", "GET the invite")
		if next := themeNext(t, doc); next != "/" {
			t.Errorf("the theme form comes back to %q, want /", next)
		}
		if strings.Contains(w.Body.String(), tok.Reveal()) {
			t.Error("the invite's page holds its token")
		}
	}

	w := p.postFrom(newAddress(), path, signupFields("Bad_Name", ""))
	wantTokenPage(t, w, "a name refused")
	if w.Code != http.StatusOK {
		t.Errorf("a name refused = %d, want 200", w.Code)
	}
	wantUsernameField(t, parse(t, w), "Bad_Name", msg.UsernameHint(l), "a name refused")
	session := p.wantMade(t, p.postFrom(newAddress(), path, signupFields("  ivy\t", "")), "the invite's form")
	ivy, ok := p.find("ivy")
	if !ok || ivy.State != account.StateActive {
		t.Fatalf("the invited account is %+v (%t), want active", ivy, ok)
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND origin = 'invite' AND invite_id IS NOT NULL`, ivy.ID); n != 1 {
		t.Error("the invited account is not of origin invite, naming its invite")
	}
	if _, doc := p.page("/enrol", http.StatusOK, session); text(one(t, all(doc, "h1"), "h1")) != msg.EnrolTitle(l) {
		t.Error("the invited account's session is not sent to set up how it signs in")
	}
	_, doc := p.page("/account/invites", http.StatusOK, cookie)
	if got := listedInvites(t, doc); len(got) != 1 || !strings.Contains(got[0], msg.InviteMade(l, 1)) {
		t.Errorf("the maker's invites are %q, want one that made 1 account", got)
	}
	if strings.Contains(p.logs.String(), tok.Reveal()) {
		t.Errorf("the log holds the invite's token:\n%s", p.logs)
	}
}

// wantDeadInvite fails the test unless w is the page that says an invite
// does not work, 404, sent as a token's page is.
func wantDeadInvite(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	l := msg.English
	if w.Code != http.StatusNotFound {
		t.Fatalf("%s: %d, want 404", what, w.Code)
	}
	wantTokenPage(t, w, what)
	doc := parse(t, w)
	if h := text(one(t, all(doc, "h1"), "h1")); h != msg.DeadLinkTitle(l) || !strings.Contains(text(doc), msg.InviteDead(l)) {
		t.Errorf("%s: headed %q, and not saying %q", what, h, msg.InviteDead(l))
	}
}

// TestInviteDead: an invite that has run out of time, been withdrawn, been
// used up, or whose maker is turned off, and a token no invite has, are
// the page that says the invite does not work, for its page and its form,
// which makes nothing.
func TestInviteDead(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	ada, cookie := p.maker("ada", account.RoleAdmin)
	made := func(expires, uses string) auth.Token {
		return shownLink(t, p.madeInvite(t, inviteForm(expires, uses), cookie))
	}
	expiring, withdrawn, usedUp, adas := made("1d", "1"), made("7d", "1"), made("7d", "1"), made("30d", "1")
	sess, _, err := p.sessions.Load(t.Context(), mustToken(t, cookie.Value))
	if err != nil {
		t.Fatal(err)
	}
	var ids []account.PublicID
	if err := p.invites.List(t.Context(), &app.MakerSession{Session: sess}, func(i app.Invite) error {
		ids = append(ids, i.ID)
		return nil
	}); err != nil || len(ids) != 4 {
		t.Fatalf("ada's invites: %d, %v", len(ids), err)
	}
	// The newest first: the second made is the third listed.
	wantRedirect(t, p.postInvites("/account/invites/"+ids[2].String()+"/revoke", url.Values{}, cookie), "/account/invites",
		"the withdrawal")
	p.wantMade(t, p.postFrom(newAddress(), "/invite/"+usedUp.Reveal(), signupFields("una", "")), "the last use")
	clock.set(clock.now().Add(24 * time.Hour))
	if err := p.accounts.Disable(t.Context(), app.ByOperator{}, ada.Username); err != nil {
		t.Fatal(err)
	}
	for what, path := range map[string]string{
		"run out of time":         "/invite/" + expiring.Reveal(),
		"withdrawn":               "/invite/" + withdrawn.Reveal(),
		"used up":                 "/invite/" + usedUp.Reveal(),
		"its maker turned off":    "/invite/" + adas.Reveal(),
		"no invite's":             "/invite/" + aToken,
		"no token":                "/invite/short",
		"a token of a wrong form": "/invite/" + strings.Repeat("!", 43),
	} {
		wantDeadInvite(t, p.do(request{target: path}), "GET of an invite "+what)
		wantDeadInvite(t, p.postFrom(newAddress(), path, signupFields("newcomer", "")), "POST of an invite "+what)
	}
	if _, ok := p.find("newcomer"); ok {
		t.Error("a dead invite made an account")
	}
}

// TestInviteLastUseRace: two visitors who post an invite's form for its
// last use at once make one account: the other gets the page that says
// the invite does not work.
func TestInviteLastUseRace(t *testing.T) {
	t.Parallel()

	for range 5 {
		p := newPisati(t, options{})
		_, tok := p.operatorInvite(1)
		names := make(chan string, 2)
		names <- "amy"
		names <- "bea"
		codes := raceTwo(t, func() int {
			return p.postFrom(newAddress(), "/invite/"+tok.Reveal(), signupFields(<-names, "")).Code
		})
		if !slices.Equal(codes, []int{http.StatusSeeOther, http.StatusNotFound}) || p.count(`SELECT count(*) FROM users`) != 1 {
			t.Errorf("two sign-ups with the last use at once = %v, want one 303 and one 404, and one account", codes)
		}
	}
}

// TestInviteRevoke: the invites page withdraws its account's own invite,
// which then no longer works, nor offers to be withdrawn; another's, or
// an ID of no invite, is 404.
func TestInviteRevoke(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	_, cookie := p.maker("ada", account.RoleAdmin)
	_, other := p.maker("abe", account.RoleAdmin)
	tok := shownLink(t, p.madeInvite(t, inviteForm("7d", "1"), cookie))
	otherTok := shownLink(t, p.madeInvite(t, inviteForm("7d", "1"), other))
	sess, _, err := p.sessions.Load(t.Context(), mustToken(t, cookie.Value))
	if err != nil {
		t.Fatal(err)
	}
	var id account.PublicID
	if err := p.invites.List(t.Context(), &app.MakerSession{Session: sess}, func(i app.Invite) error {
		id = i.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if w := p.postInvites("/account/invites/"+id.String()+"/revoke", url.Values{}, other); w.Code != http.StatusNotFound {
		t.Errorf("abe withdraws ada's invite = %d, want 404", w.Code)
	}
	for _, bad := range []string{"nothing", strings.Repeat("a", 26)} {
		if w := p.postInvites("/account/invites/"+bad+"/revoke", url.Values{}, cookie); w.Code != http.StatusNotFound {
			t.Errorf("a withdrawal of %q = %d, want 404", bad, w.Code)
		}
	}
	wantRedirect(t, p.postInvites("/account/invites/"+id.String()+"/revoke", url.Values{}, cookie), "/account/invites",
		"the withdrawal")
	_, doc := p.page("/account/invites", http.StatusOK, cookie)
	if got := listedInvites(t, doc); !slices.Equal(got, []string{msg.InviteEnded(l) + " " + msg.InviteMade(l, 0)}) {
		t.Errorf("ada's invites are %q, want the one, ended, with no button", got)
	}
	wantDeadInvite(t, p.do(request{target: "/invite/" + tok.Reveal()}), "the withdrawn invite")
	p.page("/invite/"+otherTok.Reveal(), http.StatusOK)
}

// TestInviteURL: an invite's link is the site's address, /invite/, and the
// token.
func TestInviteURL(t *testing.T) {
	t.Parallel()

	tok := mustToken(t, aToken)
	if got := web.InviteURL(baseURL(t, "https://blog.example.org"), tok); got != "https://blog.example.org/invite/"+aToken {
		t.Errorf("InviteURL = %q", got)
	}
}

// FuzzParseUses: what the uses' field takes is 1 to 3 ASCII digits and
// nothing else, read as the number they spell; anything else is refused.
func FuzzParseUses(f *testing.F) {
	for _, s := range []string{"1", "100", "0", "007", "1000", "", "+5", "-1", " 1", "1e2", "١"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, ok := web.ParseUses(s)
		digits := len(s) >= 1 && len(s) <= 3 && strings.Trim(s, "0123456789") == ""
		if ok != digits {
			t.Fatalf("ParseUses(%q) = %d, %t; want taken only for 1 to 3 ASCII digits", s, n, ok)
		}
		if !ok {
			if n != 0 {
				t.Fatalf("ParseUses(%q) refused it, but gave %d", s, n)
			}
			return
		}
		if want, err := strconv.Atoi(s); err != nil || n != want || n < 0 || n > 999 {
			t.Fatalf("ParseUses(%q) = %d, want %d", s, n, want)
		}
	})
}

// TestInviteLimiter: the form that makes an invite passes a limiter of its
// own, of the new-account limiter's values: the sixth post in an hour from
// one address is 429, with a Retry-After, and makes nothing; another
// address is not held back, nor is the sign-up form, whose limiter is
// another.
func TestInviteLimiter(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	_, cookie := p.maker("ada", account.RoleAdmin)
	held := newAddress()
	b := p.newBrowser(t, cookie)
	for i := range 5 {
		b.page("/account/invites", http.StatusOK)
		if w := b.postInvite(held, inviteForm("7d", "1")); w.Code != http.StatusSeeOther {
			t.Fatalf("make %d = %d, want 303", i+1, w.Code)
		}
	}
	b.page("/account/invites", http.StatusOK)
	w := b.postInvite(held, inviteForm("7d", "1"))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("the sixth make in an hour = %d, Retry-After %q; want 429 and one", w.Code, w.Header().Get("Retry-After"))
	}
	if n := p.count(`SELECT count(*) FROM invites`); n != 5 {
		t.Errorf("%d invites made, want 5", n)
	}
	shownLink(t, p.madeInvite(t, inviteForm("7d", "1"), cookie))
	p.wantMade(t, p.postFrom(held, "/signup", signupFields("sam", "")), "a sign-up from the address held back")
}

// TestInvitesPageBounded: the invites page shows at most the newest 200
// of an account's invites, however many are kept: every one that still
// works, older though it is than all the others, then those that ended.
func TestInvitesPageBounded(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	ada, cookie := p.maker("ada", account.RoleAdmin)
	for range 2 {
		shownLink(t, p.madeInvite(t, inviteForm("30d", "1"), cookie))
	}
	for i := range app.InvitesShown + 30 {
		var b [16]byte
		b[0], b[1], b[2] = 0xee, byte(i>>8), byte(i)
		id, err := account.NewPublicID(b)
		if err != nil {
			t.Fatal(err)
		}
		p.exec(`INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, revoked_at, created_at)
			VALUES (?, ?, ?, 'user', 1, 4102444800000, 1, 1)`, id.String(), b[:], ada.ID)
	}
	_, doc := p.page("/account/invites", http.StatusOK, cookie)
	listed := listedInvites(t, doc)
	if len(listed) != app.InvitesShown {
		t.Errorf("the page lists %d invites of %d, want %d", len(listed), app.InvitesShown+32, app.InvitesShown)
	}
	for i := range 2 {
		if i >= len(listed) || !strings.HasSuffix(listed[i], "["+msg.WithdrawButton(msg.English)+"]") {
			t.Errorf("invite %d of the page is not one that still works: %q", i+1, listed[:min(len(listed), 3)])
		}
	}
	if n := len(slices.DeleteFunc(slices.Clone(listed), func(s string) bool {
		return strings.HasSuffix(s, "["+msg.WithdrawButton(msg.English)+"]")
	})); n != app.InvitesShown-2 {
		t.Errorf("the page lists %d ended invites, want %d", n, app.InvitesShown-2)
	}
}

// TestInviteDiesWithItsMakersRight: a user's invite stops working once
// admins alone may make invites, and an admin's once it is made a user,
// for the invite's page and its form alike, which answer as for an invite
// withdrawn, and its maker's page shows it as ended, with no Withdraw
// button; the operator's works through both; and the admin's stays dead,
// withdrawn for good, once it is an admin again.
func TestInviteDiesWithItsMakersRight(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	p.mode(account.SignupClosed, account.InvitesByEveryone)
	_, ula := p.maker("ula", account.RoleUser)
	ada, admin := p.maker("ada", account.RoleAdmin)
	ulas := shownLink(t, p.madeInvite(t, inviteForm("7d", "5"), ula))
	adas := shownLink(t, p.madeInvite(t, inviteForm("7d", "5"), admin))
	_, ops := p.operatorInvite(5)
	ulaBrowser, adaBrowser := p.newBrowser(t, ula), p.newBrowser(t, admin)
	dead := func(what string, tok auth.Token) {
		t.Helper()
		wantDeadInvite(t, p.do(request{target: "/invite/" + tok.Reveal()}), "GET of "+what)
		wantDeadInvite(t, p.postFrom(newAddress(), "/invite/"+tok.Reveal(), signupFields("newcomer", "")), "POST of "+what)
	}
	// working reports whether the one invite the page of b's session lists
	// shows as working, with its Withdraw button, or as ended, failing the
	// test unless it is one or the other. b keeps the new ID a session gets
	// once its account's role changes.
	working := func(b *browser) bool {
		t.Helper()
		listed := listedInvites(t, b.page("/account/invites", http.StatusOK))
		if len(listed) != 1 {
			t.Fatalf("the page lists %q, want one invite", listed)
		}
		works := strings.HasPrefix(listed[0], "Expires ") && strings.HasSuffix(listed[0], "["+msg.WithdrawButton(l)+"]")
		if !works && listed[0] != msg.InviteEnded(l)+" "+msg.InviteMade(l, 0) {
			t.Fatalf("the page lists %q, which is neither working nor ended", listed[0])
		}
		return works
	}
	if !working(ulaBrowser) || !working(adaBrowser) {
		t.Error("an invite whose maker may make invites shows as ended")
	}
	p.mode(account.SignupClosed, account.InvitesByAdmins)
	dead("a user's invite, once admins alone make invites", ulas)
	if working(ulaBrowser) {
		t.Error("a user's invite, once admins alone make invites, shows as working on its page")
	}
	p.page("/invite/"+adas.Reveal(), http.StatusOK)
	p.page("/invite/"+ops.Reveal(), http.StatusOK)
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, ada.Username, account.RoleUser); err != nil {
		t.Fatal(err)
	}
	dead("an admin's invite, once it is a user", adas)
	if working(adaBrowser) {
		t.Error("an admin's invite, once it is a user, shows as working on its page")
	}
	p.page("/invite/"+ops.Reveal(), http.StatusOK)
	p.wantMade(t, p.postFrom(newAddress(), "/invite/"+ops.Reveal(), signupFields("by-op", "")), "the operator's invite")
	if _, ok := p.find("newcomer"); ok {
		t.Error("a dead invite made an account")
	}
	// Its maker may again: it was withdrawn for good, and stays dead.
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, ada.Username, account.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	dead("an admin's invite, once it is an admin again", adas)
	if working(adaBrowser) {
		t.Error("an admin's invite, once it is an admin again, shows as working on its page")
	}
}

// TestAccountLinksToInvites: the account page links to the invites page,
// by its name, for an account that may make invites, and not for one
// that may not.
func TestAccountLinksToInvites(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	for _, c := range []struct {
		name string
		role account.Role
		want bool
	}{{"ada", account.RoleAdmin, true}, {"ula", account.RoleUser, false}} {
		_, cookie := p.maker(c.name, c.role)
		_, doc := p.page("/account", http.StatusOK, cookie)
		links := byAttr(doc, "a", "href", "/account/invites")
		if c.want != (len(links) == 1) || (c.want && text(links[0]) != msg.InvitesTitle(l)) {
			t.Errorf("the account page of %s, %s: %d links to /account/invites, want one saying %q: %t", c.name, c.role,
				len(links), msg.InvitesTitle(l), c.want)
		}
	}
	p.mode(account.SignupClosed, account.InvitesByEveryone)
	_, cookie := p.maker("una", account.RoleUser)
	if _, doc := p.page("/account", http.StatusOK, cookie); len(byAttr(doc, "a", "href", "/account/invites")) != 1 {
		t.Error("the account page of a user, while everyone makes invites, has no link to the invites page")
	}
}

// TestInvitesFull: an account with as many invites that still work as it
// may have gets the page again, which says so, its form as it was posted.
func TestInvitesFull(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{})
	_, cookie := p.maker("ada", account.RoleAdmin)
	for range app.InvitesPerAccount {
		p.madeInvite(t, inviteForm("7d", "1"), cookie)
	}
	b := p.newBrowser(t, cookie)
	b.page("/account/invites", http.StatusOK)
	w := b.postInvite(newAddress(), inviteForm("30d", "3"))
	doc := parse(t, w)
	if got := alert(doc); w.Code != http.StatusOK || got != msg.InvitesFull(l, app.InvitesPerAccount) {
		t.Fatalf("one invite too many = %d, saying %q; want 200 and %q", w.Code, got, msg.InvitesFull(l, app.InvitesPerAccount))
	}
	wantInvitesForm(t, doc, app.Expiry30Days, "3", "", "one invite too many")
	if n := p.count(`SELECT count(*) FROM invites`); n != app.InvitesPerAccount {
		t.Errorf("%d invites, want %d", n, app.InvitesPerAccount)
	}
}
