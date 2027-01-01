// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// blogWriter is an account the tests write as: its account, its full
// session's cookie, and its first blog, named after it.
type blogWriter struct {
	acct   account.Account
	cookie *http.Cookie
	blog   blog.Blog
}

// writer makes the active account name, of role r, signed in with a
// passkey, and its first blog.
func (p *pisati) writer(name string, r account.Role) blogWriter {
	p.t.Helper()
	a := p.account(name, r)
	bw := blogWriter{acct: a, cookie: p.signIn(a, auth.MethodPasskey, firefoxOnMac)}
	b, err := p.blogs.Make(p.t.Context(), p.session(bw.cookie), name)
	if err != nil {
		p.t.Fatalf("Make(%s): %v", name, err)
	}
	bw.blog = b
	return bw
}

// session returns the live session the cookie c names.
func (p *pisati) session(c *http.Cookie) app.Session {
	p.t.Helper()
	tok, ok := auth.ParseToken(c.Value)
	if !ok {
		p.t.Fatalf("the cookie %s holds no token", c.Name)
	}
	s, live, err := p.sessions.Load(p.t.Context(), tok)
	if err != nil || !live {
		p.t.Fatalf("Load: %t, %v", live, err)
	}
	return s
}

// newPost makes a post in bw's blog from e, saved as h.
func (p *pisati) newPost(bw blogWriter, e app.Edit, h app.How) account.PublicID {
	p.t.Helper()
	var key app.CreateKey
	if _, err := rand.Read(key[:]); err != nil {
		p.t.Fatal(err)
	}
	made, err := p.posts.Create(p.t.Context(), p.session(bw.cookie), bw.blog.PublicID, key, e, h)
	id, res := made.ID, made.Result
	if err != nil {
		p.t.Fatalf("Create: %v", err)
	}
	if _, ok := res.(*app.Saved); !ok {
		p.t.Fatalf("Create = %#v, want *app.Saved", res)
	}
	return id
}

// edit is an Edit of a post in English with the text s.
func edit(s string) app.Edit {
	return app.Edit{Date: post.NoDate{}, Text: s, Lang: "en"}
}

// previewPath is the address of the writer's preview of the post id.
func previewPath(id account.PublicID) string {
	return "/posts/" + id.String() + "/preview"
}

// share makes a share link of the post id for bw and returns its path.
func (p *pisati) share(bw blogWriter, id account.PublicID) string {
	p.t.Helper()
	issued, err := p.shares.Make(p.t.Context(), p.session(bw.cookie), id)
	if err != nil {
		p.t.Fatalf("Make: %v", err)
	}
	return "/share/" + issued.Token.Reveal()
}

// previewCSP is the policy of a preview over https, with the parts the
// post widens as given: it runs no script, and names no nonce.
func previewCSP(font, media, frame, attr string) string {
	return "default-src 'none'; script-src 'none'; style-src 'self'; img-src 'self' https:; font-src 'self'" +
		font + "; connect-src 'self'" + media + frame +
		"; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'" + attr +
		"; report-uri /_/csp-report; report-to csp; upgrade-insecure-requests"
}

// stagePermissions is every response's Permissions-Policy when no page
// delegates a feature.
const stagePermissions = "accelerometer=(), autoplay=(), camera=(), cross-origin-isolated=(), display-capture=(), " +
	"encrypted-media=(), fullscreen=(), geolocation=(), gyroscope=(), keyboard-map=(), magnetometer=(), " +
	"microphone=(), midi=(), payment=(), picture-in-picture=(), publickey-credentials-create=(self), " +
	"publickey-credentials-get=(self), screen-wake-lock=(), sync-xhr=(self), usb=(), web-share=(), " +
	"xr-spatial-tracking=(), clipboard-read=(), clipboard-write=(), gamepad=(), hid=(), " +
	"idle-detection=(), interest-cohort=(), serial=(), unload=(), local-fonts=(self), bluetooth=(), " +
	"compute-pressure=()"

// delegatedTo is stagePermissions with the frame features delegated to
// origin alone.
func delegatedTo(origin string) string {
	p := stagePermissions
	for _, f := range []string{"encrypted-media", "fullscreen", "picture-in-picture"} {
		p = strings.Replace(p, f+"=()", f+`=("`+origin+`")`, 1)
	}
	return p
}

// wantBlogPage fails the test unless w is a blog page, as every one is
// sent: 200, no cache keeps it, no search engine indexes it, and it is
// not cross-origin isolated.
func wantBlogPage(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d, want 200; body:\n%s", what, w.Code, w.Body)
	}
	wantCache(t, w, noStore, what)
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("%s: X-Robots-Tag %q, want noindex, nofollow", what, got)
	}
	if got := w.Header().Values("Cross-Origin-Embedder-Policy"); len(got) != 0 {
		t.Errorf("%s: Cross-Origin-Embedder-Policy %q, want none", what, got)
	}
}

