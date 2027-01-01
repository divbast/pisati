// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// aLockedBlog makes uma's password blog, titled Uma's private notes and
// described, with a published post and a tag, and returns uma.
func aLockedBlog(p *pisati) blogWriter {
	p.t.Helper()
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's private notes", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor(uma)
		f.Description = "Notes only for friends"
	})
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "A secret hello", Text: "About #rain."})
	return uma
}

// passwordFieldName is the name of the unlock form's password field.
const passwordFieldName = "password"

// unlockPost posts the unlock form of the blog named name, with the
// password typed and the next page, as the browser does.
func (p *pisati) unlockPost(name, typed, next string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	form := url.Values{"blog": {name}}
	form.Set(passwordFieldName, typed)
	if next != "" {
		form.Set("next", next)
	}
	return p.post("/_/unlock", form, cookies...)
}

// unlockFormOf returns the unlock form of doc, the one that posts to
// /_/unlock, beside the theme form every page has.
func unlockFormOf(t *testing.T, doc *html.Node) *html.Node {
	t.Helper()
	var found []*html.Node
	for _, f := range all(doc, "form") {
		if a, _ := attr(f, "action"); a == "/_/unlock" {
			found = append(found, f)
		}
	}
	return one(t, found, "the unlock forms")
}

// formField returns the input of the unlock form of doc named name,
// failing the test when there is not exactly one.
func formField(t *testing.T, doc *html.Node, name string) *html.Node {
	t.Helper()
	var found []*html.Node
	for _, in := range all(unlockFormOf(t, doc), "input") {
		if n, _ := attr(in, "name"); n == name {
			found = append(found, in)
		}
	}
	return one(t, found, "the input "+name)
}

func TestUnlockFormShowsOnlyTheBlogsName(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	l := msg.English
	w, doc := p.page("/uma/unlock", http.StatusOK)
	if got := h1s(doc); len(got) != 1 || got[0] != msg.UnlockTitle(l, "uma") {
		t.Errorf("the headings are %q, want just %q", got, msg.UnlockTitle(l, "uma"))
	}
	body := w.Body.String()
	for _, secret := range []string{"Uma's private notes", "Notes only for friends", "A secret hello", "rain"} {
		if strings.Contains(body, secret) {
			t.Errorf("the unlock form shows %q of the blog", secret)
		}
	}
	if !strings.Contains(text(doc), msg.UnlockBody(l)) {
		t.Errorf("the form does not say %q", msg.UnlockBody(l))
	}
	for _, link := range all(doc, "link") {
		if href, _ := attr(link, "href"); strings.Contains(href, "blog-css") {
			t.Errorf("the form links the blog's stylesheet %s", href)
		}
	}
	if len(classed(doc, "blog-frame")) != 0 || len(classed(doc, "blog-menu")) != 0 {
		t.Error("the form is drawn inside a blog's frame or shows its menu")
	}
	form := unlockFormOf(t, doc)
	if m, _ := attr(form, "method"); !strings.EqualFold(m, "post") {
		t.Errorf("the form's method is %q, want post", m)
	}
	if a, _ := attr(form, "action"); a != "/_/unlock" {
		t.Errorf("the form's action is %q, want /_/unlock", a)
	}
	if v, _ := attr(formField(t, doc, "blog"), "value"); v != uma.blog.Name.String() {
		t.Errorf("the blog field holds %q, want uma", v)
	}
	pw := formField(t, doc, "password")
	if ty, _ := attr(pw, "type"); ty != "password" {
		t.Errorf("the password field's type is %q", ty)
	}
	if ac, _ := attr(pw, "autocomplete"); ac != "current-password" {
		t.Errorf("the password field's autocomplete is %q, want current-password", ac)
	}
	if v, ok := attr(pw, "value"); ok {
		t.Errorf("the password field is filled with %q", v)
	}
	if got := strings.TrimSpace(text(one(t, all(form, "button"), "buttons"))); got != msg.UnlockButton(l) {
		t.Errorf("the button says %q, want %q", got, msg.UnlockButton(l))
	}
	if !strings.Contains(text(doc), msg.UnlockPasswordLabel(l)) {
		t.Errorf("the form has no label %q", msg.UnlockPasswordLabel(l))
	}
}

