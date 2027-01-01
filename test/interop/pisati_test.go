// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/test/interop"
)

// pisatiBase is the address of the lab's Pisati, as its base URL says.
const pisatiBase = "https://" + interop.PisatiHost

// ownerName is the name of the account the setup page makes the owner,
// which is also the name of the blog its set-up makes.
const ownerName = "olive"

// What the site's pages show, as templ writes them: the key of the TOTP
// set-up, each blog in the list of the account's blogs by its public ID
// and name, a post's pad or preview a new post sends the browser to, the
// version a post's pad holds, a page's link to its ActivityPub document,
// and the counts under a post.
var (
	keyShown     = regexp.MustCompile(`(?s)<dl class="totp-key">.*?<code>([A-Z2-7]+)</code>`)
	blogListed   = regexp.MustCompile(`<p id="blog-([a-z2-7]{26})"><strong>[^<]*</strong> \(([a-z0-9-]+)\)</p>`)
	postAt       = regexp.MustCompile(`\A/posts/([a-z2-7]{26})/(?:edit|preview)\z`)
	versionShown = regexp.MustCompile(`name="version" value="([^"]+)"`)
	documentLink = regexp.MustCompile(`<link rel="alternate" type="application/activity\+json" href="([^"]+)"`)
	likesShown   = regexp.MustCompile(`<span class="reactions-likes">([^<]*)</span>`)
	boostsShown  = regexp.MustCompile(`<span class="reactions-boosts">([^<]*)</span>`)
	reportListed = regexp.MustCompile(`href="(/admin/reports/[a-z2-7]{26})"`)
)

// writer is the owner of the lab's Pisati, signed in in a browser of its
// own: a client that keeps the site's cookies and posts each form as the
// site's own page does.
type writer struct {
	lab *interop.Lab
	c   *http.Client
}

// setUpWriter walks a new browser through the setup page, with the lab's
// setup token, which makes ownerName the owner, and through its
// enrolment, with a password and an authenticator app.
func setUpWriter(t *testing.T, lab *interop.Lab) *writer {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := lab.Client(interop.PisatiHost)
	c.Jar = jar
	w := &writer{lab: lab, c: c}
	w.page(t, "/setup")
	w.sends(t, "/setup", url.Values{"token": {lab.SetupToken()}, "username": {ownerName}}, "/enrol")
	w.page(t, "/enrol")
	password := "a writer of the lab, " + rand.Text()
	form := url.Values{}
	form.Set("password", password)
	form.Set("password-again", password)
	w.sends(t, "/enrol/password", form, "/enrol/totp")
	m := keyShown.FindSubmatch(w.page(t, "/enrol/totp"))
	if m == nil {
		t.Fatal("the TOTP page shows no key")
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(string(m[1]))
	if err != nil {
		t.Fatalf("the TOTP page's key is not base32: %v", err)
	}
	w.sends(t, "/enrol/totp", url.Values{"code": {totp(key, time.Now())}}, "/enrol/recovery-codes")
	w.page(t, "/enrol/recovery-codes")
	w.sends(t, "/enrol/recovery-codes", url.Values{"saved": {"yes"}}, "/account")
	return w
}

// totp returns the code of the step now is in: a step of 30 seconds and 6
// digits (RFC 6238). The site takes the code of its step and of the one
// before, so a code stays good for one step at least after it is made.
func totp(key []byte, now time.Time) string {
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(now.Unix()/30))) //nolint:gosec // G115: a step since 1970 is never negative
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fff_ffff)%1_000_000)
}

// do sends method to path, with form as the site's own page posts it.
func (w *writer) do(t *testing.T, method, path string, form url.Values) answer {
	t.Helper()
	return w.doIn(t.Context(), t, method, path, form)
}

