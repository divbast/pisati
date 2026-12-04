// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/a-h/templ"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/web/msg"
)

// The writer's preview of a post, by its public ID, and the pad it goes
// back to.
const (
	previewPattern = "/posts/{post}/preview"
	postValue      = "post"
)

// padPath returns the address of the pad of the post id.
func padPath(id account.PublicID) string {
	return "/posts/" + id.String() + "/edit"
}

// storedHTML writes h, HTML a render made and app stored, as it is. It is
// the one place a page writes HTML it did not escape itself: every
// StoredHTML app returns has passed the serve-time checks (app.Fresh,
// app.FreshBlogTexts) before it reaches a page.
func storedHTML(h app.StoredHTML) templ.ComponentFunc {
	return templ.Raw(h.String()).Render
}

// previewPage serves the writer's preview of the post the path names:
// the post's working copy in its blog's layout, under the bar that says
// it is a preview. A post of another account, and none, is the site's 404
// page.
func (s *Site) previewPage(w http.ResponseWriter, r *http.Request) {
	id, ok := account.ParsePublicID(r.PathValue(postValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	v, err := s.posts.Preview(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPreview(w, r, v)
}

// sharePage serves the draft a share link shows, in its blog's layout,
// under the bar that says it is shared before it is published. A link
// that does not work, whatever the reason, is answered as deadShare
// answers, so that no answer tells one reason from another.
func (s *Site) sharePage(w http.ResponseWriter, r *http.Request) {
	tok, ok := linkToken(r)
	if !ok {
		s.deadShare(w, r)
		return
	}
	v, err := s.posts.SharedPreview(r.Context(), tok)
	if _, dead := errors.AsType[*app.NotFound](err); dead {
		s.deadShare(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPreview(w, r, v)
}

// deadShare answers with 404 and the page that says a share link does
// not work, and to ask for a new one.
func (s *Site) deadShare(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	s.problem(w, r, http.StatusNotFound, msg.DeadLinkTitle(l), msg.ShareDeadBody(l))
}

// renderPreview answers with v in its blog's layout, inside the reading
// layout, as its readers will see it once it is published, so the two
// can't drift apart, with no script; its response's policies widened for
// what it shows, as widenFor does: the blog's CSS
// file, and the maths stylesheet when the post draws maths, are linked
// after Pisati's own.
func (s *Site) renderPreview(w http.ResponseWriter, r *http.Request, v app.Preview) {
	if err := widenFor(r, v); err != nil {
		s.serverError(w, r, err)
		return
	}
	l := msg.English
	title := v.Post.Copy.Title
	if title == "" {
		title = v.Render.DisplayTitle
	}
	if title == "" {
		title = msg.Untitled(l)
	}
	p := s.readingPage(r, msg.PageTitle(l, title))
	p.blogPage = true
	if v.Render.Maths {
		p.styles = append(p.styles, s.maths.stylesheet())
	}
	p.styles = append(p.styles, asset{url: blogCSSURL(v.Blog.CSS), integrity: blogCSSIntegrity(v.Blog.CSS)})
	if u, ok := v.Blog.Blog.Settings.Verification.URL(); ok {
		p.relMe = u
	}
	s.renderPage(w, r, http.StatusOK, p, blogPage(l, blogViewOf(r, v)))
}

// widenFor widens the policies of the response to r for v: https images
// always, as a post may show any; for a rich render, style attributes
// when it has any, and frames and media from any https origin when it has
// any; for a safe render, frames and media from exactly the origins it
// holds; https fonts when the blog's CSS loads remote fonts; and the
// frame features delegated to exactly the origins of its frames. The
// blog's description and its signature, when the page shows it, count as
// the post's text does: they are drawn for the same writer's trust now.
// Nothing else widens, script-src never. An origin a render holds that
// httpx.ParseSourceOrigin refuses is an error, as render writes none.
func widenFor(r *http.Request, v app.Preview) error {
	styles := v.Render.Styles || v.Blog.DescriptionStyles
	frameList, mediaList := v.Render.Frames, v.Render.Media
	if signatureShown(v) {
		styles = styles || v.Blog.SignatureStyles
		frameList = slices.Concat(frameList, v.Blog.SignatureFrames)
		mediaList = slices.Concat(mediaList, v.Blog.SignatureMedia)
	}
	frames, err := sourceOrigins(frameList)
	if err != nil {
		return err
	}
	media, err := sourceOrigins(mediaList)
	if err != nil {
		return err
	}
	httpx.WithCSP(r.Context(), func(c *httpx.CSP) {
		c.AllowHTTPSImages()
		if v.Render.Trust == render.TrustRich {
			if styles {
				c.AllowStyleAttributes()
			}
			if len(frames) > 0 {
				c.AllowHTTPSFrames()
			}
			if len(media) > 0 {
				c.AllowHTTPSMedia()
			}
		} else {
			c.AllowFrameSources(frames)
			c.AllowMediaSources(media)
		}
		if v.Blog.RemoteFonts {
			c.AllowHTTPSFonts()
		}
	})
	if len(frames) > 0 {
		httpx.WithPermissions(r.Context(), func(p *httpx.Permissions) { p.DelegateToFrames(frames) })
	}
	return nil
}

// sourceOrigins returns list as SourceOrigins, or an error for one that
// is not.
func sourceOrigins(list []string) ([]httpx.SourceOrigin, error) {
	out := make([]httpx.SourceOrigin, 0, len(list))
	for _, s := range list {
		o, err := httpx.ParseSourceOrigin(s)
		if err != nil {
			return nil, fmt.Errorf("a kept render names an origin that is not one: %w", err)
		}
		out = append(out, o)
	}
	return out, nil
}

// blogView is what the blog layout shows of a preview.
type blogView struct {
	// bar is what the bar above the blog says; back is the pad's address
	// for the writer's preview, "" for a shared one; failed is how many
	// maths expressions could not be drawn, shown to the writer alone.
	bar    string
	back   string
	failed int
	// name, title, description and menu are the blog's; area is the
	// class of its area's width; scheme is its default scheme, as the
	// area's data-scheme gives it, "" when the reader chose a theme or it
	// follows the system; lang and dir are the blog's.
	name        string
	title       string
	description app.StoredHTML
	menu        []menuItem
	area        string
	scheme      string
	lang, dir   string
	// The post: its classes, language and direction, title, its date as
	// shown and as datetime gives it, "" for none; its HTML; the blog's
	// signature where it follows the post, zero where it does not; and its
	// tags.
	postClass         string
	postLang, postDir string
	postTitle         string
	date, datetime    string
	body              app.StoredHTML
	signature         app.StoredHTML
	tags              []tagItem
}

// menuItem is a page in a blog's menu, and tagItem a post's tag: what a
// link shows, and where it goes.
type (
	menuItem struct{ title, href string }
	tagItem  struct{ written, href string }
)

// menuShown returns the menu the page of v shows: the blog's, but on the
// share page of a private or password blog, none, as its pages are for
// the blog's own readers, whom a share link does not make one.
func menuShown(v app.Preview) []app.MenuPage {
	switch v.Blog.Blog.Settings.Visibility {
	case blog.VisibilityPrivate, blog.VisibilityPassword:
		if v.Mode == app.PreviewShared {
			return nil
		}
	case blog.VisibilityPublic, blog.VisibilityUnlisted:
	}
	return v.Blog.Menu
}

// signatureShown reports whether the page of v shows the blog's
// signature: after a post that does not leave it out, and never after a
// page.
func signatureShown(v app.Preview) bool {
	return v.Post.Post.Kind == post.KindPost && !v.Render.SignatureHidden
}

// blogViewOf returns what the blog layout shows of v, for the reader of
// r.
func blogViewOf(r *http.Request, v app.Preview) blogView {
	l := msg.English
	b := v.Blog.Blog
	name := b.Name.String()
	bv := blogView{
		name: name, title: b.Settings.Title.String(), description: v.Blog.Description,
		area: render.BlogAreaClass + " width-" + b.Settings.Look.Width.String(),
		lang: b.Settings.Lang.String(), dir: b.Settings.Dir.String(),
		postClass: "post font-" + v.Post.Copy.Font.String(),
		postLang:  v.Post.Copy.Lang, postDir: v.Post.Copy.Dir.String(), postTitle: v.Post.Copy.Title,
		body: v.Render.Body,
	}
	switch v.Mode {
	case app.PreviewDraft:
		bv.bar = msg.PreviewDraft(l)
	case app.PreviewChanges:
		bv.bar = msg.PreviewChanges(l)
	case app.PreviewShared:
		bv.bar = msg.PreviewShared(l)
	}
	if v.Mode != app.PreviewShared {
		bv.back, bv.failed = padPath(v.Post.Post.PublicID), v.Render.MathsFailed
	}
	// A reader's own theme wins: the blog's scheme is only for a reader
	// with no theme cookie.
	if _, noTheme := r.Cookie(themeCookieName); noTheme != nil && b.Settings.Look.Scheme != blog.SchemeSystem {
		bv.scheme = b.Settings.Look.Scheme.String()
	}
	for _, m := range menuShown(v) {
		title := m.Title
		if title == "" {
			title = msg.Untitled(l)
		}
		bv.menu = append(bv.menu, menuItem{title: title, href: "/" + name + "/" + url.PathEscape(m.Slug.String())})
	}
	isPost := v.Post.Post.Kind == post.KindPost
	if isPost && b.Settings.Format == blog.FormatBlog && !v.Date.IsZero() {
		bv.date, bv.datetime = msg.PostDate(l, v.Date), v.Date.Format("2006-01-02")
	}
	if signatureShown(v) {
		bv.signature = v.Blog.Signature
	}
	for _, t := range v.Render.Tags {
		bv.tags = append(bv.tags, tagItem{
			written: "#" + t, href: "/" + name + "/tag/" + url.PathEscape(render.TagKey(t)),
		})
	}
	return bv
}