func TestPreviewHeaders(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	tess := p.writer("tess", account.RoleTrusted)
	mia := p.writer("mia", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, mia.blog.PublicID.String())
	fay := p.writer("fay", account.RoleTrusted)
	if err := p.blogs.SaveCSS(t.Context(), p.session(fay.cookie), fay.blog.PublicID,
		`@font-face { font-family: Lora; src: url(https://fonts.example/lora.woff2) }`); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}

	tests := []struct {
		name   string
		writer blogWriter
		text   string
		csp    string
		perms  string
		maths  bool
	}{
		{
			name: "a plain post", writer: uma, text: "Hello, *world*.",
			csp: previewCSP("", "", "", ""), perms: stagePermissions,
		},
		{
			name: "a rich post", writer: tess,
			text: `<p style="color: red">Red.</p>` + "\n\n" + `<iframe src="https://video.example/v/1"></iframe>` + "\n\n" +
				`<video src="https://cdn.example/a.mp4"></video>`,
			csp:   previewCSP("", "; media-src https:", "; frame-src https:", "; style-src-attr 'unsafe-inline'"),
			perms: delegatedTo("https://video.example"),
		},
		{
			name: "a safe post with a Vimeo embed", writer: uma,
			text:  `<iframe src="https://player.vimeo.com/video/1" title="A film"></iframe>`,
			csp:   previewCSP("", "", "; frame-src https://player.vimeo.com", ""),
			perms: delegatedTo("https://player.vimeo.com"),
		},
		{
			name: "a blog whose CSS loads remote fonts", writer: fay, text: "Fonts.",
			csp: previewCSP(" https:", "", "", ""), perms: stagePermissions,
		},
		{
			name: "a safe post with media", writer: uma,
			text:  `<audio src="https://w.soundcloud.com/a.mp3" controls></audio>`,
			csp:   previewCSP("", "; media-src https://w.soundcloud.com", "", ""),
			perms: stagePermissions,
		},
		{
			name: "a rich post with styles and no frames", writer: tess, text: `<p style="color: red">Red.</p>`,
			csp:   previewCSP("", "", "", "; style-src-attr 'unsafe-inline'"),
			perms: stagePermissions,
		},
		{
			name: "a maths post", writer: mia, text: "Inline $x^2$ maths.",
			csp: previewCSP("", "", "", ""), perms: stagePermissions, maths: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := p.newPost(tt.writer, edit(tt.text), app.HowSave)
			w, doc := p.page(previewPath(id), http.StatusOK, tt.writer.cookie)
			wantBlogPage(t, w, tt.name)
			if got, want := w.Header().Get("Content-Security-Policy"), tt.csp; got != want {
				t.Errorf("Content-Security-Policy =\n%s\nwant\n%s", got, want)
			}
			if got := w.Header().Values("Permissions-Policy"); len(got) != 1 || got[0] != tt.perms {
				t.Errorf("Permissions-Policy =\n%q\nwant\n%q", got, tt.perms)
			}
			var maths []*html.Node
			for _, l := range all(doc, "link") {
				if href, _ := attr(l, "href"); strings.HasPrefix(href, "/static/maths/") {
					maths = append(maths, l)
				}
			}
			if !tt.maths {
				if len(maths) != 0 {
					t.Errorf("a post with no maths links the maths stylesheet")
				}
				return
			}
			link := one(t, maths, "the maths stylesheet")
			href, _ := attr(link, "href")
			integrity, _ := attr(link, "integrity")
			css := p.do(request{target: href})
			sum := sha512.Sum384(css.Body.Bytes())
			if css.Code != http.StatusOK || integrity != "sha384-"+base64.StdEncoding.EncodeToString(sum[:]) {
				t.Errorf("the maths stylesheet %s: %d, integrity %q, which is not its own", href, css.Code, integrity)
			}
			if !strings.Contains(w.Body.String(), `<span class="math-box"><math`) {
				t.Errorf("the maths post shows no drawn maths:\n%s", w.Body)
			}
		})
	}
}

