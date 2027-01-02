// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// blogsAt is a moment the blog pages' tests read the clock at.
var blogsAt = time.Date(2026, 11, 26, 14, 5, 0, 0, time.UTC)

// blogPath is the address of the posts of the blog id, with rest after it.
func blogPath(id account.PublicID, rest string) string {
	return "/blogs/" + id.String() + rest
}

// allowBlogs lets each account of p have n blogs.
func (p *pisati) allowBlogs(n string) {
	p.t.Helper()
	per, err := blog.ParsePerAccount(n)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.settings.ChangeBlogs(p.t.Context(), func(s *blog.SiteSettings) error {
		s.PerAccount = per
		return nil
	}); err != nil {
		p.t.Fatalf("ChangeBlogs: %v", err)
	}
}

// makeBlog makes the blog name for bw.
func (p *pisati) makeBlog(bw blogWriter, name string) blog.Blog {
	p.t.Helper()
	b, err := p.blogs.Make(p.t.Context(), p.session(bw.cookie), name)
	if err != nil {
		p.t.Fatalf("Make(%s): %v", name, err)
	}
	return b
}

// The Cross-Origin-Embedder-Policy of an isolated page and of one that is
// not.
const (
	isolatedPage = "require-corp"
	plainPage    = ""
)

// wantWriterPage fails the test unless w is sent with the
// Cross-Origin-Embedder-Policy coep, and kept by no cache.
func wantWriterPage(t *testing.T, w *httptest.ResponseRecorder, coep, what string) {
	t.Helper()
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != coep {
		t.Errorf("%s: Cross-Origin-Embedder-Policy %q, want %q", what, got, coep)
	}
	wantCache(t, w, noStore, what)
}

// field returns the one input, textarea or select of doc whose id is id.
func field(t *testing.T, doc *html.Node, id string) *html.Node {
	t.Helper()
	var found []*html.Node
	for _, tag := range []string{"input", "textarea", "select"} {
		found = append(found, byAttr(doc, tag, "id", id)...)
	}
	return one(t, found, "the field "+id)
}

// valueOf returns what the field id of doc holds: a textarea's text, or an
// input's value.
func valueOf(t *testing.T, doc *html.Node, id string) string {
	t.Helper()
	f := field(t, doc, id)
	if f.Data == "textarea" {
		var b strings.Builder
		for d := range f.Descendants() {
			if d.Type == html.TextNode {
				b.WriteString(d.Data)
			}
		}
		return b.String()
	}
	v, _ := attr(f, "value")
	return v
}

// checked reports whether the input id of doc is checked.
func checked(t *testing.T, doc *html.Node, id string) bool {
	t.Helper()
	_, ok := attr(field(t, doc, id), "checked")
	return ok
}

// wantProblem fails the test unless the field id of doc is marked as at
// fault, as SC 3.3.1 asks: aria-invalid true, and described first by an
// alert beside it that says problem, which no hint says again.
func wantProblem(t *testing.T, doc *html.Node, id, problem string) {
	t.Helper()
	f := field(t, doc, id)
	if invalid, _ := attr(f, "aria-invalid"); invalid != "true" {
		t.Errorf("the field %s is aria-invalid %q, want true", id, invalid)
	}
	described, _ := attr(f, "aria-describedby")
	first := strings.Fields(described)
	if len(first) == 0 {
		t.Fatalf("the field %s is described by nothing, want its error %q", id, problem)
	}
	alert := one(t, byAttr(doc, "p", "id", first[0]), "the alert "+first[0])
	if role, _ := attr(alert, "role"); role != "alert" || text(alert) != problem || alert.Parent != f.Parent {
		t.Errorf("the field %s is described first by %q (role %q), want the alert %q beside it", id, text(alert), role,
			problem)
	}
	for p := range f.Parent.ChildNodes() {
		if p != alert && p.Data == "p" && text(p) == problem {
			t.Errorf("the field %s says %q twice", id, problem)
		}
	}
}

// alerts returns the text of each alert of doc.
func alerts(doc *html.Node) []string {
	var out []string
	for _, a := range byAttr(doc, "p", "role", "alert") {
		out = append(out, text(a))
	}
	return out
}

// hrefs returns the target of each link of doc.
func hrefs(doc *html.Node) []string {
	var out []string
	for _, a := range all(doc, "a") {
		if h, ok := attr(a, "href"); ok {
			out = append(out, h)
		}
	}
	return out
}

func TestAccountLinksToBlogs(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page("/account", http.StatusOK, uma.cookie)
	link := one(t, byAttr(doc, "a", "href", "/blogs"), "the link to the blogs")
	if got := text(link); got != msg.BlogsLink(msg.English) {
		t.Errorf("the link to the blogs says %q, want %q", got, msg.BlogsLink(msg.English))
	}
}

func TestBlogsPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	w, doc := p.page("/blogs", http.StatusOK, uma.cookie)
	wantWriterPage(t, w, isolatedPage, "the blogs page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.BlogsTitle(l) {
		t.Errorf("the blogs page is headed %q", h)
	}
	links := hrefs(doc)
	for _, want := range []string{blogPath(uma.blog.PublicID, ""), blogPath(uma.blog.PublicID, "/settings")} {
		if !slices.Contains(links, want) {
			t.Errorf("the blogs page has no link to %s; it has %q", want, links)
		}
	}
	if !strings.Contains(text(doc), msg.BlogPostCount(l, 0)) || !strings.Contains(text(doc), "uma") {
		t.Errorf("the first blog is not listed with its count: %q", text(doc))
	}

	// A writer with no blog is told so.
	bare := p.account("bare", account.RoleUser)
	_, doc = p.page("/blogs", http.StatusOK, p.signIn(bare, auth.MethodPasskey, firefoxOnMac))
	if !strings.Contains(text(doc), msg.NoBlogs(l)) {
		t.Error("a writer with no blog is not told so")
	}

	p.allowBlogs("3")
	for _, tc := range []struct{ typed, problem string }{
		{"Uma", msg.BlogNameTaken(l)},
		{"share", msg.BlogNameReserved(l)},
		{"a", msg.UsernameHint(l)},
		{"-no-", msg.UsernameHint(l)},
	} {
		w := p.post("/blogs", url.Values{"blog-name": {tc.typed}}, uma.cookie)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /blogs %q = %d, want 200 with the form again", tc.typed, w.Code)
		}
		doc := parse(t, w)
		wantAtFault(t, doc, tc.problem, "blog-name")
		if got := valueOf(t, doc, "blog-name"); got != tc.typed {
			t.Errorf("the name field holds %q after %q was refused, want it kept", got, tc.typed)
		}
	}

	w = p.post("/blogs", url.Values{"blog-name": {"Notes"}}, uma.cookie)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !regexp.MustCompile(`^/blogs/[a-z2-7]{26}/settings$`).MatchString(loc) {
		t.Fatalf("POST /blogs notes = %d to %q, want 303 to the new blog's settings", w.Code, loc)
	}
	_, doc = p.page(loc, http.StatusOK, uma.cookie)
	if got := valueOf(t, doc, "title"); got != "notes" {
		t.Errorf("the new blog's title is %q, want its name", got)
	}
	p.makeBlog(uma, "diary")
	w = p.post("/blogs", url.Values{"blog-name": {"more"}}, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /blogs over the limit = %d, want 200 with the form again", w.Code)
	}
	wantAtFault(t, parse(t, w), msg.BlogLimit(l, 3), "blog-name")
	list, err := p.blogs.List(t.Context(), p.session(uma.cookie))
	if err != nil || len(list) != 3 {
		t.Errorf("uma has %d blogs, %v; want 3", len(list), err)
	}
}

// settingsForm is a settings form every rule takes, for a blog that asks
// for a password, with one typed.
func settingsForm() url.Values {
	return url.Values{
		"title":         {"Uma's notes"},
		"description":   {"About *things*"},
		"visibility":    {"password"},
		"blog-password": {"a long blog password"},
		"format":        {"novel"},
		"lang":          {"fa"},
		"dir":           {"rtl"},
		"zone":          {"Australia/Sydney"},
		"maths":         {"on"},
		"signature":     {"Yours,\r\numa"},
		"accent":        {"120"},
		"width":         {"wide"},
		"scheme":        {"dark"},
		"verification":  {"https://mastodon.example/@uma"},
		"feed":          {"excerpt"},
	}
}

// with returns a copy of form with key set to value.
func with(form url.Values, key, value string) url.Values {
	out := url.Values{}
	for k, v := range form {
		out[k] = append([]string(nil), v...)
	}
	out.Set(key, value)
	return out
}

// wantNewBlogSettings checks doc, the settings page of the new blog id,
// shows a new blog's settings, the safe set's CSS hint and a link to
// delete the blog.
func wantNewBlogSettings(t *testing.T, doc *html.Node, id account.PublicID) {
	t.Helper()
	l := msg.English
	for field, want := range map[string]string{
		"title": "uma", "description": "", "lang": "en", "zone": "UTC", "signature": "", "accent": "250",
		"verification": "", "blog-password": "", "css": "",
	} {
		if got := valueOf(t, doc, field); got != want {
			t.Errorf("the new blog's %s is %q, want %q", field, got, want)
		}
	}
	for _, field := range []string{"visibility-unlisted", "format-blog", "dir-auto", "width-medium", "scheme-system"} {
		if !checked(t, doc, field) {
			t.Errorf("the new blog's %s is not checked", field)
		}
	}
	if checked(t, doc, "maths") {
		t.Error("the new blog draws maths")
	}
	if !strings.Contains(text(doc), msg.CSSHintSafe(l)) || strings.Contains(text(doc), msg.CSSHintRich(l)) {
		t.Error("a user's settings page does not give the safe set's CSS hint")
	}
	if !slices.Contains(hrefs(doc), blogPath(id, "/delete")) {
		t.Error("the settings page has no link to delete the blog")
	}
}

// wantSettingsForgedRefused checks a value no choice of the settings page
// sends, posted by cookie's writer, has no line of its own: the site's
// 400 page.
func wantSettingsForgedRefused(t *testing.T, p *pisati, settings string, cookie *http.Cookie) {
	t.Helper()
	l := msg.English
	for _, key := range []string{"visibility", "format", "dir", "width", "scheme", "feed"} {
		w := p.post(settings, with(settingsForm(), key, "forged"), cookie)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST settings with a forged %s = %d, want 400", key, w.Code)
			continue
		}
		if h := text(one(t, all(parse(t, w), "h1"), "the heading")); h != msg.InvalidTitle(l) {
			t.Errorf("a forged %s is answered with %q, want the 400 page", key, h)
		}
	}
}