// doIn is do, in ctx.
func (w *writer) doIn(ctx context.Context, t *testing.T, method, path string, form url.Values) answer {
	t.Helper()
	a, err := w.send(ctx, method, path, form)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// send sends method to path, with form as the site's own page posts it,
// and returns the answer, or why there was none.
func (w *writer) send(ctx context.Context, method, path string, form url.Values) (answer, error) {
	var (
		header = http.Header{}
		kind   string
		body   = formBody(form)
	)
	if method == http.MethodPost {
		header.Set("Origin", pisatiBase)
		header.Set("Sec-Fetch-Site", "same-origin")
		kind = "application/x-www-form-urlencoded"
	} else {
		body = nil
	}
	return exchange(ctx, w.c, method, pisatiBase+path, "", kind, body, header)
}

// page returns the body of the page at path, which must answer 200.
func (w *writer) page(t *testing.T, path string) []byte {
	t.Helper()
	return w.pageIn(t.Context(), t, path)
}

// pageIn is page, in ctx.
func (w *writer) pageIn(ctx context.Context, t *testing.T, path string) []byte {
	t.Helper()
	body, err := w.pageAt(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// pageAt returns the body of the page at path, or an error when it does
// not answer 200.
func (w *writer) pageAt(ctx context.Context, path string) ([]byte, error) {
	a, err := w.send(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if a.status != http.StatusOK {
		return nil, answered(a.status, "GET %s answered %d, sending to %q: %s", path, a.status, a.location(), clip(a.body))
	}
	return a.body, nil
}

// sends posts form to path, which must answer 303 to where, and returns
// the answer.
func (w *writer) sends(t *testing.T, path string, form url.Values, where string) answer {
	t.Helper()
	a := w.do(t, http.MethodPost, path, form)
	if a.status != http.StatusSeeOther || (where != "" && a.location() != where) {
		t.Fatalf("POST %s answered %d, sending to %q, want 303 to %q: %s", path, a.status, a.location(), where, clip(a.body))
	}
	return a
}

// clip returns the start of a page, for a failure's message.
func clip(b []byte) string {
	s := string(b)
	if i := strings.Index(s, "<main"); i >= 0 {
		s = s[i:]
	}
	if len(s) > 1500 {
		s = s[:1500] + "..."
	}
	return s
}

// cliWithin bounds one run of pisati's command line.
const cliWithin = time.Minute

// cli runs pisati's command line with args in the running site's
// container. It runs also in a cleanup, once t's context is done.
func (w *writer) cli(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), cliWithin)
	defer cancel()
	if _, err := w.lab.Exec(ctx, "pisati", append([]string{"/usr/local/bin/pisati"}, args...)...); err != nil {
		t.Fatalf("pisati %s: %v", strings.Join(args, " "), err)
	}
}

// blog is one of the writer's blogs: its name and its public ID.
type blog struct {
	name, id string
}

// handle returns the blog's handle, without its leading @.
func (b blog) handle() string { return b.name + "@" + interop.PisatiHost }

// postURL returns the address of the blog's post at slug.
func (b blog) postURL(slug string) string { return pisatiBase + "/" + b.name + "/" + slug }

// blogNamed returns the writer's blog named name, from the list of its
// blogs.
func (w *writer) blogNamed(t *testing.T, name string) blog {
	t.Helper()
	for _, m := range blogListed.FindAllStringSubmatch(string(w.page(t, "/blogs")), -1) {
		if m[2] == name {
			return blog{name: name, id: m[1]}
		}
	}
	t.Fatalf("the list of the writer's blogs has no blog %s", name)
	return blog{}
}

// makeBlog makes a blog named name, and makes it public.
func (w *writer) makeBlog(t *testing.T, name string) blog {
	t.Helper()
	w.sends(t, "/blogs", url.Values{"blog-name": {name}}, "")
	b := w.blogNamed(t, name)
	w.setVisibility(t, b, "public")
	return b
}

// setVisibility sends the blog's settings with visibility, the others as
// a new blog has them.
func (w *writer) setVisibility(t *testing.T, b blog, visibility string) {
	t.Helper()
	w.setVisibilityIn(t.Context(), t, b, visibility)
}

// setVisibilityIn is setVisibility, in ctx.
func (w *writer) setVisibilityIn(ctx context.Context, t *testing.T, b blog, visibility string) {
	t.Helper()
	a := w.doIn(ctx, t, http.MethodPost, "/blogs/"+b.id+"/settings", url.Values{
		"title": {b.name}, "description": {""}, "visibility": {visibility}, "blog-password": {""},
		"format": {"blog"}, "lang": {"en"}, "dir": {"auto"}, "zone": {"UTC"}, "signature": {""},
		"accent": {"250"}, "width": {"medium"}, "scheme": {"system"}, "verification": {""}, "feed": {"full"},
	})
	if a.status != http.StatusOK || !strings.Contains(string(a.body), "Saved.") {
		t.Fatalf("the settings of %s, with visibility %s, answered %d: %s", b.name, visibility, a.status, clip(a.body))
	}
}

// post is a post the writer published: its public ID, its blog, its slug
// and the address of its ActivityPub object.
type post struct {
	id, slug, object string
	blog             blog
}

// url returns the address of the post's page.
func (p post) url() string { return p.blog.postURL(p.slug) }

// publish publishes a post on b, at slug, titled title ("" for none),
// with text, and returns it once its page is served.
func (w *writer) publish(t *testing.T, b blog, slug, title, text string) post {
	t.Helper()
	draft := make([]byte, 16)
	if _, err := rand.Read(draft); err != nil {
		t.Fatal(err)
	}
	a := w.sends(t, "/blogs/"+b.id+"/write", url.Values{
		"post-title": {title}, "text": {text}, "kind": {"post"}, "font": {"serif"}, "lang": {"en"},
		"dir": {"auto"}, "draft": {hex.EncodeToString(draft)}, "do": {"publish"}, "slug": {slug},
	}, "")
	m := postAt.FindStringSubmatch(a.location())
	if m == nil {
		t.Fatalf("publishing %s sent the browser to %q, not a post's pad", slug, a.location())
	}
	p := post{id: m[1], slug: slug, blog: b}
	p.object = w.objectOf(t, p)
	return p
}

// objectOf returns the address of p's ActivityPub object, as its page
// links to it.
func (w *writer) objectOf(t *testing.T, p post) string {
	t.Helper()
	page, err := w.reading(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	m := documentLink.FindSubmatch(page)
	if m == nil {
		t.Fatalf("the page of %s links to no ActivityPub document", p.url())
	}
	return html.UnescapeString(string(m[1]))
}

// reading returns p's page, as a reader with no cookie gets it.
func (w *writer) reading(ctx context.Context, p post) ([]byte, error) {
	a, err := exchange(ctx, w.lab.Client(interop.PisatiHost), http.MethodGet, p.url(), "", "", nil, nil)
	if err != nil {
		return nil, err
	}
	if a.status != http.StatusOK {
		return nil, answered(a.status, "GET %s answered %d", p.url(), a.status)
	}
	return a.body, nil
}

// counts returns the likes and the boosts p's page shows, "" for none.
func (w *writer) counts(ctx context.Context, p post) (likes, boosts string, err error) {
	page, err := w.reading(ctx, p)
	if err != nil {
		return "", "", err
	}
	if m := likesShown.FindSubmatch(page); m != nil {
		likes = string(m[1])
	}
	if m := boostsShown.FindSubmatch(page); m != nil {
		boosts = string(m[1])
	}
	return likes, boosts, nil
}

// edit publishes p again with title and text, as its pad sends a change
// to a published post.
func (w *writer) edit(t *testing.T, p post, title, text string) {
	t.Helper()
	m := versionShown.FindSubmatch(w.page(t, "/posts/"+p.id+"/edit"))
	if m == nil {
		t.Fatalf("the pad of %s holds no version", p.slug)
	}
	w.sends(t, "/posts/"+p.id, url.Values{
		"version": {html.UnescapeString(string(m[1]))}, "post-title": {title}, "text": {text}, "blog": {p.blog.id},
		"kind": {"post"}, "font": {"serif"}, "lang": {"en"}, "dir": {"auto"}, "slug": {p.slug}, "do": {"publish"},
	}, "")
}

// deletePost deletes p from its delete page.
func (w *writer) deletePost(t *testing.T, p post) {
	t.Helper()
	w.page(t, "/posts/"+p.id+"/delete")
	a := w.do(t, http.MethodPost, "/posts/"+p.id+"/delete", url.Values{"blog": {p.blog.id}})
	if a.status != http.StatusOK || !strings.Contains(string(a.body), "The post is deleted.") {
		t.Fatalf("deleting %s answered %d: %s", p.slug, a.status, clip(a.body))
	}
}

// deleteBlog deletes b from its delete page, typing its name.
func (w *writer) deleteBlog(t *testing.T, b blog) {
	t.Helper()
	w.deleteBlogIn(t.Context(), t, b)
}

// deleteBlogIn is deleteBlog, in ctx.
func (w *writer) deleteBlogIn(ctx context.Context, t *testing.T, b blog) {
	t.Helper()
	w.pageIn(ctx, t, "/blogs/"+b.id+"/delete")
	a := w.doIn(ctx, t, http.MethodPost, "/blogs/"+b.id+"/delete", url.Values{"blog-name": {b.name}})
	if a.status != http.StatusOK && a.status != http.StatusSeeOther {
		t.Fatalf("deleting %s answered %d: %s", b.name, a.status, clip(a.body))
	}
}

// followerRow matches a row of the followers page, its handle and the
// addresses its Remove and Block forms post to.
var followerRow = regexp.MustCompile(`(?s)<tr><th scope="row"><bdi>([^<]+)</bdi></th>.*?` +
	`<form method="post" action="([^"]+/remove)">.*?<form method="post" action="([^"]+/block)">`)

// blockedRow matches a blocked account of the followers page, its handle
// and the address its Unblock form posts to.
var blockedRow = regexp.MustCompile(`(?s)<li><bdi>([^<]+)</bdi>\s*<form method="post" action="([^"]+/unblock)">`)

// followers returns the handles the followers page of b lists, each with
// the addresses of its Remove and Block forms.
func (w *writer) followers(t *testing.T, b blog) map[string][2]string {
	t.Helper()
	rows, err := w.followersAt(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// followersAt is followers, in ctx, and returns why it could not read the
// page.
func (w *writer) followersAt(ctx context.Context, b blog) (map[string][2]string, error) {
	page, err := w.pageAt(ctx, "/blogs/"+b.id+"/followers")
	if err != nil {
		return nil, err
	}
	rows := map[string][2]string{}
	for _, m := range followerRow.FindAllStringSubmatch(string(page), -1) {
		rows[html.UnescapeString(m[1])] = [2]string{html.UnescapeString(m[2]), html.UnescapeString(m[3])}
	}
	return rows, nil
}

// blocked returns the handles b blocks, each with the address of its
// Unblock form.
func (w *writer) blocked(t *testing.T, b blog) map[string]string {
	t.Helper()
	rows := map[string]string{}
	for _, m := range blockedRow.FindAllStringSubmatch(string(w.page(t, "/blogs/"+b.id+"/followers")), -1) {
		rows[html.UnescapeString(m[1])] = html.UnescapeString(m[2])
	}
	return rows
}

// reportWith returns the page of the open report, among those the admin's
// list shows, whose text holds comment, or says by notYet that there is
// none yet.
func (w *writer) reportWith(ctx context.Context, comment string) ([]byte, error) {
	list, err := w.pageAt(ctx, "/admin/reports")
	if err != nil {
		return nil, err
	}
	for _, m := range reportListed.FindAllSubmatch(list, -1) {
		page, err := w.pageAt(ctx, string(m[1]))
		if err != nil {
			return nil, err
		}
		if strings.Contains(html.UnescapeString(string(page)), comment) {
			return page, nil
		}
	}
	return nil, notYet("the list of reports holds none with %q", comment)
}