func TestUnlockFormCarriesOnlyANextInsideTheBlog(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	aLockedBlog(p)
	for next, want := range map[string]string{
		"/uma/hello?x=1": "/uma/hello?x=1",
		"/uma/":          "/uma/",
		"//evil.example": "",
		"/other-blog/":   "",
		"/account":       "",
		"https://x.test": "",
		// A feed is for a feed reader, which never comes through the form.
		"/uma/feed/atom":          "",
		"/uma/tag/rain/feed/atom": "",
	} {
		_, doc := p.page("/uma/unlock?next="+url.QueryEscape(next), http.StatusOK)
		var got string
		for _, in := range all(unlockFormOf(t, doc), "input") {
			if n, _ := attr(in, "name"); n == "next" {
				got, _ = attr(in, "value")
			}
		}
		if got != want {
			t.Errorf("next %q: the form carries %q, want %q", next, got, want)
		}
	}
}

func TestRightPasswordSetsTheCookieAndGoesBack(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := aLockedBlog(p)
	w := p.unlockPost("uma", phraseFor(uma), "/uma/hello?x=1")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST /_/unlock = %d, want 303; body:\n%s", w.Code, w.Body)
	}
	if got := w.Header().Get("Location"); got != "/uma/hello?x=1" {
		t.Errorf("Location %q, want /uma/hello?x=1", got)
	}
	wantCache(t, w, noStore, "the right password's answer")
	c, ok := setCookie(t, w, "__Host-pisati-unlock-uma")
	if !ok {
		t.Fatalf("no unlock cookie; Set-Cookie: %q", w.Header().Values("Set-Cookie"))
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("the cookie is %+v, want HttpOnly, Secure, SameSite=Lax, Path=/ and no Domain", c)
	}
	if want := start.Add(app.UnlockLifetime); !c.Expires.Equal(want) {
		t.Errorf("the cookie expires at %v, want %v", c.Expires, want)
	}
	// Expires alone says when the cookie ends, so that no second figure
	// can drift from the unlock's own.
	if c.MaxAge != 0 {
		t.Errorf("the cookie's Max-Age is %d, want none", c.MaxAge)
	}
	if len(c.Value) != 43 {
		t.Errorf("the cookie's value has %d characters, want a 43-character token", len(c.Value))
	}
}

func TestRightPasswordOverPlainHTTPOnLocalhost(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{base: "http://localhost:8080"})
	uma := aLockedBlog(p)
	w := p.unlockPost("uma", phraseFor(uma), "/uma/")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST /_/unlock = %d, want 303", w.Code)
	}
	if _, ok := setCookie(t, w, "__Host-pisati-unlock-uma"); ok {
		t.Error("the cookie has the __Host- prefix over plain http")
	}
	c, ok := setCookie(t, w, "pisati-unlock-uma")
	if !ok {
		t.Fatalf("no pisati-unlock-uma cookie; Set-Cookie: %q", w.Header().Values("Set-Cookie"))
	}
	if c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("the cookie is %+v, want HttpOnly, not Secure, SameSite=Lax, Path=/", c)
	}
}

func TestUnlockedReaderReadsEveryAddress(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	w := p.unlockPost("uma", phraseFor(uma), "/uma/")
	c, ok := setCookie(t, w, "__Host-pisati-unlock-uma")
	if !ok {
		t.Fatal("no unlock cookie")
	}
	sent := requestCookie(c.Name, c.Value)
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive"} {
		got, _ := p.page(target, http.StatusOK, sent)
		wantCache(t, got, noStore, target)
	}
	// An unlocked reader is sent from the form to the blog's home.
	wantMovedTo(t, p, "/uma/unlock", http.StatusSeeOther, "/uma/", sent)
	// A blog the browser holds no unlock of stays locked.
	p.writer("bob", account.RoleUser)
	wantMovedTo(t, p, "/uma/hello", http.StatusSeeOther, "/uma/unlock?next=%2Fuma%2Fhello")
}

func TestUnlockFormSendsAReadableBlogHome(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	// Its writer reads it already.
	wantMovedTo(t, p, "/uma/unlock", http.StatusSeeOther, "/uma/", uma.cookie)
	// A public blog is not a password blog: the 404 page.
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", nil)
	wantNotFoundPage(t, p, "/bob/unlock")
}