func TestBlogSettingsRoundTrip(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	settings := blogPath(uma.blog.PublicID, "/settings")

	w, doc := p.page(settings, http.StatusOK, uma.cookie)
	wantWriterPage(t, w, isolatedPage, "the settings page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.BlogSettingsTitle(l, "uma") {
		t.Errorf("the settings page is headed %q", h)
	}
	wantNewBlogSettings(t, doc, uma.blog.PublicID)
	if got, set := attr(field(t, doc, "title"), "maxlength"); set {
		t.Errorf("the title's maxlength is %q, which a browser counts in UTF-16 units", got)
	}

	// A password blog with no password typed and none set needs one.
	w = p.post(settings, with(settingsForm(), "blog-password", ""), uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST settings with no password = %d, want 200", w.Code)
	}
	wantAtFault(t, parse(t, w), msg.BlogPasswordRequired(l), "blog-password")

	// Every refusal is said beside its field at once, and what was typed
	// is kept.
	bad := settingsForm()
	bad.Set("title", "")
	bad.Set("description", strings.Repeat("d", blog.MaxDescriptionChars+1))
	bad.Set("blog-password", "short")
	bad.Set("lang", "not a tag")
	bad.Set("zone", "Mars/Olympus")
	bad.Set("signature", strings.Repeat("s", blog.MaxSignatureChars+1))
	bad.Set("accent", "360")
	bad.Set("verification", "http://mastodon.example/@uma")
	w = p.post(settings, bad, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST settings with eight refusals = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	for id, problem := range map[string]string{
		"title":         msg.BlogTitleLength(l),
		"description":   msg.DescriptionTooLong(l),
		"blog-password": msg.PasswordTooShort(l),
		"lang":          msg.LanguageMalformed(l),
		"zone":          msg.TimeZoneUnknown(l),
		"signature":     msg.SignatureTooLong(l),
		"accent":        msg.AccentOutOfRange(l),
		"verification":  msg.VerificationMalformed(l),
	} {
		wantProblem(t, doc, id, problem)
	}
	if got := alerts(doc); len(got) != 8 {
		t.Errorf("the page's alerts are %q, want 8", got)
	}
	for _, id := range []string{"lang", "zone", "accent", "verification"} {
		if got := valueOf(t, doc, id); got != bad.Get(id) {
			t.Errorf("the refused %s holds %q, want %q kept", id, got, bad.Get(id))
		}
	}
	if got := valueOf(t, doc, "blog-password"); got != "" {
		t.Error("the page shows the password typed back")
	}
	if !checked(t, doc, "visibility-password") || !checked(t, doc, "format-novel") || !checked(t, doc, "maths") {
		t.Error("the choices made are not kept on the refused form")
	}
	if b, err := p.blogs.Get(t.Context(), p.session(uma.cookie), uma.blog.PublicID); err != nil ||
		b.Blog.Settings.Title.String() != "uma" {
		t.Errorf("a refused form saved something: %v, %v", b.Blog.Settings.Title, err)
	}
	w = p.post(settings, with(settingsForm(), "title", "two\nlines"), uma.cookie)
	wantAtFault(t, parse(t, w), msg.BlogTitleForm(l), "title")
	w = p.post(settings, with(settingsForm(), "title", strings.Repeat("t", blog.MaxTitleChars+1)), uma.cookie)
	wantAtFault(t, parse(t, w), msg.BlogTitleLength(l), "title")

	wantSettingsForgedRefused(t, p, settings, uma.cookie)
	w = p.post(settings, with(settingsForm(), "blog-password", "a long password \xff\xfe here"), uma.cookie)
	if w.Code != http.StatusBadRequest {
		t.Errorf("POST settings with a password not of UTF-8 = %d, want 400", w.Code)
	}

	// Saved, and shown again.
	w = p.post(settings, settingsForm(), uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST settings = %d, want 200", w.Code)
	}
	if st := one(t, byAttr(parse(t, w), "p", "role", "status"), "the status"); text(st) != msg.Saved(l) {
		t.Errorf("the saved page says %q, want %q", text(st), msg.Saved(l))
	}
	_, doc = p.page(settings, http.StatusOK, uma.cookie)
	form := settingsForm()
	for _, id := range []string{"title", "description", "lang", "zone", "accent", "verification"} {
		if got := valueOf(t, doc, id); got != form.Get(id) {
			t.Errorf("the saved %s is %q, want %q", id, got, form.Get(id))
		}
	}
	if got := valueOf(t, doc, "signature"); got != "Yours,\numa" {
		t.Errorf("the saved signature is %q", got)
	}
	for _, id := range []string{"visibility-password", "format-novel", "dir-rtl", "width-wide", "scheme-dark", "maths"} {
		if !checked(t, doc, id) {
			t.Errorf("the saved %s is not checked", id)
		}
	}
	if got := valueOf(t, doc, "blog-password"); got != "" || !strings.Contains(text(doc), msg.BlogPasswordKept(l)) {
		t.Errorf("the password field holds %q, want it empty, saying it keeps the password", got)
	}
	// With a password set, none typed keeps it.
	if w = p.post(settings, with(form, "blog-password", ""), uma.cookie); w.Code != http.StatusOK ||
		len(byAttr(parse(t, w), "p", "role", "status")) != 1 {
		t.Errorf("POST settings keeping the password = %d, want 200, saved", w.Code)
	}
	unticked := with(form, "blog-password", "")
	unticked.Del("maths")
	if w = p.post(settings, unticked, uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST settings with maths off = %d", w.Code)
	}
	if _, doc = p.page(settings, http.StatusOK, uma.cookie); checked(t, doc, "maths") {
		t.Error("the box left unticked kept maths on")
	}
}

func TestBlogCSSForm(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	css := blogPath(uma.blog.PublicID, "/css")
	settings := blogPath(uma.blog.PublicID, "/settings")

	// CSS that can't be read is kept in the form, its line named.
	broken := "p { color: red }\n\na { color: blue"
	w := p.post(css, url.Values{"css": {broken}}, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST css that can't be read = %d, want 200", w.Code)
	}
	wantProblem(t, parse(t, w), "css", msg.CSSUnreadable(l, 3))
	if got := valueOf(t, parse(t, w), "css"); got != broken {
		t.Errorf("the refused CSS is %q, want it kept", got)
	}
	long := strings.Repeat("a", 64<<10+1)
	w = p.post(css, url.Values{"css": {long}}, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST css too long = %d, want 200", w.Code)
	}
	wantProblem(t, parse(t, w), "css", msg.CSSTooLong(l))

	w = p.post(css, url.Values{"css": {"p { color: red }"}}, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST css = %d, want 200", w.Code)
	}
	wantWriterPage(t, w, isolatedPage, "the CSS form's answer")
	if st := one(t, byAttr(parse(t, w), "p", "role", "status"), "the status"); text(st) != msg.Saved(l) {
		t.Errorf("the saved CSS page says %q", text(st))
	}
	_, doc := p.page(settings, http.StatusOK, uma.cookie)
	if got := valueOf(t, doc, "css"); got != "p { color: red }" {
		t.Errorf("the saved CSS shows as %q", got)
	}

	// A trusted writer's hint says url() may load https addresses.
	tess := p.writer("tess", account.RoleTrusted)
	_, doc = p.page(blogPath(tess.blog.PublicID, "/settings"), http.StatusOK, tess.cookie)
	if !strings.Contains(text(doc), msg.CSSHintRich(l)) || strings.Contains(text(doc), msg.CSSHintSafe(l)) {
		t.Error("a trusted writer's settings page does not give the rich set's CSS hint")
	}
}

func TestBlogPostsGrouped(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	p.exec(`UPDATE blogs SET time_zone = 'Australia/Sydney' WHERE id = ?`, uma.blog.ID)
	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}

	empty, doc := p.page(blogPath(uma.blog.PublicID, ""), http.StatusOK, uma.cookie)
	wantWriterPage(t, empty, plainPage, "a blog's posts")
	if got := strings.Count(text(doc), msg.NothingHere(l)); got != 4 {
		t.Errorf("an empty blog's list says %q %d times, want 4", msg.NothingHere(l), got)
	}

	draft := p.newPost(uma, edit(""), app.HowAutosave)
	soon := edit("x")
	soon.Title, soon.Date = "Soon", formDate("2099-01-01T09:30")
	sched := p.newPost(uma, soon, app.HowPublish)
	late := edit("x")
	late.Title, late.Date = "Late", formDate("2098-01-01T09:30")
	overdue := p.newPost(uma, late, app.HowPublish)
	p.exec(`UPDATE posts SET scheduled_at = ? WHERE public_id = ?`, blogsAt.Add(-time.Hour).UnixMilli(), overdue.String())
	dated := edit("x")
	dated.Title, dated.Date = "Dated", formDate("2026-01-02T03:04")
	pub := p.newPost(uma, dated, app.HowPublish)
	dated.Text = "changed"
	if _, err := p.posts.Save(t.Context(), p.session(uma.cookie), pub, 1, dated, app.HowAutosave); err != nil {
		t.Fatalf("Save: %v", err)
	}
	page := app.Edit{Date: post.NoDate{}, Title: "About", Text: "x", Lang: "en", Kind: post.KindPage, Menu: "1"}
	about := p.newPost(uma, page, app.HowPublish)

	w, doc := p.page(blogPath(uma.blog.PublicID, ""), http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "a blog's posts")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != "uma" {
		t.Errorf("the list is headed %q, want the blog's title", h)
	}
	var heads []string
	for _, h := range all(doc, "h2") {
		heads = append(heads, text(h))
	}
	if strings.Join(heads, "|") != strings.Join([]string{
		msg.DraftsHeading(l), msg.ScheduledHeading(l), msg.PublishedHeading(l), msg.PagesHeading(l),
	}, "|") {
		t.Errorf("the list's headings are %q", heads)
	}
	if !slices.Contains(hrefs(doc), blogPath(uma.blog.PublicID, "/settings")) {
		t.Error("the list has no link to the blog's settings")
	}
	item := func(id account.PublicID) string {
		t.Helper()
		edits := byAttr(doc, "a", "href", "/posts/"+id.String()+"/edit")
		previews := byAttr(doc, "a", "href", previewPath(id))
		e := one(t, edits, "the edit link of "+id.String())
		one(t, previews, "the preview link of "+id.String())
		if text(e) != msg.EditLink(l) {
			t.Errorf("the edit link says %q", text(e))
		}
		return text(e.Parent.Parent)
	}
	sections := map[string]*html.Node{}
	for _, s := range all(doc, "section") {
		sections[text(one(t, all(s, "h2"), "a section's heading"))] = s
	}
	in := func(heading string, id account.PublicID) {
		t.Helper()
		s := sections[heading]
		if s == nil || len(byAttr(s, "a", "href", previewPath(id))) != 1 {
			t.Errorf("%s is not listed under %s", id, heading)
		}
	}
	in(msg.DraftsHeading(l), draft)
	in(msg.ScheduledHeading(l), sched)
	in(msg.ScheduledHeading(l), overdue)
	in(msg.PublishedHeading(l), pub)
	in(msg.PagesHeading(l), about)

	for id, want := range map[account.PublicID][]string{
		draft:   {msg.Untitled(l), msg.PostSavedOn(l, msg.DateTime(l, blogsAt))},
		sched:   {"Soon", msg.PostScheduledFor(l, "1 January 2099, 09:30 (Australia/Sydney)")},
		overdue: {"Late", msg.PostOverdue(l, msg.DateTimeIn(l, blogsAt.Add(-time.Hour).In(sydney)))},
		pub: {
			"Dated", msg.PostPublishedOn(l, msg.DateTime(l, time.Date(2026, 1, 1, 16, 4, 0, 0, time.UTC))),
			msg.PostHasChanges(l),
		},
		about: {"About", msg.PostPublishedOn(l, msg.DateTime(l, blogsAt))},
	} {
		got := item(id)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("the item of %s says %q, want %q in it", id, got, w)
			}
		}
	}
	if got := item(sched); strings.Contains(got, msg.PostHasChanges(l)) {
		t.Errorf("a post with no changes says it has some: %q", got)
	}
	if got := item(overdue); strings.Contains(got, "Scheduled for") {
		t.Errorf("an overdue post also says when it is scheduled: %q", got)
	}
}

