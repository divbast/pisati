// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// mode sets the site's sign-up mode to m, and who may make invites to by,
// failing the test on an error.
func (p *pisati) mode(m account.SignupMode, by account.InviteMakers) {
	p.t.Helper()
	if err := p.settings.Set(p.t.Context(), account.Settings{Signup: m, Invites: by}); err != nil {
		p.t.Fatalf("Set: %v", err)
	}
}

// signupFields is the sign-up form: the username, and the note when it is
// not "".
func signupFields(name, note string) url.Values {
	v := url.Values{"username": {name}}
	if note != "" {
		v.Set("note", note)
	}
	return v
}

// addresses counts the client addresses from, so that each test's form
// posts come from an address of their own: the new-account limiter takes
// five an hour from each.
var addresses atomic.Int64

// newAddress returns a client address no request has come from yet.
func newAddress() string {
	n := addresses.Add(1)
	return fmt.Sprintf("198.51.%d.%d:4321", n/250, n%250+1)
}

// postFrom posts form to target, as a browser at the address remote does,
// with cookies.
func (p *pisati) postFrom(remote, target string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{method: http.MethodPost, target: target, body: form.Encode(), cookies: cookies, remote: remote})
}

// find returns the account name, and whether there is one.
func (p *pisati) find(name string) (account.Account, bool) {
	p.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		p.t.Fatal(err)
	}
	a, ok, err := p.accounts.Find(p.t.Context(), u)
	if err != nil {
		p.t.Fatalf("Find(%s): %v", name, err)
	}
	return a, ok
}

// wantMade fails the test unless w sends the browser, with a new session
// cookie, to set up how the account signs in, and returns that cookie, as
// the browser sends it back.
func (p *pisati) wantMade(t *testing.T, w *httptest.ResponseRecorder, what string) *http.Cookie {
	t.Helper()
	wantRedirect(t, w, "/enrol", what)
	c, ok := setCookie(t, w, p.sessions.CookieName())
	if !ok || c.Value == "" || c.MaxAge <= 0 {
		t.Fatalf("%s set the session cookie %+v, want a new session's", what, c)
	}
	return requestCookie(c.Name, c.Value)
}

// wantUsernameField fails the test unless doc's username field holds
// name, and, when problem is not "", says problem beside it, as an
// alert, the field marked aria-invalid and described by it; and unless
// the username's hint describes it, but when the problem is the hint
// itself, which is then shown once.
func wantUsernameField(t *testing.T, doc *html.Node, name, problem, what string) {
	t.Helper()
	l := msg.English
	user := one(t, byAttr(doc, "input", "name", "username"), "the username's field")
	for key, want := range map[string]string{
		"id": "username", "type": "text", "autocomplete": "username", "autocapitalize": "none", "spellcheck": "false",
	} {
		if got, _ := attr(user, key); got != want {
			t.Errorf("%s: the username's field has %s %q, want %q", what, key, got, want)
		}
	}
	if v, _ := attr(user, "value"); v != name {
		t.Errorf("%s: the username's field holds %q, want %q", what, v, name)
	}
	wantFieldProblem(t, doc, user, "username-error", problem, what)
	hints := byAttr(doc, "p", "id", "username-hint")
	described, _ := attr(user, "aria-describedby")
	if problem == msg.UsernameHint(l) {
		if len(hints) != 0 {
			t.Errorf("%s: the hint is shown beside the error that says the same", what)
		}
	} else if len(hints) != 1 || text(hints[0]) != msg.UsernameHint(l) ||
		!slices.Contains(strings.Fields(described), "username-hint") {
		t.Errorf("%s: the username's field is not described by its hint", what)
	}
}