// TestPreviewAfterDemotion: once a trusted writer is made a user, no
// preview or share view shows that writer's rich HTML, or allows style
// attributes, though no job has drawn the post again.
func TestPreviewAfterDemotion(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	tess := p.writer("tess", account.RoleTrusted)
	id := p.newPost(tess, edit(`<p style="color: red">Red.</p>`), app.HowSave)
	shared := p.share(tess, id)
	w, _ := p.page(previewPath(id), http.StatusOK, tess.cookie)
	if !strings.Contains(w.Body.String(), `style="color: red"`) ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "style-src-attr") {
		t.Fatalf("the trusted writer's preview has no style attribute, or no policy for one:\n%s", w.Body)
	}

	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, tess.acct.Username, account.RoleUser); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if n := p.count(`SELECT count(*) FROM river_job`); n != 0 {
		t.Fatalf("%d jobs ran or wait, want none: the test is of the pages before the job", n)
	}
	cookie := p.signIn(tess.acct, auth.MethodPasskey, firefoxOnMac)
	for what, req := range map[string]request{
		"the preview":    {target: previewPath(id), cookies: []*http.Cookie{cookie}},
		"the share view": {target: shared},
	} {
		w := p.do(req)
		wantBlogPage(t, w, what)
		if strings.Contains(w.Body.String(), "style=") {
			t.Errorf("%s after the demotion holds a style attribute:\n%s", what, w.Body)
		}
		if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "style-src-attr") {
			t.Errorf("%s after the demotion allows style attributes: %s", what, csp)
		}
	}
}

// deadSharePage is the dead share link's page as w answers it, which
// loads no script, so it holds no nonce, new for each response, to take
// out.
func deadSharePage(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	wantNoScript(t, w, "the dead share link's page")
	return w.Body.String()
}

// TestSharePageHidesToken: a share link's page is the draft, sent with
// no-referrer, no-store and noindex, and its token in no log record and
// nowhere in the page; a link that does not work answers 404 with the
// dead link's page, the same bytes whatever the reason.
func TestSharePageHidesToken(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("A draft to share."), app.HowSave)
	path := p.share(uma, id)
	token := strings.TrimPrefix(path, "/share/")

	w, doc := p.page(path, http.StatusOK)
	wantBlogPage(t, w, "the share page")
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the share page's Referrer-Policy is %q, want no-referrer", got)
	}
	if strings.Contains(w.Body.String(), token) {
		t.Errorf("the share page holds its token:\n%s", w.Body)
	}
	if bar := text(one(t, byAttr(doc, "div", "class", "preview-bar"), "the preview bar")); !strings.Contains(bar,
		msg.PreviewShared(msg.English)) || strings.Contains(bar, msg.BackToEditing(msg.English)) {
		t.Errorf("the share page's bar says %q, want the shared draft's words and no link to the pad", bar)
	}
	if !strings.Contains(w.Body.String(), "A draft to share.") {
		t.Errorf("the share page does not show the draft:\n%s", w.Body)
	}
	for _, rec := range p.records() {
		for k, v := range rec {
			if s, ok := v.(string); ok && strings.Contains(s, token) {
				t.Errorf("a log record's %s holds the token: %v", k, rec)
			}
		}
	}

	l := msg.English
	var dead []string
	answer := func(what, target string) {
		t.Helper()
		w, doc := p.page(target, http.StatusNotFound)
		wantCache(t, w, noStore, what)
		if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy %q, want no-referrer", what, got)
		}
		if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.DeadLinkTitle(l) ||
			!strings.Contains(w.Body.String(), msg.ShareDeadBody(l)) {
			t.Errorf("%s: heading %q, want the dead link's page", what, h)
		}
		dead = append(dead, deadSharePage(t, w))
	}
	answer("a token of no form", "/share/not-a-token")
	answer("a token no link has", "/share/"+aToken)
	other := p.newPost(uma, edit("Withdrawn."), app.HowSave)
	withdrawn := p.share(uma, other)
	if err := p.shares.Withdraw(t.Context(), p.session(uma.cookie), other); err != nil {
		t.Fatal(err)
	}
	answer("a withdrawn link", withdrawn)
	published := p.newPost(uma, edit("Soon public."), app.HowSave)
	publishedPath := p.share(uma, published)
	if _, err := p.posts.Save(t.Context(), p.session(uma.cookie), published, 1, edit("Public."), app.HowPublish); err != nil {
		t.Fatal(err)
	}
	answer("a link of a post since published", publishedPath)
	vic := p.writer("vic", account.RoleUser)
	suspendedPath := p.share(vic, p.newPost(vic, edit("Held back."), app.HowSave))
	p.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(vic.blog.ID))
	answer("a link of a suspended blog's draft", suspendedPath)
	clock.set(clock.now().Add(post.ShareLifetime))
	answer("an expired link", path)
	for i, d := range dead[1:] {
		if d != dead[0] {
			t.Errorf("dead answer %d differs from the first:\n%s\nwant\n%s", i+1, d, dead[0])
		}
	}
}

// attrOr returns n's attribute key, or "" when it has none.
func attrOr(n *html.Node, key string) string {
	v, _ := attr(n, key)
	return v
}