// deleteBlog posts the delete form of the blog id with typed, as a browser
// sends it from the delete page.
func (p *pisati) deleteBlog(id account.PublicID, typed string, c *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	target := blogPath(id, "/delete")
	return p.do(request{
		method: http.MethodPost, target: target, body: url.Values{"blog-name": {typed}}.Encode(),
		cookies: []*http.Cookie{c}, header: map[string]string{"Referer": origin + target, "User-Agent": firefoxOnMacUA},
	})
}

func TestDeleteBlogPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	p.allowBlogs("2")
	notes := p.makeBlog(uma, "notes")
	p.newPost(blogWriter{acct: uma.acct, cookie: uma.cookie, blog: notes}, edit("x"), app.HowSave)
	target := blogPath(notes.PublicID, "/delete")

	w, doc := p.page(target, http.StatusOK, uma.cookie)
	wantWriterPage(t, w, isolatedPage, "the blog's delete page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.DeleteBlogTitle(l, "notes") {
		t.Errorf("the delete page is headed %q", h)
	}
	if !strings.Contains(text(doc), msg.DeleteBlogIntro(l, 1)) {
		t.Errorf("the delete page does not say %q", msg.DeleteBlogIntro(l, 1))
	}
	export := one(t, byAttr(doc, "a", "href", "/account/export"), "the export link")
	if text(export) != msg.DeleteExportFirst(l) || !precedes(export, field(t, doc, "blog-name")) {
		t.Error("the export is not offered first")
	}

	wantAtFault(t, parse(t, p.deleteBlog(notes.PublicID, "diary", uma.cookie)), msg.DeleteBlogMismatch(l), "blog-name")

	// A step-up a window old is sent to confirm, back to this page.
	clock.set(blogsAt.Add(auth.StepUpWindow))
	wantRedirect(t, p.deleteBlog(notes.PublicID, "notes", uma.cookie),
		"/account/confirm?next="+url.QueryEscape(target), "a stale session's blog deletion")
	fresh := p.signIn(uma.acct, auth.MethodPasskey, firefoxOnMac)
	if _, err := p.blogs.Get(t.Context(), p.session(fresh), notes.PublicID); err != nil {
		t.Fatalf("the blog is gone after a refusal: %v", err)
	}

	// The blog named after the account stays, with no form.
	accountBlog := blogPath(uma.blog.PublicID, "/delete")
	_, doc = p.page(accountBlog, http.StatusOK, fresh)
	if !strings.Contains(text(doc), msg.AccountBlogStays(l)) || len(byAttr(doc, "form", "action", accountBlog)) != 0 {
		t.Errorf("the account blog's delete page has a form to delete it, or does not say %q", msg.AccountBlogStays(l))
	}
	w = p.deleteBlog(uma.blog.PublicID, "uma", fresh)
	if w.Code != http.StatusConflict || !strings.Contains(text(parse(t, w)), msg.AccountBlogStays(l)) {
		t.Errorf("deleting the account blog = %d, want 409 saying %q", w.Code, msg.AccountBlogStays(l))
	}

	// Typed in any case, the name deletes the blog.
	w = p.deleteBlog(notes.PublicID, " NOTES ", fresh)
	if w.Code != http.StatusOK {
		t.Fatalf("deleting the blog = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.BlogDeletedTitle(l, "notes") ||
		!strings.Contains(text(doc), msg.DeletedBody(l)) {
		t.Errorf("the deletion is answered with %q", text(doc))
	}
	// The form sent again, as a second click sends it, answers as the
	// first did; another name, of no blog that was deleted, 404s.
	again := p.deleteBlog(notes.PublicID, "notes", fresh)
	if again.Code != http.StatusOK || text(one(t, all(parse(t, again), "h1"), "the heading")) != msg.BlogDeletedTitle(l, "notes") {
		t.Errorf("the deletion sent again = %d, want 200 saying the blog is deleted", again.Code)
	}
	if w := p.deleteBlog(notes.PublicID, "diary", fresh); w.Code != http.StatusNotFound {
		t.Errorf("a deletion of a blog gone, naming a name no blog had = %d, want 404", w.Code)
	}
	if _, doc = p.page(blogPath(notes.PublicID, ""), http.StatusNotFound, fresh); text(one(t, all(doc, "h1"), "the heading")) !=
		msg.NotFoundTitle(l) {
		t.Error("the deleted blog's posts are not the 404 page")
	}
	if _, err := p.blogs.Get(t.Context(), p.session(fresh), uma.blog.PublicID); err != nil {
		t.Errorf("the account blog went too: %v", err)
	}
}

// randomPublicID returns a public ID no row holds.
func randomPublicID(t testing.TB) account.PublicID {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// writerRoutes are the routes of a writer's blogs and posts, each with
// the path it is asked at for a blog's and a post's public ID, and the
// form a POST sends.
var writerRoutes = []struct {
	method string
	path   func(blogID, postID string) string
	form   url.Values
}{
	{http.MethodGet, func(string, string) string { return "/blogs" }, nil},
	{http.MethodPost, func(string, string) string { return "/blogs" }, url.Values{"blog-name": {"other"}}},
	{http.MethodGet, func(b, _ string) string { return "/blogs/" + b }, nil},
	{http.MethodGet, func(b, _ string) string { return "/blogs/" + b + "/settings" }, nil},
	{http.MethodPost, func(b, _ string) string { return "/blogs/" + b + "/settings" }, settingsForm()},
	{http.MethodPost, func(b, _ string) string { return "/blogs/" + b + "/css" }, url.Values{"css": {"p{color:red}"}}},
	{http.MethodGet, func(b, _ string) string { return "/blogs/" + b + "/delete" }, nil},
	{http.MethodPost, func(b, _ string) string { return "/blogs/" + b + "/delete" }, url.Values{"blog-name": {"bobs"}}},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/preview" }, nil},
	{http.MethodGet, func(b, _ string) string { return "/blogs/" + b + "/write" }, nil},
	{http.MethodPost, func(b, _ string) string { return "/blogs/" + b + "/write" }, writeForm()},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/edit" }, nil},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p }, saveForm()},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/delete" }, nil},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p + "/delete" }, url.Values{}},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/share" }, nil},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p + "/share" }, url.Values{}},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p + "/share/withdraw" }, url.Values{}},
	{http.MethodPost, func(b, _ string) string { return "/blogs/" + b + "/autosave" }, autosaveForm(writeForm())},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p + "/autosave" }, autosaveForm(saveForm())},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/history" }, nil},
	{http.MethodGet, func(_, p string) string { return "/posts/" + p + "/history/1" }, nil},
	{http.MethodPost, func(_, p string) string { return "/posts/" + p + "/history/1/restore" }, restoreForm()},
}