// wantFieldProblem fails the test unless field is marked as problem says:
// for "", not aria-invalid, and with no error of id errorID; else with
// that error, an alert saying problem, which describes the field, marked
// aria-invalid.
func wantFieldProblem(t *testing.T, doc, field *html.Node, errorID, problem, what string) {
	t.Helper()
	invalid, _ := attr(field, "aria-invalid")
	described, _ := attr(field, "aria-describedby")
	shown := byAttr(doc, "p", "id", errorID)
	if problem == "" {
		if invalid != "" || len(shown) != 0 || slices.Contains(strings.Fields(described), errorID) {
			t.Errorf("%s: a field is marked at fault: aria-invalid %q, described by %q, %d of %s shown", what, invalid,
				described, len(shown), errorID)
		}
		return
	}
	e := one(t, shown, what+": the error "+errorID)
	if role, _ := attr(e, "role"); text(e) != problem || role != "alert" {
		t.Errorf("%s: the error %s says %q, role %q; want %q, an alert", what, errorID, text(e), role, problem)
	}
	if invalid != "true" || !slices.Contains(strings.Fields(described), errorID) {
		t.Errorf("%s: the field is aria-invalid %q, described by %q; want true, by %s", what, invalid, described, errorID)
	}
}

// wantNoteField fails the test unless doc's note field holds note, as
// typed, takes up to 500 characters and is required, and, when problem is
// not "", says problem beside it, as wantFieldProblem says; and unless the
// note's hint describes it, but when the problem is the hint itself.
func wantNoteField(t *testing.T, doc *html.Node, note, problem, what string) {
	t.Helper()
	l := msg.English
	field := one(t, byAttr(doc, "textarea", "name", "note"), what+": the note's field")
	for key, want := range map[string]string{"id": "note", "maxlength": "500"} {
		if got, _ := attr(field, key); got != want {
			t.Errorf("%s: the note's field has %s %q, want %q", what, key, got, want)
		}
	}
	if _, ok := attr(field, "required"); !ok {
		t.Errorf("%s: the note's field is not required", what)
	}
	if got := textOf(field); got != note {
		t.Errorf("%s: the note's field holds %q, want %q", what, got, note)
	}
	label := one(t, byAttr(doc, "label", "for", "note"), what+": the note's label")
	if text(label) != msg.NoteLabel(l) {
		t.Errorf("%s: the note's label says %q, want %q", what, text(label), msg.NoteLabel(l))
	}
	wantFieldProblem(t, doc, field, "note-error", problem, what)
	hints := byAttr(doc, "p", "id", "note-hint")
	described, _ := attr(field, "aria-describedby")
	if problem == msg.NoteHint(l) {
		if len(hints) != 0 {
			t.Errorf("%s: the note's hint is shown beside the error that says the same", what)
		}
	} else if len(hints) != 1 || text(hints[0]) != msg.NoteHint(l) || !slices.Contains(strings.Fields(described), "note-hint") {
		t.Errorf("%s: the note's field is not described by its hint", what)
	}
}

// textOf returns the text n holds, exactly, as a textarea's content.
func textOf(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

// wantSignupPage fails the test unless w is the sign-up page with its form:
// headed SignupTitle, intro under it, or none for "", a form posting to
// /signup, with the button button; and returns it parsed.
func wantSignupPage(t *testing.T, w *httptest.ResponseRecorder, intro, button, what string) *html.Node {
	t.Helper()
	l := msg.English
	doc := parse(t, w)
	if h := text(one(t, all(doc, "h1"), what+": h1")); h != msg.SignupTitle(l) {
		t.Errorf("%s: the heading is %q, want %q", what, h, msg.SignupTitle(l))
	}
	intros := byAttr(doc, "p", "id", "signup-intro")
	if (intro == "") != (len(intros) == 0) || (intro != "" && text(intros[0]) != intro) {
		t.Errorf("%s: the intro is %d paragraphs, want %q", what, len(intros), intro)
	}
	form := one(t, byAttr(doc, "form", "action", "/signup"), what+": the sign-up form")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("%s: the form's method is %q, want post", what, m)
	}
	if got := text(one(t, all(form, "button"), what+": the form's buttons")); got != button {
		t.Errorf("%s: the button says %q, want %q", what, got, button)
	}
	if alerts := byAttr(doc, "p", "role", "alert"); len(alerts) > 2 {
		t.Errorf("%s: %d alerts, want one a field at most", what, len(alerts))
	}
	return doc
}