// cssLink returns the href of the blog CSS link in doc, and whether it
// has one.
func cssLink(doc *html.Node) (string, bool) {
	for _, l := range all(doc, "link") {
		if href, _ := attr(l, "href"); strings.HasPrefix(href, "/_/blog-css/") {
			return href, true
		}
	}
	return "", false
}

func TestBlogCSSFile(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	if err := p.blogs.SaveCSS(t.Context(), p.session(uma.cookie), uma.blog.PublicID, "p { color: oklch(50% 0.1 30) }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	id := p.newPost(uma, edit("Styled."), app.HowSave)
	_, doc := p.page(previewPath(id), http.StatusOK, uma.cookie)
	href, ok := cssLink(doc)
	if !ok {
		t.Fatal("the preview links no blog CSS")
	}
	// The link checks what it loads: sha256- and the SHA-256 of the
	// file's bytes, in base64.
	served := p.do(request{target: href}).Body.Bytes()
	sum := sha256.Sum256(served)
	for _, l := range all(doc, "link") {
		if h, _ := attr(l, "href"); h == href {
			if got, want := attrOr(l, "integrity"), "sha256-"+base64.StdEncoding.EncodeToString(sum[:]); got != want {
				t.Errorf("the blog CSS link's integrity is %q, want %q", got, want)
			}
		}
	}
	// Anyone may fetch it, signed in or not, the blog's writer or not.
	for _, cookies := range [][]*http.Cookie{nil, {uma.cookie}, {p.writer("vic", account.RoleUser).cookie}} {
		w := p.do(request{target: href, cookies: cookies})
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d, want 200", href, w.Code)
		}
		h := w.Header()
		if h.Get("Content-Type") != "text/css; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: Content-Type %q, X-Content-Type-Options %q", href, h.Get("Content-Type"),
				h.Get("X-Content-Type-Options"))
		}
		wantCache(t, w, "public, max-age=31536000, immutable", "the blog CSS file")
		if body := w.Body.String(); !strings.HasPrefix(body, ".blog-area{--accent-hue:250}@layer custom{") ||
			!strings.Contains(body, ".blog-area p{") {
			t.Errorf("GET %s = %q, want the hue's rule, then the rewritten CSS", href, body)
		}
	}
	for _, target := range []string{
		"/_/blog-css/" + strings.Repeat("0", 64) + ".css", "/_/blog-css/" + strings.Repeat("0", 64),
		strings.TrimSuffix(href, ".css"), "/_/blog-css/x.css",
	} {
		wantNotFoundPage(t, p, target)
	}
}

// TestSuspendedCSSNotFound: a suspended blog's CSS file answers as a
// file no blog has, unless a blog that is not suspended has the same
// bytes, and so the same file; and it still does once that blog's file
// is rewritten for less trust, and so moves to another name.
func TestSuspendedCSSNotFound(t *testing.T) {
	t.Parallel()

	missing := "/_/blog-css/" + strings.Repeat("0", 64) + ".css"
	wantMissing := func(t *testing.T, p *pisati, what, href string) {
		t.Helper()
		// asNemo makes each path the same, as the 404 page names it.
		sameAnswer(t, "GET "+href+" "+what, asNemo(p.do(request{target: href}), strings.TrimPrefix(href, "/")),
			asNemo(p.do(request{target: missing}), strings.TrimPrefix(missing, "/")))
	}

	p := newPisati(t, options{})
	href, _ := sharedCSS(t, p, account.RoleUser, "p { color: oklch(50% 0.1 30) }")
	p.exec(`UPDATE blogs SET standing = 'suspended' WHERE name = 'uma'`)
	if w := p.do(request{target: href}); w.Code != http.StatusOK {
		t.Errorf("GET %s with one of its two blogs suspended: %d, want 200", href, w.Code)
	}
	p.exec(`UPDATE blogs SET standing = 'suspended' WHERE name = 'vic'`)
	wantMissing(t, p, "with every blog of it suspended", href)

	// vic's file, rewritten for a user as it is asked for, leaves the
	// name to uma's alone.
	rich := newPisati(t, options{})
	href, vic := sharedCSS(t, rich, account.RoleTrusted,
		`@font-face { font-family: Lora; src: url(https://fonts.example/lora.woff2) }`)
	rich.exec(`UPDATE blogs SET standing = 'suspended' WHERE name = 'uma'`)
	if err := rich.accounts.SetRole(t.Context(), app.ByOperator{}, vic.acct.Username, account.RoleUser); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	wantMissing(t, rich, "once the other blog's file is rewritten", href)
}