// writeForm is a new post's pad as a browser sends it, and saveForm a
// post's, each a form every route takes, so that what refuses it is the
// blog or post it names.
func writeForm() url.Values {
	return url.Values{
		"post-title": {"Theirs"}, "text": {"x"}, "kind": {"post"}, "font": {"serif"}, "lang": {"en"},
		"dir": {"auto"}, "draft": {"0123456789abcdef0123456789abcdef"}, "do": {"save"},
	}
}

func saveForm() url.Values {
	f := writeForm()
	f.Del("draft")
	f.Set("version", "1")
	return f
}

// autosaveForm is f as the pad's script sends it.
func autosaveForm(f url.Values) url.Values {
	f.Set("do", "autosave")
	return f
}

// TestEveryRouteAnswersForeignIDAsMissing: each route that names a blog or
// a post answers another account's, one no row holds, and one of no ID's
// form with the same 404 page, but for the path it echoes; and changes
// nothing of the other account's.
func TestEveryRouteAnswersForeignIDAsMissing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	p.allowBlogs("2")
	bobs := p.makeBlog(bob, "bobs")
	bobPost := p.newPost(blogWriter{acct: bob.acct, cookie: bob.cookie, blog: bobs}, edit("x"), app.HowSave)
	random, randomPost := randomPublicID(t), randomPublicID(t)
	for _, rt := range writerRoutes {
		if !strings.Contains(rt.path("B", "P"), "B") && !strings.Contains(rt.path("B", "P"), "P") {
			continue
		}
		var pages []string
		for _, ids := range [][2]string{
			{bobs.PublicID.String(), bobPost.String()},
			{random.String(), randomPost.String()},
			{"not-an-id", "not-an-id"},
		} {
			target := rt.path(ids[0], ids[1])
			w := p.do(request{method: rt.method, target: target, body: rt.form.Encode(), cookies: []*http.Cookie{uma.cookie}})
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404", rt.method, target, w.Code)
				continue
			}
			body := strings.ReplaceAll(w.Body.String(), nonceOf(t, w), "")
			body = strings.ReplaceAll(body, url.PathEscape(ids[0]), "ID")
			pages = append(pages, strings.ReplaceAll(body, url.PathEscape(ids[1]), "ID"))
		}
		for i := 1; i < len(pages); i++ {
			if pages[i] != pages[0] {
				t.Errorf("%s %s: the 404 pages differ:\n%s\n----\n%s", rt.method, rt.path("{blog}", "{post}"), pages[0],
					pages[i])
			}
		}
	}
	got, err := p.blogs.Get(t.Context(), p.session(bob.cookie), bobs.PublicID)
	if err != nil {
		t.Fatalf("bob's blog is gone after uma's requests, its name among them: %v", err)
	}
	if got.Blog.Settings != bobs.Settings || got.CSS != "" {
		t.Errorf("bob's blog after uma's requests: %+v; want it as it was", got)
	}
	v, err := p.posts.Get(t.Context(), p.session(bob.cookie), bobPost)
	if err != nil || v.Copy.Text != "x" || v.Copy.Title != "" || v.Copy.Version != 1 {
		t.Errorf("bob's post after uma's requests: %+v, %v; want it as it was", v.Copy, err)
	}
	if st, err := p.shares.Status(t.Context(), p.session(bob.cookie), bobPost); err != nil {
		t.Errorf("Status: %v", err)
	} else if _, made := st.Expires(); made {
		t.Error("uma's requests made a share link of bob's post")
	}
	list, err := p.posts.ListBlog(t.Context(), p.session(bob.cookie), bobs.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Errorf("bob's blog has %d drafts after uma's requests (%v), want its one", len(list.Drafts.Posts), err)
	}
}