// TestSignupClosed: with sign-up closed, the default, the sign-up page says
// so and offers no form; its form, posted all the same, is refused with
// the same words, 403, and makes nothing. No cache keeps either.
func TestSignupClosed(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	w, doc := p.page("/signup", http.StatusOK)
	wantCache(t, w, noStore, "GET /signup")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("GET /signup: Cross-Origin-Embedder-Policy %q, want require-corp", got)
	}
	if h := text(one(t, all(doc, "h1"), "h1")); h != msg.SignupTitle(l) || !strings.Contains(text(doc), msg.SignupClosed(l)) {
		t.Errorf("the closed sign-up page is headed %q, and does not say %q", h, msg.SignupClosed(l))
	}
	if forms := byAttr(doc, "form", "action", "/signup"); len(forms) != 0 {
		t.Error("the closed sign-up page offers its form")
	}
	w = p.postFrom(newAddress(), "/signup", signupFields("sam", "a note"))
	if w.Code != http.StatusForbidden || !strings.Contains(text(parse(t, w)), msg.SignupClosed(l)) {
		t.Errorf("POST /signup while closed = %d, want 403 saying %q", w.Code, msg.SignupClosed(l))
	}
	wantCache(t, w, noStore, "POST /signup while closed")
	if _, ok := setCookie(t, w, p.sessions.CookieName()); ok {
		t.Error("a closed sign-up set a session cookie")
	}
	if _, ok := p.find("sam"); ok {
		t.Error("a closed sign-up made an account")
	}
}