// sharedCSS gives two writers, uma and vic, of role r, blogs with the CSS
// css, and returns the one file they share, failing the test unless they
// share one, and vic.
func sharedCSS(t *testing.T, p *pisati, r account.Role, css string) (string, blogWriter) {
	t.Helper()
	var hrefs []string
	var last blogWriter
	for _, name := range []string{"uma", "vic"} {
		last = p.writer(name, r)
		if err := p.blogs.SaveCSS(t.Context(), p.session(last.cookie), last.blog.PublicID, css); err != nil {
			t.Fatalf("SaveCSS: %v", err)
		}
		_, doc := p.page(previewPath(p.newPost(last, edit("Styled."), app.HowSave)), http.StatusOK, last.cookie)
		href, ok := cssLink(doc)
		if !ok {
			t.Fatal("the preview links no blog CSS")
		}
		hrefs = append(hrefs, href)
	}
	if hrefs[1] != hrefs[0] {
		t.Fatalf("two blogs of the same CSS link %s and %s, want one file", hrefs[0], hrefs[1])
	}
	return hrefs[0], last
}

// urlRef finds the url() references of a stylesheet.
var urlRef = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)

func TestMathsAssets(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	mia := p.writer("mia", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, mia.blog.PublicID.String())
	id := p.newPost(mia, edit(`$\mathscr{A}$`), app.HowSave)
	_, doc := p.page(previewPath(id), http.StatusOK, mia.cookie)
	var href string
	for _, l := range all(doc, "link") {
		if h, _ := attr(l, "href"); strings.HasPrefix(h, "/static/maths/") {
			href = h
		}
	}
	dir, file := filepath.Split(href)
	if file != "temml.css" || !regexp.MustCompile(`^/static/maths/[0-9a-f]{16}/$`).MatchString(dir) {
		t.Fatalf("the maths stylesheet is at %q, want /static/maths/<16 hex digits>/temml.css", href)
	}
	types := map[string]string{
		"temml.css": "text/css; charset=utf-8", "Temml.woff2": "font/woff2", "latinmodernmath.woff2": "font/woff2",
		"cancelto.svg": "image/svg+xml",
	}
	for name, ct := range types {
		w := p.do(request{target: dir + name})
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != ct || w.Body.Len() == 0 {
			t.Errorf("GET %s: %d, %q, %d bytes; want 200, %s", dir+name, w.Code, w.Header().Get("Content-Type"), w.Body.Len(), ct)
		}
		wantCache(t, w, "public, max-age=31536000, immutable", name)
	}
	css := p.do(request{target: href}).Body.String()
	refs := urlRef.FindAllStringSubmatch(css, -1)
	if len(refs) == 0 {
		t.Fatal("temml.css loads nothing")
	}
	for _, ref := range refs {
		name := strings.TrimPrefix(ref[1], "./")
		if _, ok := types[name]; !ok || strings.Contains(name, "/") {
			t.Errorf("temml.css loads %q, which is not a file of the same set", name)
		}
	}
	for _, target := range []string{"/static/maths/0000000000000000/temml.css", dir + "README-Latin-Modern-Math.txt", dir + "x.css"} {
		wantNotFoundPage(t, p, target)
	}
}

func TestBlogCSSAppliesOnlyToBlogPages(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Mine."), app.HowSave)
	for _, target := range []string{previewPath(id), p.share(uma, id)} {
		_, doc := p.page(target, http.StatusOK, uma.cookie)
		if _, ok := cssLink(doc); !ok {
			t.Errorf("%s links no blog CSS", target)
		}
	}
	for _, target := range []string{"/", "/account", "/account/invites", "/account/export", "/account/delete"} {
		w := p.do(request{target: target, cookies: []*http.Cookie{uma.cookie}})
		if strings.Contains(w.Body.String(), "/_/blog-css/") {
			t.Errorf("%s (%d) links the blog CSS", target, w.Code)
		}
	}
}