// TestWritingNeedsAFullSession: every route of a writer's blogs and posts
// sends a session that may only set up how its account signs in, or set
// up a second factor after a recovery, to do that, and a visitor with no
// session to sign in.
func TestWritingNeedsAFullSession(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	postID := p.newPost(uma, edit("x"), app.HowSave)
	for _, rt := range writerRoutes {
		target := rt.path(uma.blog.PublicID.String(), postID.String())
		for _, m := range []auth.Method{auth.MethodEnrolment, auth.MethodPasswordRecovery} {
			c := p.signIn(uma.acct, m, firefoxOnMac)
			w := p.do(request{method: rt.method, target: target, body: rt.form.Encode(), cookies: []*http.Cookie{c}})
			wantRedirect(t, w, "/enrol", rt.method+" "+target+" with a session of "+m.String())
		}
		w := p.do(request{method: rt.method, target: target, body: rt.form.Encode()})
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
			t.Errorf("%s %s with no session = %d to %q, want 303 to sign in", rt.method, target, w.Code,
				w.Header().Get("Location"))
		}
	}
	if _, err := p.blogs.Get(t.Context(), p.session(uma.cookie), uma.blog.PublicID); err != nil {
		t.Errorf("uma's blog after the refused requests: %v", err)
	}
}

// TestBlogStoreFailuresAnswer500: each step of a writer's blog pages whose
// database fails, as a table hidden or a write refused makes it, answers
// with the server error page and 500, logged, and never with its own page
// as though it had worked.
func TestBlogStoreFailuresAnswer500(t *testing.T) {
	t.Parallel()

	type step struct {
		method string
		// path is the step's address, for the blog notes of its writer.
		path   func(notes account.PublicID) string
		form   url.Values
		breaks string
	}
	blogs := func(account.PublicID) string { return "/blogs" }
	at := func(rest string) func(account.PublicID) string {
		return func(id account.PublicID) string { return blogPath(id, rest) }
	}
	for name, s := range map[string]step{
		"the blogs page":              {http.MethodGet, blogs, nil, hide("blogs")},
		"a new blog":                  {http.MethodPost, blogs, url.Values{"blog-name": {"diary"}}, refuse("INSERT", "blogs")},
		"a new blog's name":           {http.MethodPost, blogs, url.Values{"blog-name": {"diary"}}, hide("username_tombstones")},
		"a new blog's CSS":            {http.MethodPost, blogs, url.Values{"blog-name": {"diary"}}, refuse("INSERT", "blog_css")},
		"a blog's posts":              {http.MethodGet, at(""), nil, hide("posts")},
		"a blog's settings":           {http.MethodGet, at("/settings"), nil, hide("blog_css")},
		"a blog's settings saved":     {http.MethodPost, at("/settings"), settingsForm(), refuse("UPDATE", "blogs")},
		"a blog's new hue":            {http.MethodPost, at("/settings"), settingsForm(), hide("blog_css")},
		"a blog's CSS saved":          {http.MethodPost, at("/css"), url.Values{"css": {"p{color:red}"}}, hide("blog_css")},
		"a blog's delete page":        {http.MethodGet, at("/delete"), nil, hide("posts")},
		"a blog's deletion":           {http.MethodPost, at("/delete"), url.Values{"blog-name": {"notes"}}, refuse("DELETE", "blogs")},
		"a new blog's limit":          {http.MethodPost, blogs, url.Values{"blog-name": {"diary"}}, hide("site_settings")},
		"a new blog's texts":          {http.MethodPost, blogs, url.Values{"blog-name": {"diary"}}, hide("embed_hosts")},
		"a blog's posts listed":       {http.MethodGet, at(""), nil, hide("revisions")},
		"a blog's texts drawn":        {http.MethodPost, at("/settings"), settingsForm(), hide("embed_hosts")},
		"a blog's CSS stored":         {http.MethodPost, at("/css"), url.Values{"css": {"p{color:red}"}}, refuse("UPDATE", "blog_css")},
		"a blog's delete page's CSS":  {http.MethodGet, at("/delete"), nil, hide("blog_css")},
		"a blog's name kept for good": {http.MethodPost, at("/delete"), url.Values{"blog-name": {"notes"}}, refuse("INSERT", "username_tombstones")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := newPisati(t, options{})
			uma := p.writer("uma", account.RoleUser)
			p.allowBlogs("3")
			notes := p.makeBlog(uma, "notes")
			p.exec(s.breaks)
			w := p.do(request{method: s.method, target: s.path(notes.PublicID), body: s.form.Encode(), cookies: []*http.Cookie{uma.cookie}})
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; body:\n%s", w.Code, w.Body.String())
			}
			if h := heading(t, parse(t, w)); h != msg.ServerErrorTitle(msg.English) {
				t.Errorf("the page's heading is %q, want the server error's", h)
			}
			wantCache(t, w, noStore, name)
			if !loggedError(p) {
				t.Error("the failure was not logged as an error")
			}
		})
	}
}