// TestSignupOpen: with sign-up open, the page's form takes a username, its
// space around it trimmed, and makes an active account at once, sending
// the browser, with a new session in place of its own, to set up how the
// account signs in. A name taken, or kept by a deleted account, is the
// form again, saying so beside the field, the name as typed; so is a name
// of the wrong form, by the username's rules, and a reserved one.
func TestSignupOpen(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	w, _ := p.page("/signup", http.StatusOK)
	doc := wantSignupPage(t, w, "", msg.ContinueButton(l), "GET /signup")
	wantUsernameField(t, doc, "", "", "GET /signup")
	if n := len(all(doc, "textarea")); n != 0 {
		t.Error("an open sign-up asks for a note")
	}
	wantCache(t, w, noStore, "GET /signup")

	before := p.signIn(p.account("other", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	session := p.wantMade(t, p.postFrom(newAddress(), "/signup", signupFields("  sam\t", "a note"), before), "POST /signup")
	if p.loads(before.Value) {
		t.Error("the browser's own session is still live after the sign-up")
	}
	sam, ok := p.find("sam")
	if !ok || sam.State != account.StateActive || sam.Role != account.RoleUser {
		t.Fatalf("the account is %+v (%t), want the active user sam", sam, ok)
	}
	if n := p.count(`SELECT count(*) FROM users WHERE username = 'sam' AND origin = 'signup' AND application_note IS NULL`); n != 1 {
		t.Error("the account is not of origin signup, with no note")
	}
	if _, doc := p.page("/enrol", http.StatusOK, session); text(one(t, all(doc, "h1"), "h1")) != msg.EnrolTitle(l) {
		t.Error("the new account's session is not sent to set up how it signs in")
	}

	p.exec(`INSERT INTO username_tombstones (username) VALUES ('gone')`)
	for _, c := range []struct{ name, problem string }{
		{"sam", msg.InvalidReason(l, app.Taken)},
		{"Other", msg.InvalidReason(l, app.Taken)},
		{"gone", msg.InvalidReason(l, app.Taken)},
		{"Bad_Name", msg.UsernameHint(l)},
		{"admin", msg.UsernameReserved(l)},
	} {
		w := p.postFrom(newAddress(), "/signup", signupFields(c.name, ""))
		if w.Code != http.StatusOK {
			t.Errorf("POST /signup as %s = %d, want 200", c.name, w.Code)
		}
		wantCache(t, w, noStore, "POST /signup as "+c.name)
		doc := wantSignupPage(t, w, "", msg.ContinueButton(l), "POST /signup as "+c.name)
		wantUsernameField(t, doc, c.name, c.problem, "POST /signup as "+c.name)
	}
	if n := p.count(`SELECT count(*) FROM users`); n != 2 {
		t.Errorf("%d accounts, want other and sam", n)
	}
}

// TestSignupApproval: with sign-up by approval, the page asks for a note
// as well, of up to 500 characters, and says why; a note left out, or too
// long, is the form again, saying so beside the note's field, with what
// was typed; a name and a note both wrong are both said. The right form
// makes a pending account, holding its note; it sets up how it signs in,
// and its finish is the page that says the application waits, with no
// session. It is then the operator's to approve or decline.
func TestSignupApproval(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	p.mode(account.SignupApproval, account.InvitesByAdmins)
	w, _ := p.page("/signup", http.StatusOK)
	doc := wantSignupPage(t, w, msg.SignupApprovalIntro(l), msg.ApplyButton(l), "GET /signup")
	wantUsernameField(t, doc, "", "", "GET /signup")
	wantNoteField(t, doc, "", "", "GET /signup")

	long := strings.Repeat("é", 501)
	for _, c := range []struct{ name, note, nameProblem, noteProblem string }{
		{"pat", "", "", msg.InvalidReason(l, app.Required)},
		{"pat", " \t\t ", "", msg.InvalidReason(l, app.Required)},
		{"pat", long, "", msg.NoteHint(l)},
		{"Bad_Name", "", msg.UsernameHint(l), msg.InvalidReason(l, app.Required)},
	} {
		what := fmt.Sprintf("POST /signup as %q with a note of %d characters", c.name, len([]rune(c.note)))
		w := p.postFrom(newAddress(), "/signup", signupFields(c.name, c.note))
		if w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", what, w.Code)
		}
		doc := wantSignupPage(t, w, msg.SignupApprovalIntro(l), msg.ApplyButton(l), what)
		wantUsernameField(t, doc, c.name, c.nameProblem, what)
		wantNoteField(t, doc, c.note, c.noteProblem, what)
	}
	if n := p.count(`SELECT count(*) FROM users`); n != 0 {
		t.Fatalf("%d accounts after refused applications", n)
	}

	// Sent as a browser sends a textarea's line break, and kept with it as
	// LF.
	note := "I write about birds.\nMostly gulls."
	b := p.newBrowser(t, nil)
	p.wantMade(t, b.keep(p.postFrom(newAddress(), "/signup", signupFields("pat", "  "+strings.ReplaceAll(note, "\n", "\r\n")+
		"\r\n"))), "the application")
	pat, ok := p.find("pat")
	if !ok || pat.State != account.StatePending {
		t.Fatalf("the applicant's account is %+v (%t), want pending", pat, ok)
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND application_note = ?`, pat.ID, note); n != 1 {
		t.Error("the applicant's account does not hold its note, trimmed, its line break as LF")
	}
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	enrolTOTP(t, b)
	w = b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}})
	page := parse(t, w)
	if w.Code != http.StatusOK || text(one(t, all(page, "h1"), "h1")) != msg.WaitingTitle(l) ||
		!strings.Contains(text(page), msg.WaitingBody(l)) {
		t.Fatalf("the applicant's finish = %d, heading %q; want the waiting page", w.Code, text(one(t, all(page, "h1"), "h1")))
	}
	if _, kept := b.cookies[p.sessions.CookieName()]; kept {
		t.Error("the applicant's session cookie was kept")
	}
	var listed []string
	if err := p.signups.List(t.Context(), func(a app.Application) error {
		listed = append(listed, a.Username.String()+": "+a.Note.String())
		return nil
	}); err != nil || !slices.Equal(listed, []string{"pat: " + note}) {
		t.Errorf("the applications are %q, %v; want pat's", listed, err)
	}
	if err := p.signups.Approve(t.Context(), app.ByOperator{}, pat.Username); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if a, _ := p.find("pat"); a.State != account.StateActive {
		t.Errorf("the approved account is %s, want active", a.State)
	}
}

// TestSignupUsernameRace: two visitors who post the sign-up form as alice
// at once make one account: the other gets the form again, saying the
// name is taken.
func TestSignupUsernameRace(t *testing.T) {
	t.Parallel()

	for range 5 {
		p := newPisati(t, options{})
		p.mode(account.SignupOpen, account.InvitesByAdmins)
		codes := raceTwo(t, func() int {
			return p.postFrom(newAddress(), "/signup", signupFields("alice", "")).Code
		})
		if !slices.Equal(codes, []int{http.StatusOK, http.StatusSeeOther}) || p.count(`SELECT count(*) FROM users`) != 1 {
			t.Errorf("two sign-ups as alice at once = %v, want one 303 and one 200, and one account", codes)
		}
	}
}

// raceTwo runs post twice at once, and returns the two statuses, sorted.
func raceTwo(t *testing.T, post func() int) []int {
	t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range 2 {
		wg.Go(func() {
			<-start
			codes[i] = post()
		})
	}
	close(start)
	wg.Wait()
	slices.Sort(codes)
	return codes
}

// TestNewAccountLimiter: the sign-up and invite forms share the
// new-account limiter, which takes five posts an hour from one address,
// an answer that the name is taken among them: the sixth is 429, with a
// Retry-After, and makes nothing; another address is not held back, and
// nor is a GET.
func TestNewAccountLimiter(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	p.account("taken", account.RoleUser)
	_, tok := p.operatorInvite(1)
	held := newAddress()
	for i := range 5 {
		if w := p.postFrom(held, "/signup", signupFields("taken", "")); w.Code != http.StatusOK {
			t.Fatalf("POST %d as a taken name = %d, want 200", i+1, w.Code)
		}
	}
	for target, w := range map[string]*httptest.ResponseRecorder{
		"/signup":           p.postFrom(held, "/signup", signupFields("fresh", "")),
		"the invite's form": p.postFrom(held, "/invite/"+tok.Reveal(), signupFields("fresh", "")),
	} {
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
			t.Errorf("the sixth POST, to %s = %d, Retry-After %q; want 429 and one", target, w.Code,
				w.Header().Get("Retry-After"))
		}
	}
	if _, ok := p.find("fresh"); ok {
		t.Error("a post held back made an account")
	}
	if w := p.do(request{target: "/signup", remote: held}); w.Code != http.StatusOK {
		t.Errorf("GET /signup from the address held back = %d, want 200", w.Code)
	}
	p.wantMade(t, p.postFrom(newAddress(), "/signup", signupFields("fresh", "")), "a sign-up from another address")
}

// TestSignInSignUpLink: the sign-in page offers the sign-up page while
// anyone may sign up or apply, and not while sign-up is closed; a change
// of the mode shows at once.
func TestSignInSignUpLink(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	for _, c := range []struct {
		mode account.SignupMode
		want bool
	}{{account.SignupClosed, false}, {account.SignupApproval, true}, {account.SignupOpen, true}, {account.SignupClosed, false}} {
		p.mode(c.mode, account.InvitesByAdmins)
		_, doc := p.page("/login", http.StatusOK)
		links := byAttr(doc, "a", "href", "/signup")
		if c.want != (len(links) == 1) || (c.want && text(links[0]) != msg.SignUpLink(l)) {
			t.Errorf("sign-up %s: %d links to /signup, want one saying %q: %t", c.mode, len(links), msg.SignUpLink(l), c.want)
		}
	}
	// The page answering a wrong password offers it too.
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	w := p.post("/login", fields("nobody", "a wrong password", ""))
	if links := byAttr(parse(t, w), "a", "href", "/signup"); len(links) != 1 {
		t.Errorf("the sign-in page after a wrong password has %d links to /signup, want 1", len(links))
	}
}

// TestSignupNoteLineBreaks: a line break in the note, which a browser
// sends as CR LF, counts as one character, as the field's maxlength and
// the hint count it: 499 characters and one line break are taken, and
// stored with the line break as LF; 500 and one are refused.
func TestSignupNoteLineBreaks(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	p.mode(account.SignupApproval, account.InvitesByAdmins)
	taken := strings.Repeat("a", 250) + "\r\n" + strings.Repeat("b", 249)
	p.wantMade(t, p.postFrom(newAddress(), "/signup", signupFields("pat", taken)), "499 characters and a line break")
	if n := p.count(`SELECT count(*) FROM users WHERE username = 'pat' AND application_note = ?`,
		strings.Repeat("a", 250)+"\n"+strings.Repeat("b", 249)); n != 1 {
		t.Error("the note is not stored with its line break as LF")
	}
	refused := strings.Repeat("a", 250) + "\r\n" + strings.Repeat("b", 250)
	w := p.postFrom(newAddress(), "/signup", signupFields("quinn", refused))
	if w.Code != http.StatusOK {
		t.Fatalf("500 characters and a line break = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	field := one(t, byAttr(doc, "textarea", "name", "note"), "the note's field")
	wantFieldProblem(t, doc, field, "note-error", msg.NoteHint(l), "500 characters and a line break")
	if _, ok := p.find("quinn"); ok {
		t.Error("a note of 501 characters made an account")
	}
}