func TestWrongPasswordHasOneAnswer(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	l := msg.English
	var first *httptest.ResponseRecorder
	for _, typed := range []string{"not the password at all", "short", "", phraseFor(uma) + " but longer"} {
		w := p.unlockPost("uma", typed, "/uma/hello")
		if w.Code != http.StatusOK {
			t.Fatalf("a wrong password %q = %d, want 200 as the sign-in answers one", typed, w.Code)
		}
		if _, ok := setCookie(t, w, "__Host-pisati-unlock-uma"); ok {
			t.Errorf("a wrong password %q sets the unlock cookie", typed)
		}
		wantCache(t, w, noStore, "a wrong password")
		doc := parse(t, w)
		alert := one(t, classedByID(doc, "unlock-error"), "the error")
		if got := strings.TrimSpace(text(alert)); got != msg.UnlockWrong(l) {
			t.Errorf("the error says %q, want %q", got, msg.UnlockWrong(l))
		}
		if role, _ := attr(alert, "role"); role != "alert" {
			t.Errorf("the error's role is %q, want alert", role)
		}
		pw := formField(t, doc, "password")
		if v, _ := attr(pw, "aria-invalid"); v != "true" {
			t.Errorf("the password field's aria-invalid is %q, want true", v)
		}
		if v, _ := attr(pw, "aria-describedby"); v != "unlock-error" {
			t.Errorf("the password field's aria-describedby is %q, want unlock-error", v)
		}
		if v, ok := attr(pw, "value"); ok {
			t.Errorf("the password field is filled with %q", v)
		}
		if typed != "" && strings.Contains(w.Body.String(), typed) {
			t.Errorf("the page shows the typed text %q", typed)
		}
		if n, _ := attr(formField(t, doc, "next"), "value"); n != "/uma/hello" {
			t.Errorf("the form carries next %q, want /uma/hello", n)
		}
		if first == nil {
			first = w
			continue
		}
		sameAnswer(t, "a wrong password "+typed, w, first)
	}
}

// classedByID returns the element of doc with the id.
func classedByID(doc *html.Node, id string) []*html.Node {
	var out []*html.Node
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode {
			if v, ok := attr(n, "id"); ok && v == id {
				out = append(out, n)
			}
		}
	}
	return out
}

func TestTooManyTriesIs429(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := aLockedBlog(p)
	// Twenty failures are free; the per-IP limiter refills between them.
	for i := range 21 {
		if i > 0 {
			clock.set(clock.now().Add(11 * time.Second))
		}
		if w := p.unlockPost("uma", "a wrong password "+strconv.Itoa(i), "/uma/"); w.Code != http.StatusOK {
			t.Fatalf("try %d = %d, want 200", i, w.Code)
		}
	}
	// The 21st failure holds the blog's next guess back for a second.
	w := p.unlockPost("uma", phraseFor(uma), "/uma/")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("a try held back = %d, want 429; body:\n%s", w.Code, w.Body)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After %q, want 1", got)
	}
	if _, ok := setCookie(t, w, "__Host-pisati-unlock-uma"); ok {
		t.Error("a try held back sets the unlock cookie, though its password was right")
	}
	doc := parse(t, w)
	if got := strings.TrimSpace(text(one(t, classedByID(doc, "unlock-error"), "the wait"))); got != msg.UnlockWait(msg.English, 1) {
		t.Errorf("the page says %q, want %q", got, msg.UnlockWait(msg.English, 1))
	}
	wantCache(t, w, noStore, "a try held back")
}

func TestUnlockPostIsLimitedPerIP(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)
	p := newPisati(t, options{clock: newTestClock(start).now})
	aLockedBlog(p)
	limited := -1
	for i := range 14 {
		w := p.unlockPost("uma", "a wrong password", "")
		if w.Code == http.StatusTooManyRequests && limited < 0 {
			limited = i
		}
	}
	if limited != 10 {
		t.Errorf("the first refusal by the limiter was try %d, want 10 (a burst of 10)", limited)
	}
}

func TestNextOutsideTheBlogGoesHome(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := aLockedBlog(p)
	p.setBlog(p.writer("other-blog", account.RoleUser), "Other", nil)
	for _, next := range []string{
		"//evil.example", "/other-blog/", "/account", "https://evil.example/uma/", "/uma/unlock", "/login", "",
		"/\\evil.example", "/uma/hello\r\nX: y",
	} {
		clock.set(clock.now().Add(11 * time.Second))
		w := p.unlockPost("uma", phraseFor(uma), next)
		if w.Code != http.StatusSeeOther {
			t.Errorf("next %q: %d, want 303", next, w.Code)
			continue
		}
		if got := w.Header().Get("Location"); got != "/uma/" {
			t.Errorf("next %q: Location %q, want the blog's home", next, got)
		}
	}
	for _, next := range []string{"/uma/hello", "/uma/tag/rain", "/uma/archive?x=1", "/uma/page/2"} {
		clock.set(clock.now().Add(11 * time.Second))
		w := p.unlockPost("uma", phraseFor(uma), next)
		if got := w.Header().Get("Location"); got != next {
			t.Errorf("next %q: Location %q, want it kept", next, got)
		}
	}
}