// TestBlogFormsRefuseWhatNoPageSends: a form body that is no form, and a
// maths box sent with a value no box sends, get the site's 400 page, and
// change nothing.
func TestBlogFormsRefuseWhatNoPageSends(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	for _, target := range []string{
		"/blogs", blogPath(uma.blog.PublicID, "/settings"), blogPath(uma.blog.PublicID, "/css"),
		blogPath(uma.blog.PublicID, "/delete"),
	} {
		w := p.do(request{method: http.MethodPost, target: target, body: "%zz", cookies: []*http.Cookie{uma.cookie}})
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST %s with a body that is no form = %d, want 400", target, w.Code)
		}
	}
	w := p.post(blogPath(uma.blog.PublicID, "/settings"), with(settingsForm(), "maths", "yes"), uma.cookie)
	if w.Code != http.StatusBadRequest {
		t.Errorf("POST settings with the maths box sent as yes = %d, want 400", w.Code)
	}
	if b, err := p.blogs.Get(t.Context(), p.session(uma.cookie), uma.blog.PublicID); err != nil ||
		b.Blog.Settings.Title.String() != "uma" {
		t.Errorf("a refused form changed the blog: %v, %v", b.Blog.Settings.Title, err)
	}
}

// TestPreviewStoreFailureAnswers500: a writer's preview, and a share
// link's, whose database fails answer with the server error page and 500, logged.
func TestPreviewStoreFailureAnswers500(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("x"), app.HowSave)
	shared := p.share(uma, id)
	p.exec(hide("working_renders"))
	w := p.do(request{target: previewPath(id), cookies: []*http.Cookie{uma.cookie}})
	if w.Code != http.StatusInternalServerError || heading(t, parse(t, w)) != msg.ServerErrorTitle(msg.English) {
		t.Errorf("the preview with its database failing = %d, want 500 with the server error page", w.Code)
	}
	w = p.do(request{target: shared})
	if w.Code != http.StatusInternalServerError || heading(t, parse(t, w)) != msg.ServerErrorTitle(msg.English) {
		t.Errorf("the shared preview with its database failing = %d, want 500 with the server error page", w.Code)
	}
	if !loggedError(p) {
		t.Error("the failure was not logged as an error")
	}
}