func TestSignatureRules(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	if err := p.blogs.SaveSettings(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.SettingsForm{
		Title: "Uma", Visibility: "unlisted", Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC",
		Signature: "Signed, *Uma*.", Accent: "250", Width: "medium", Scheme: "system",
		Feed: "full",
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	page := edit("A page.")
	page.Kind, page.Menu = post.KindPage, "1"
	for _, tc := range []struct {
		name  string
		e     app.Edit
		shown bool
	}{
		{"a post", edit("A post."), true},
		{"a page", page, false},
		{"a post without it", edit("A post.\n\n<!--nosig-->"), false},
	} {
		id := p.newPost(uma, tc.e, app.HowSave)
		_, doc := p.page(previewPath(id), http.StatusOK, uma.cookie)
		sigs := byAttr(doc, "div", "class", "post-signature")
		if shown := len(sigs) == 1 && strings.Contains(text(sigs[0]), "Signed, Uma."); shown != tc.shown {
			t.Errorf("%s: signature shown %t, want %t", tc.name, shown, tc.shown)
		}
	}
}

// promisedClasses is the plan's list of the classes blog CSS is promised,
// but chroma's token classes, which follow chroma's own names.
var promisedClasses = strings.Fields("blog-area blog-header blog-title blog-description blog-menu post " +
	"post-header post-title post-date post-body post-signature post-tags hashtag mention task done footnotes " +
	"footnote-ref footnote-backref chroma math-failed font-serif font-sans font-mono font-wrap font-code " +
	"post-list post-excerpt read-more paging paging-newer paging-older tag-heading archive archive-year " +
	"archive-list search-form search-input search-results search-result search-snippet post-nav " +
	"post-nav-previous post-nav-next")

func TestPromisedClassesExist(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	if got := web.PromisedClasses(); !slices.Equal(got, promisedClasses) {
		t.Errorf("PromisedClasses() =\n%q\nwant the plan's\n%q", got, promisedClasses)
	}
	found := map[string]bool{}
	note := func(doc *html.Node) {
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if c, ok := attr(n, "class"); ok {
				for f := range strings.FieldsSeq(c) {
					found[f] = true
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	if err := p.blogs.SaveSettings(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.SettingsForm{
		Title: "Uma", Description: "A *line*.", Visibility: "unlisted", Format: "blog", Lang: "en", Dir: "auto",
		Zone: "UTC", Signature: "Signed.", Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	page := app.Edit{Date: post.NoDate{}, Title: "About", Text: "About me.", Lang: "en", Kind: post.KindPage, Menu: "1"}
	p.newPost(uma, page, app.HowPublish)
	for _, f := range []render.Font{render.FontSerif, render.FontSans, render.FontMono, render.FontWrap, render.FontCode} {
		e := app.Edit{Date: post.NoDate{}, Title: "Titled", Text: "A #tag.", Lang: "en", Font: f}
		id := p.newPost(uma, e, app.HowPublish)
		_, doc := p.page(previewPath(id), http.StatusOK, uma.cookie)
		note(doc)
	}
	// A blog's own pages: a home of two pages, one post cut at its mark;
	// a tag; the archive; and a post of a novel, between two others.
	for i := range 11 {
		text := "Words about #rain."
		if i == 10 {
			text = "The start.\n\n<!--more-->\n\nThe rest."
		}
		p.newPost(uma, app.Edit{Title: "Post", Text: text, Lang: "en", Date: formDate(fmt.Sprintf("2026-01-%02dT10:00", i+1))},
			app.HowPublish)
	}
	novel := p.writer("nova", account.RoleUser)
	if err := p.blogs.SaveSettings(t.Context(), p.session(novel.cookie), novel.blog.PublicID, app.SettingsForm{
		Title: "Nova", Visibility: "public", Format: "novel", Lang: "en", Dir: "auto", Zone: "UTC", Accent: "250",
		Width: "medium", Scheme: "system", Feed: "full",
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	for i, slug := range []string{"one", "two", "three"} {
		p.newPost(novel, app.Edit{Title: slug, Text: "Text.", Slug: slug, Lang: "en", Date: formDate(fmt.Sprintf("2026-01-0%dT10:00", i+1))},
			app.HowPublish)
	}
	for _, target := range []string{"/uma/", "/uma/page/2", "/uma/tag/rain", "/uma/archive", "/nova/two", "/uma/search?q=rain"} {
		_, doc := p.page(target, http.StatusOK)
		note(doc)
	}
	golden := os.DirFS(filepath.Join("..", "core", "render", "testdata", "golden"))
	files, err := fs.Glob(golden, "*.golden")
	if err != nil || len(files) == 0 {
		t.Fatalf("the render's golden files: %v", err)
	}
	for _, f := range files {
		b, err := fs.ReadFile(golden, f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := html.Parse(strings.NewReader(string(b)))
		if err != nil {
			t.Fatal(err)
		}
		note(doc)
	}
	for _, c := range promisedClasses {
		if !found[c] {
			t.Errorf("the class %s is promised, but neither the blog layout nor the render's golden outputs use it", c)
		}
	}
}

// TestBlogAreaCarriesItsOwnLanguage: the blog's area takes its language,
// direction and width from the blog, and the scheme the blog chose only
// for a reader with no theme of their own; the post its own language and
// font.
func TestBlogAreaCarriesItsOwnLanguage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	if err := p.blogs.SaveSettings(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.SettingsForm{
		Title: "Uma", Visibility: "unlisted", Format: "blog", Lang: "fa", Dir: "rtl", Zone: "UTC", Accent: "33",
		Width: "wide", Scheme: "dark", Verification: "https://mastodon.example/@uma", Feed: "full",
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Text: "Hallo.", Lang: "de", Dir: render.DirLTR, Font: render.FontMono}, app.HowSave)
	_, doc := p.page(previewPath(id), http.StatusOK, uma.cookie)
	frame := one(t, byAttr(doc, "div", "class", "blog-frame"), "the frame")
	area := frame.FirstChild
	for area != nil && area.Type != html.ElementNode {
		area = area.NextSibling
	}
	if area == nil {
		t.Fatal("the frame holds no area")
	}
	for k, want := range map[string]string{"class": "blog-area width-wide", "lang": "fa", "dir": "rtl", "data-scheme": "dark"} {
		if got, _ := attr(area, k); got != want {
			t.Errorf("the area's %s is %q, want %q", k, got, want)
		}
	}
	article := one(t, all(doc, "article"), "the post")
	for k, want := range map[string]string{"class": "post font-mono", "lang": "de", "dir": "ltr"} {
		if got, _ := attr(article, k); got != want {
			t.Errorf("the post's %s is %q, want %q", k, got, want)
		}
	}
	me := byAttr(doc, "link", "rel", "me")
	if href, _ := attr(one(t, me, "the rel=me link"), "href"); href != "https://mastodon.example/@uma" {
		t.Errorf("the rel=me link goes to %q", href)
	}
	// A reader who chose a theme sees it, not the blog's.
	_, doc = p.page(previewPath(id), http.StatusOK, uma.cookie, requestCookie("pisati-theme", "light"))
	area = one(t, byAttr(doc, "div", "class", "blog-area width-wide"), "the area")
	if got, ok := attr(area, "data-scheme"); ok {
		t.Errorf("a reader with a theme gets the blog's data-scheme %q", got)
	}
	// The post has no heading, so every ID on the page is Pisati's own.
	var ids func(*html.Node)
	ids = func(n *html.Node) {
		if id, ok := attr(n, "id"); ok && strings.HasPrefix(id, "u-") {
			t.Errorf("the page's own element %s has the ID %q, which posts' IDs start with", n.Data, id)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			ids(c)
		}
	}
	ids(doc)
}

// wantNotFoundPage fails the test unless GET target answers 404 with the
// site's 404 page.
func wantNotFoundPage(t *testing.T, p *pisati, target string) {
	t.Helper()
	_, doc := p.page(target, http.StatusNotFound)
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.NotFoundTitle(msg.English) {
		t.Errorf("GET %s: the heading is %q, want the 404 page's", target, h)
	}
}

// TestPreviewCSSAfterDemotion: once a trusted writer is made a user, the
// next preview, before any job has run, links a CSS file rewritten for a
// user, allows no remote fonts, and shows the signature drawn for a user.
func TestPreviewCSSAfterDemotion(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	tess := p.writer("tess", account.RoleTrusted)
	sess := p.session(tess.cookie)
	if err := p.blogs.SaveCSS(t.Context(), sess, tess.blog.PublicID,
		`@font-face { font-family: Lora; src: url(https://fonts.example/lora.woff2) } `+
			`p { background-image: url(https://img.example/a.png) }`); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	if err := p.blogs.SaveSettings(t.Context(), sess, tess.blog.PublicID, app.SettingsForm{
		Title: "Tess", Visibility: "unlisted", Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC",
		Signature: `<span style="color: red">Signed.</span>`, Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	id := p.newPost(tess, edit("A post."), app.HowSave)
	look := func(cookie *http.Cookie) (string, string, string) {
		t.Helper()
		w, doc := p.page(previewPath(id), http.StatusOK, cookie)
		href, ok := cssLink(doc)
		if !ok {
			t.Fatal("the preview links no blog CSS")
		}
		css := p.do(request{target: href})
		if css.Code != http.StatusOK {
			t.Fatalf("GET %s, the CSS the preview links: %d", href, css.Code)
		}
		var sig strings.Builder
		for _, n := range byAttr(doc, "div", "class", "post-signature") {
			if err := html.Render(&sig, n); err != nil {
				t.Fatal(err)
			}
		}
		return css.Body.String(), w.Header().Get("Content-Security-Policy"), sig.String()
	}
	css, csp, sig := look(tess.cookie)
	if !strings.Contains(css, "url(") || !strings.Contains(csp, "font-src 'self' https:") || !strings.Contains(sig, "style=") {
		t.Fatalf("the trusted writer's preview: CSS %q, CSP %q, signature %q; want the rich forms", css, csp, sig)
	}

	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, tess.acct.Username, account.RoleUser); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if n := p.count(`SELECT count(*) FROM river_job`); n != 0 {
		t.Fatalf("%d jobs wait or ran, want none", n)
	}
	css, csp, sig = look(p.signIn(tess.acct, auth.MethodPasskey, firefoxOnMac))
	if strings.Contains(css, "url(") {
		t.Errorf("after the demotion the preview links CSS holding url(: %q", css)
	}
	if strings.Contains(csp, "font-src 'self' https:") {
		t.Errorf("after the demotion the preview allows remote fonts: %s", csp)
	}
	if strings.Contains(sig, "style=") || !strings.Contains(sig, "Signed.") {
		t.Errorf("after the demotion the signature is %q, want it drawn for a user", sig)
	}

	// Each check holds alone: a CSS file kept for more trust than its
	// writer has, beside fresh texts, and texts kept for more trust,
	// beside a fresh CSS file, are each made again before the page names
	// or shows them.
	cookie := p.signIn(tess.acct, auth.MethodPasskey, firefoxOnMac)
	rich := `@layer custom{@font-face{font-family:Lora;src:url(https://fonts.example/lora.woff2)}}`
	sum := sha256.Sum256([]byte(".blog-area{--accent-hue:250}" + rich))
	p.exec(`UPDATE blog_css SET rewritten = ?, hash = ?, remote_fonts = 1, rewritten_role = 'trusted'`, rich,
		hex.EncodeToString(sum[:]))
	css, csp, _ = look(cookie)
	if strings.Contains(css, "url(") || strings.Contains(csp, "font-src 'self' https:") {
		t.Errorf("a CSS file kept for a trusted writer is served to a user's page: CSS %q, CSP %s", css, csp)
	}
	p.exec(`UPDATE blogs SET signature_html = '<p><span style="color: red">Signed.</span></p>', rendered_role = 'trusted'`)
	if _, _, sig = look(cookie); strings.Contains(sig, "style=") {
		t.Errorf("a signature kept for a trusted writer is shown on a user's page: %q", sig)
	}
}

// TestPreviewAndShareLimited: the writer's previews and a share link's
// views each pass a limiter of their own, which answers 429 once its
// burst is spent.
func TestPreviewAndShareLimited(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{clock: func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Limited."), app.HowSave)
	shared := p.share(uma, id)
	for what, tc := range map[string]struct {
		req   request
		burst int
	}{
		"the preview":    {request{target: previewPath(id), cookies: []*http.Cookie{uma.cookie}}, 20},
		"the share view": {request{target: shared}, 30},
	} {
		for i := range tc.burst {
			if w := p.do(tc.req); w.Code != http.StatusOK {
				t.Fatalf("%s, request %d of its burst: %d, want 200", what, i+1, w.Code)
			}
		}
		if w := p.do(tc.req); w.Code != http.StatusTooManyRequests {
			t.Errorf("%s past its burst: %d, want 429", what, w.Code)
		}
	}
}

// TestPreviewShowsTheDateAsThePostPage: the writer's preview of a post,
// and the share page of a draft of the same date, show its date and time
// in the blog's zone, in the same words and with the same datetime
// attribute as the post's own page.
func TestPreviewShowsTheDateAsThePostPage(t *testing.T) {
	t.Parallel()

	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Zone = "Australia/Sydney" })
	id := p.publish(uma, "hello", app.Edit{Title: "Hello", Text: "Text.", Date: formDate("2026-11-26T14:05")})
	at := time.Date(2026, time.November, 26, 14, 5, 0, 0, sydney)

	draft := p.newPost(uma, app.Edit{Title: "Draft", Text: "Text.", Lang: "en", Date: formDate("2026-11-26T14:05")}, app.HowSave)

	_, page := p.page("/uma/hello", http.StatusOK)
	onPage := one(t, all(page, "time"), "the post page's date")
	want := msg.DateTimeIn(msg.English, at)
	if got := strings.TrimSpace(text(onPage)); got != want {
		t.Fatalf("the post page's date reads %q, want %q", got, want)
	}
	if got := attrOr(onPage, "datetime"); got != at.Format(time.RFC3339) {
		t.Fatalf("the post page's datetime is %q, want %q", got, at.Format(time.RFC3339))
	}
	for _, tc := range []struct {
		what, path string
		cookies    []*http.Cookie
	}{
		{"the preview", previewPath(id), []*http.Cookie{uma.cookie}},
		{"the share page", p.share(uma, draft), nil},
	} {
		_, doc := p.page(tc.path, http.StatusOK, tc.cookies...)
		shown := one(t, all(doc, "time"), tc.what+"'s date")
		if got := strings.TrimSpace(text(shown)); got != want {
			t.Errorf("%s's date reads %q, want %q, as the post page's", tc.what, got, want)
		}
		if got := attrOr(shown, "datetime"); got != attrOr(onPage, "datetime") {
			t.Errorf("%s's datetime is %q, want the post page's %q", tc.what, got, attrOr(onPage, "datetime"))
		}
	}
}

// formDate returns the date app.FormDate reads from s, and panics on one
// it refuses: a test's own date is always one it reads.
func formDate(s string) post.DateGiven {
	d, err := app.FormDate(s)
	if err != nil {
		panic(err)
	}
	return d
}