func TestNextOutsideTheBlogGoesHomeInSingleMode(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{mode: sitecfg.ModeSingle, clock: clock.now})
	uma := aLockedBlog(p)
	for next, want := range map[string]string{
		"/hello": "/hello", "/account": "/", "/sitemap.xml": "/", "//evil.example": "/", "/robots.txt": "/",
	} {
		clock.set(clock.now().Add(11 * time.Second))
		w := p.unlockPost("uma", phraseFor(uma), next)
		if got := w.Header().Get("Location"); got != want {
			t.Errorf("next %q: Location %q, want %q", next, got, want)
		}
	}
}

func TestUnlockOfAMissingBlogIsTheSame404(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	aLockedBlog(p)
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", nil)
	cy := p.writer("cy", account.RoleUser)
	p.setBlog(cy, "Cy", func(f *app.SettingsForm) { f.Visibility = "private" })
	missing := p.unlockPost("nemo", "a wrong password", "/nemo/")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("POST for a missing blog = %d, want 404", missing.Code)
	}
	for _, name := range []string{"bob", "cy", "not a name!", ""} {
		sameAnswer(t, "POST for "+name, p.unlockPost(name, "a wrong password", "/"+name+"/"), missing)
	}
	for _, target := range []string{"/bob/unlock", "/cy/unlock", "/nemo/unlock"} {
		wantNotFoundPage(t, p, target)
	}
	// The theme form carries the page's own path, which is all that
	// differs between the pages of two addresses.
	gone := p.do(request{target: "/nemo/unlock"})
	for _, name := range []string{"bob", "cy"} {
		got := p.do(request{target: "/" + name + "/unlock"})
		body := strings.ReplaceAll(got.Body.String(), "/"+name+"/", "/nemo/")
		if got.Code != gone.Code || body != gone.Body.String() ||
			got.Header().Get("Cache-Control") != gone.Header().Get("Cache-Control") {
			t.Errorf("GET /%s/unlock differs from a missing blog's answer: %d %q %q\n%s\n---\n%s", name, got.Code, got.Header().Get("Cache-Control"), gone.Header().Get("Cache-Control"), body, gone.Body)
		}
	}
}

func TestUnlockPostOnAMembersOnlySiteAsksToSignIn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", nil)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	var first *httptest.ResponseRecorder
	for _, name := range []string{"uma", "nemo", "bob"} {
		w := p.unlockPost(name, phraseFor(uma), "/"+name+"/")
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d, want 303", name, w.Code)
		}
		if got := w.Header().Get("Location"); !strings.HasPrefix(got, "/login?next=") {
			t.Errorf("%s: Location %q, want the sign-in page", name, got)
		}
		if _, ok := setCookie(t, w, "__Host-pisati-unlock-uma"); ok {
			t.Errorf("%s: a stranger got an unlock cookie", name)
		}
		if first == nil {
			first = w
			continue
		}
		if w.Header().Get("Location") != first.Header().Get("Location") || w.Header().Get("Cache-Control") != first.Header().Get("Cache-Control") {
			t.Errorf("%s: the answer differs from the first's: %q, %q", name, w.Header().Get("Location"), w.Header().Get("Cache-Control"))
		}
	}
	// The form asks to sign in as every address does.
	wantMovedTo(t, p, "/uma/unlock", http.StatusSeeOther, "/login?next=%2Fuma%2Funlock")
	wantMovedTo(t, p, "/nemo/unlock", http.StatusSeeOther, "/login?next=%2Fnemo%2Funlock")
}