// TestUnlistedChoiceSaysItIsNotIndexed: the settings page's unlisted
// choice says that search engines are asked not to index the blog.
func TestUnlistedChoiceSaysItIsNotIndexed(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page(blogPath(uma.blog.PublicID, "/settings"), http.StatusOK, uma.cookie)
	want := "Unlisted: anyone with the link, and the site's admins, can read it. It isn't listed, and search engines are asked not to index it."
	if msg.VisibilityUnlisted(l) != want {
		t.Errorf("the unlisted choice says %q, want %q", msg.VisibilityUnlisted(l), want)
	}
	if got := text(one(t, labelsFor(doc, "visibility-unlisted"), "the unlisted choice's label")); got != want {
		t.Errorf("the unlisted choice is labelled %q, want %q", got, want)
	}
}

// labelsFor returns the labels of doc for the field id.
func labelsFor(doc *html.Node, id string) []*html.Node {
	var out []*html.Node
	for _, n := range all(doc, "label") {
		if attrOr(n, "for") == id {
			out = append(out, n)
		}
	}
	return out
}

// TestBlogSettingsShowsFeedChoice: the settings page offers what feeds
// hold as two radio buttons, under their legend, with the hint, the saved
// choice checked: whole posts for a new blog, and excerpts once saved so.
// A value neither button sends is the site's 400 page, as for the other
// choices.
func TestBlogSettingsShowsFeedChoice(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	settings := blogPath(uma.blog.PublicID, "/settings")
	_, doc := p.page(settings, http.StatusOK, uma.cookie)
	for id, label := range map[string]string{"feed-full": msg.FeedContentFull(l), "feed-excerpt": msg.FeedContentExcerpt(l)} {
		f := field(t, doc, id)
		if attrOr(f, "type") != "radio" || attrOr(f, "name") != "feed" {
			t.Errorf("%s is not a radio button of feed", id)
		}
		if got := text(one(t, labelsFor(doc, id), id+"'s label")); got != label {
			t.Errorf("%s is labelled %q, want %q", id, got, label)
		}
	}
	if !checked(t, doc, "feed-full") || checked(t, doc, "feed-excerpt") {
		t.Error("a new blog's feeds do not hold whole posts")
	}
	page := text(doc)
	for _, want := range []string{msg.FeedContentLabel(l), msg.FeedContentHint(l)} {
		if !strings.Contains(page, want) {
			t.Errorf("the settings page does not say %q", want)
		}
	}
	if d := attrOr(field(t, doc, "feed-full"), "aria-describedby"); d != "feed-hint" {
		t.Errorf("the feed choice is described by %q, want its hint", d)
	}
	if w := p.post(settings, settingsForm(), uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST settings = %d, want 200", w.Code)
	}
	_, doc = p.page(settings, http.StatusOK, uma.cookie)
	if checked(t, doc, "feed-full") || !checked(t, doc, "feed-excerpt") {
		t.Error("the feeds saved as excerpts do not show so")
	}
	w := p.post(settings, with(settingsForm(), "feed", "summary"), uma.cookie)
	if w.Code != http.StatusBadRequest {
		t.Errorf("POST settings with a feed choice of summary = %d, want 400", w.Code)
	}
}
