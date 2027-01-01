// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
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
	if _, dead := errors.AsType[*app.NotFoundError](err); dead {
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
	p := s.readingPage(r, title)
	p.blogPage = true
	if v.Render.Maths {
		p.styles = append(p.styles, s.maths.stylesheet())
	}
	p.styles = append(p.styles, asset{url: blogCSSURL(v.Blog.CSS), integrity: blogCSSIntegrity(v.Blog.CSS)})
	if u, ok := v.Blog.Blog.Settings.Verification.URL(); ok {
		p.relMe = u
	}
	s.renderPage(w, r, http.StatusOK, p, blogPage(l, s.blogViewOf(r, v)))
}

// widenFor widens the policies of the response to r for v, as
// widenForAll does for the one post the preview shows.
func widenFor(r *http.Request, v app.Preview) error {
	return widenForAll(r, shownTexts{blog: v.Blog, renders: []app.PostRender{v.Render}, signature: signatureShown(v)})
}

// shownTexts are what a blog's page shows that its policies follow: the
// blog, with its description; the renders of the posts it shows, as many
// as a list holds; and whether it shows the blog's signature.
type shownTexts struct {
	blog      app.BlogPage
	renders   []app.PostRender
	signature bool
}

// widenForAll widens the policies of the response to r for everything t
// shows together, the union of what each render needs: https images
// always, as a post may show any; for a rich render, style attributes
// when it has any, and frames and media from any https origin when it has
// any; for a safe render, frames and media from exactly the origins it
// holds; https fonts when the blog's CSS loads remote fonts; and the
// frame features delegated to exactly the origins of the frames. The
// blog's description, and its signature when the page shows it, widen
// for what they hold as drawn for their writer's trust now: style
// attributes when they keep any, which only a rich drawing does, and
// frames and media from exactly their origins. So a page that shows no
// post, the archive or an empty home, draws them as every other page of
// the blog does. Nothing else widens, script-src never. An origin a
// render holds that httpx.ParseSourceOrigin refuses is an error, as
// render writes none.
func widenForAll(r *http.Request, t shownTexts) error {
	need := shownTextsNeeds(t)
	delegated, err := sourceOrigins(dedupe(need.frameList))
	if err != nil {
		return err
	}
	frames, err := sourceOrigins(dedupe(need.exactFrames))
	if err != nil {
		return err
	}
	media, err := sourceOrigins(dedupe(need.exactMedia))
	if err != nil {
		return err
	}
	httpx.WithCSP(r.Context(), func(c *httpx.CSP) {
		c.AllowHTTPSImages()
		if need.styles {
			c.AllowStyleAttributes()
		}
		if need.httpsFrames {
			c.AllowHTTPSFrames()
		} else {
			c.AllowFrameSources(frames)
		}
		if need.httpsMedia {
			c.AllowHTTPSMedia()
		} else {
			c.AllowMediaSources(media)
		}
		if t.blog.RemoteFonts {
			c.AllowHTTPSFonts()
		}
	})
	if len(delegated) > 0 {
		httpx.WithPermissions(r.Context(), func(p *httpx.Permissions) { p.DelegateToFrames(delegated) })
	}
	return nil
}

// shownNeeds is what everything a page shows together needs of the
// policies, as widenForAll widens them: style attributes, frames and media
// from any https origin, the origins of every frame, to delegate frame
// features to, and the exact origins of the frames and media of the
// renders that may not load from any https origin.
type shownNeeds struct {
	styles, httpsFrames, httpsMedia    bool
	frameList, exactFrames, exactMedia []string
}

// shownTextsNeeds returns what t needs of the policies: the union of what
// each render needs, and the blog's description's and, when the page shows
// it, its signature's, as widenForAll says.
func shownTextsNeeds(t shownTexts) shownNeeds {
	var n shownNeeds
	for _, rd := range t.renders {
		n.frameList = slices.Concat(n.frameList, rd.Frames)
		if rd.Trust == render.TrustRich {
			n.styles = n.styles || rd.Styles
			n.httpsFrames = n.httpsFrames || len(rd.Frames) > 0
			n.httpsMedia = n.httpsMedia || len(rd.Media) > 0
			continue
		}
		n.exactFrames = slices.Concat(n.exactFrames, rd.Frames)
		n.exactMedia = slices.Concat(n.exactMedia, rd.Media)
	}
	n.styles = n.styles || t.blog.DescriptionStyles
	if t.signature {
		n.styles = n.styles || t.blog.SignatureStyles
		n.frameList = slices.Concat(n.frameList, t.blog.SignatureFrames)
		n.exactFrames = slices.Concat(n.exactFrames, t.blog.SignatureFrames)
		n.exactMedia = slices.Concat(n.exactMedia, t.blog.SignatureMedia)
	}
	return n
}

// dedupe returns list sorted, each value once.
func dedupe(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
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

// blogView is what the blog layout shows of a preview: the bar above
// the blog, the blog's frame and the post.
type blogView struct {
	// bar is what the bar above the blog says; back is the pad's address
	// for the writer's preview, "" for a shared one; failed is how many
	// maths expressions could not be drawn, shown to the writer alone.
	bar    string
	back   string
	failed int
	frame  frameView
	post   postView
}

// menuShown reports whether the page of v shows the blog's menu, its
// archive and its search: on every page but the share page of a private
// or password blog, as its pages are for the blog's own readers, whom a
// share link does not make one.
func menuShown(v app.Preview) bool {
	switch v.Blog.Blog.Settings.Visibility {
	case blog.VisibilityPrivate, blog.VisibilityPassword:
		return v.Mode != app.PreviewShared
	case blog.VisibilityPublic, blog.VisibilityUnlisted:
	}
	return true
}

// signatureShown reports whether the page of v shows the blog's
// signature: after a post that does not leave it out, and never after a
// page.
func signatureShown(v app.Preview) bool {
	return v.Post.Post.Kind == post.KindPost && !v.Render.SignatureHidden
}

// blogViewOf returns what the blog layout shows of v, for the reader of
// r.
func (s *Site) blogViewOf(r *http.Request, v app.Preview) blogView {
	l := msg.English
	f := s.frameViewOf(r, v.Blog, framePlain)
	if !menuShown(v) {
		f.menu, f.archive, f.search = nil, "", ""
	}
	title := v.Post.Copy.Title
	pv := postView{
		place: postOwnPage, class: "post font-" + v.Post.Copy.Font.String(),
		lang: v.Post.Copy.Lang, dir: v.Post.Copy.Dir.String(), title: title, titleHidden: title == "",
		body: v.Render.Body.WithoutSubscribe(), tags: s.tagItems(v.Blog.Blog.Name, v.Render.Tags),
	}
	if pv.titleHidden {
		pv.title = msg.Untitled(l)
	}
	bv := blogView{frame: f, post: pv}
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
	isPost := v.Post.Post.Kind == post.KindPost
	if isPost && v.Blog.Blog.Settings.Format == blog.FormatBlog && !v.Date.IsZero() {
		bv.post.date, bv.post.datetime = msg.DateTimeIn(l, v.Date), v.Date.Format(time.RFC3339)
	}
	if signatureShown(v) {
		bv.post.signature = v.Blog.Signature
	}
	return bv
}