func TestUnlockPagesAreNeverCachedOrIndexed(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	for what, w := range map[string]*httptest.ResponseRecorder{
		"the form":             p.do(request{target: "/uma/unlock"}),
		"the form with a next": p.do(request{target: "/uma/unlock?next=%2Fuma%2Fhello"}),
		"a wrong password":     p.unlockPost("uma", "wrong wrong wrong", "/uma/"),
		"the right password":   p.unlockPost("uma", phraseFor(uma), "/uma/"),
	} {
		if what != "the right password" && w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", what, w.Code)
		}
		wantCache(t, w, noStore, what)
		if what == "the right password" {
			continue
		}
		if got := w.Header().Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
			t.Errorf("%s: X-Robots-Tag %q, want noindex", what, got)
		}
		wantNoScript(t, w, what)
	}
}

func TestUnlockRefusesCrossSitePosts(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	form := url.Values{"blog": {"uma"}, "next": {"/uma/"}}
	form.Set(passwordFieldName, phraseFor(uma))
	w := p.do(request{
		method: http.MethodPost, target: "/_/unlock", body: form.Encode(),
		header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"},
	})
	if w.Code != http.StatusForbidden {
		t.Errorf("a cross-site POST = %d, want 403", w.Code)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("a cross-site POST sets %q", got)
	}
}

func TestPasswordNeverInLogsOrRedirects(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	typed := "a-distinctive-wrong-password-9731"
	for _, w := range []*httptest.ResponseRecorder{
		p.unlockPost("uma", typed, "/uma/hello"),
		p.unlockPost("nemo", typed, "/nemo/"),
		p.unlockPost("uma", typed+"\x00", "/uma/hello"),
	} {
		if strings.Contains(w.Body.String(), typed) || strings.Contains(w.Header().Get("Location"), typed) {
			t.Error("an answer to a wrong password holds the typed text")
		}
	}
	right := p.unlockPost("uma", phraseFor(uma), "/uma/hello")
	c, ok := setCookie(t, right, "__Host-pisati-unlock-uma")
	if !ok {
		t.Fatal("no unlock cookie")
	}
	if loc := right.Header().Get("Location"); strings.Contains(loc, phraseFor(uma)) || strings.Contains(loc, c.Value) {
		t.Errorf("Location %q holds the password or the token", loc)
	}
	if strings.Contains(right.Body.String(), c.Value) || strings.Contains(right.Body.String(), phraseFor(uma)) {
		t.Error("the right password's body holds the password or the token")
	}
	logs := p.logs.String()
	for _, secret := range []string{typed, phraseFor(uma), c.Value} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log holds a secret of %d characters", len(secret))
		}
	}
	// A password that is not a form's well-formed pair is no echo either.
	w := p.do(request{method: http.MethodPost, target: "/_/unlock", body: "password=" + typed + "&blog=%zz"})
	if strings.Contains(w.Body.String(), typed) || strings.Contains(p.logs.String(), typed) {
		t.Error("a malformed form echoes or logs the typed text")
	}
}

// TestSecurityLogGainsNothing: unlocking a blog, with its password or a
// wrong one, by a visitor or by a signed-in account, writes no event to
// any account's security log: an unlock is a reader's, no account's.
func TestSecurityLogGainsNothing(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	events := func() int { return p.count(`SELECT count(*) FROM security_events`) }
	before := events()
	if before == 0 {
		t.Fatal("the security log holds no event before the unlocks, so the test proves nothing")
	}
	for _, tc := range []struct {
		what    string
		typed   string
		cookies []*http.Cookie
		unlocks bool
	}{
		{"a wrong password by a visitor", "not the password at all", nil, false},
		{"the right password by a visitor", phraseFor(uma), nil, true},
		{"a wrong password by a signed-in account", "not the password at all", []*http.Cookie{uma.cookie}, false},
		{"the right password by a signed-in account", phraseFor(uma), []*http.Cookie{uma.cookie}, true},
	} {
		w := p.unlockPost("uma", tc.typed, "", tc.cookies...)
		set := slices.ContainsFunc(w.Result().Cookies(), func(c *http.Cookie) bool {
			return strings.HasPrefix(c.Name, "__Host-pisati-unlock-") && c.Value != ""
		})
		if set != tc.unlocks {
			t.Errorf("%s: the unlock cookie is set = %t, want %t (status %d)", tc.what, set, tc.unlocks, w.Code)
		}
		if got := events(); got != before {
			t.Errorf("%s: the security log holds %d events, want the %d it held", tc.what, got, before)
		}
	}
	if n := p.count(`SELECT count(*) FROM blog_unlocks`); n != 2 {
		t.Errorf("%d unlocks are stored, want the 2 of the right passwords", n)
	}
}
