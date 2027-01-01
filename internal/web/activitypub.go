// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/jobs"
)

// documentVary is the Vary of every answer at an ActivityPub address
// while federation is on: what is served depends on whether the request
// asks for a document and on who signed it, so no cache may give one
// answer for another.
const documentVary = "Accept, Signature, Signature-Input"

// noDocument is the body of an answer at an ActivityPub address that
// serves no document: the same for a missing blog, a hidden one and a
// request that is not signed.
const noDocument = "{}"

// federationRoutes registers the federation's routes on mux: the site's
// actor, a blog's actor, collections and objects, the two inboxes,
// WebFinger and NodeInfo. Each is anyone's, as other servers ask for
// them, none is cross-origin isolated, and each passes a limiter of its
// own in place of the page limiter, which serve has skip them
// (FederationRoute). What a cache may keep of each answer is its handler's
// to mark. Each serves the path alone: no query changes what it answers.
func (s *Site) federationRoutes(mux *http.ServeMux) {
	documents := map[string]http.HandlerFunc{
		federation.PathSiteActor:    s.siteActor,
		federation.PatternActor:     s.blogActor,
		federation.PatternOutbox:    s.blogOutbox,
		federation.PatternFollowers: s.blogFollowers,
		federation.PatternFollowing: s.blogFollowing,
		federation.PatternObject:    s.postObject,
	}
	for path, h := range documents {
		s.Route(mux, "GET "+path, &Public{}, httpx.NotIsolated, noBody, s.documentLimit(h))
	}
	for _, path := range inboxPatterns() {
		s.Route(mux, "POST "+path, &Public{}, httpx.NotIsolated, inboxBodyLimit(), s.inboxLimit(http.HandlerFunc(s.inboxPost)))
	}
	s.Route(mux, "GET "+federation.PathWebFinger, &Public{}, httpx.NotIsolated, noBody,
		s.webFingerLimit(http.HandlerFunc(s.webFinger)))
	s.Route(mux, "GET "+federation.PathNodeInfoWellKnown, &Public{}, httpx.NotIsolated, noBody,
		s.webFingerLimit(http.HandlerFunc(s.nodeInfoDiscovery)))
	// NodeInfo is kept longer than a page, for as long as it is worked out
	// for, so its handler sets its own Cache-Control.
	s.Route(mux, "GET "+federation.PathNodeInfo, &Public{}, httpx.NotIsolated, noBody,
		s.webFingerLimit(keepsOwnCaching(http.HandlerFunc(s.nodeInfo))))
}

// federating reports whether federation is on. While it is off, it
// answers r as a route that is not there, with the 404 page, and returns
// false; settings that cannot be read are the server's fault.
func (s *Site) federating(w http.ResponseWriter, r *http.Request) bool {
	set, err := s.fed.Settings(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return false
	}
	if set.Federation != site.On {
		s.notFound(w, r)
		return false
	}
	return true
}

// documentHeaders marks the answer to r, at an ActivityPub address while
// federation is on, with documentVary, and has its policy run no script,
// as a document runs none, so that the answers a cache may keep are
// kept as any page is.
func documentHeaders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", documentVary)
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
}

// siteActor serves the site's own actor, to anyone who asks for a
// document, signed or not, so that a server that fetches it to check a
// signature of the site never needs one of its own checked first. Any
// cache may keep it, as WebFinger's answers. A browser gets the 404 page.
func (s *Site) siteActor(w http.ResponseWriter, r *http.Request) {
	if !s.federating(w, r) {
		return
	}
	documentHeaders(w, r)
	if !activitypub.AcceptsDocument(r.Header.Get("Accept")) {
		s.notFound(w, r)
		return
	}
	body, err := s.docs.SiteActor(r.Context())
	if err != nil {
		s.documentFailed(w, r, err)
		return
	}
	writeDocument(w, http.StatusOK, body)
}

// docAddress is an ActivityPub address of a blog's or a post's, as
// serveAPDocument serves it.
type docAddress struct {
	// actor is the blog page of the blog whose actor the address is, or
	// whose collection or object it is: the page a browser is sent to, and
	// whether there is one, or *app.GoneError for an actor that departed.
	actor func(context.Context) (string, bool, error)
	// page, when not nil, is the page a browser is sent to in place of
	// actor's, and whether there is one: a post's, for its object.
	page func(context.Context) (string, bool, error)
	// browsed is whether a browser is sent to the page, as it is for an
	// actor and an object, and not for a collection.
	browsed bool
	// doc is the document, *app.NotFoundError for one not served, and
	// *app.GoneError for an actor that departed.
	doc func(context.Context) ([]byte, error)
}

// serveAPDocument answers r at the address a, in this order, as every
// address of a blog's or a post's answers:
//   - federation off: the 404 page, as any route that is not there;
//   - a departed actor, or one of its collections or objects: 410 with no
//     body;
//   - a request that does not ask for a document: 303 to the page of a
//     blog on the fediverse or of a post it serves, at its actor's or
//     object's address, and the 404 page for anything else;
//   - a request that is not signed: 404 with noDocument, as a blog that is
//     hidden or missing gets once signed, and as a public one gets
//     unsigned;
//   - a signature that does not pass: as signatureRefused answers it;
//   - the document, or 404 with noDocument for any blog or post not
//     served, by the same path.
//
// Every answer but the first carries documentVary, and a signed one is
// never kept by a cache. A blog that is hidden, private, disabled or
// missing takes the same path to the same answer.
func (s *Site) serveAPDocument(w http.ResponseWriter, r *http.Request, a docAddress) {
	ctx := r.Context()
	if !s.federating(w, r) {
		return
	}
	documentHeaders(w, r)
	var page string
	var hasPage bool
	if a.actor != nil {
		p, ok, err := a.actor(ctx)
		if err != nil {
			s.documentFailed(w, r, err)
			return
		}
		page, hasPage = p, ok
	}
	if !activitypub.AcceptsDocument(r.Header.Get("Accept")) {
		if a.browsed && a.page != nil {
			p, ok, err := a.page(ctx)
			if err != nil {
				s.documentFailed(w, r, err)
				return
			}
			page, hasPage = p, ok
		}
		if a.browsed && hasPage {
			redirectTo(w, page)
			return
		}
		s.notFound(w, r)
		return
	}
	if !s.signed(w, r) {
		return
	}
	body, err := a.doc(ctx)
	if err != nil {
		s.documentFailed(w, r, err)
		return
	}
	markPrivate(r)
	writeDocument(w, http.StatusOK, body)
}

// signed reports whether r carries a signature that passes: parsed, its
// key's server admitted by the site's lists, and verified with its key,
// fetched or cached. It checks the signature against the path r names
// with and without its query, as app.Verified says, so that the caller
// serves by the path alone. When it does not pass, it answers r as
// signatureRefused does, and returns false.
func (s *Site) signed(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	pending, err := s.verifier.Parse(ctx, r)
	if err == nil {
		// A GET carries no body, whose digest no signature covers.
		_, err = pending.Check(ctx, nil)
	}
	if err == nil {
		return true
	}
	s.signatureRefused(w, r, err)
	return false
}

// signatureRefused answers r, whose signature the Verifier refused with
// err: federation turned off since, as a route that is not there; no
// signature, 404 with noDocument, as a missing blog; a server the site's
// lists do not admit, 403; a signature that fails, or whose key is gone,
// 401; a key that cannot be fetched now, 503, with a Retry-After of the
// jobs' first wait, as the inbox gives. Any other error is the server's
// fault. A refusal is logged at debug, naming the server by its host
// alone, as the Verifier's errors do.
func (s *Site) signatureRefused(w http.ResponseWriter, r *http.Request, err error) {
	var status int
	_, notAdmitted := errors.AsType[*app.NotAdmittedError](err)
	switch {
	case errors.Is(err, app.ErrFederationOff):
		s.notFound(w, r)
		return
	case errors.Is(err, app.ErrUnsigned):
		status = http.StatusNotFound
	case notAdmitted:
		status = http.StatusForbidden
	case errors.Is(err, app.ErrBadSignature), errors.Is(err, app.ErrKeyGone):
		status = http.StatusUnauthorized
	case errors.Is(err, app.ErrKeyUnavailable):
		w.Header().Set("Retry-After", retryAfter(jobs.DefaultOptions().BackoffBase))
		status = http.StatusServiceUnavailable
	default:
		s.serverError(w, r, err)
		return
	}
	if status != http.StatusNotFound {
		s.log.DebugContext(r.Context(), "a request for a document was refused, as its signature does not pass", "error", err)
	}
	markPrivate(r)
	writeDocument(w, status, []byte(noDocument))
}

// departed reports whether the actor of the blog b departed, and then
// answers r as every address of a departed actor answers: 410 with no
// body, with documentVary, kept by no cache. It answers an error it
// meets as documentFailed does, and reports true. A blog that is hidden,
// missing or public reads the same and reports false.
func (s *Site) departed(w http.ResponseWriter, r *http.Request, b account.PublicID) bool {
	_, _, err := s.docs.BlogPage(r.Context(), b)
	if err == nil {
		return false
	}
	documentHeaders(w, r)
	s.documentFailed(w, r, err)
	return true
}

// documentFailed answers r, at an ActivityPub address, for err: 410 with
// no body for a departed actor, which the cache policy marks no-store as
// every status but a page's 200, 304 and 404; 404 with noDocument for a
// document not served; and the server's fault for any other.
func (s *Site) documentFailed(w http.ResponseWriter, r *http.Request, err error) {
	if _, gone := errors.AsType[*app.GoneError](err); gone {
		w.WriteHeader(http.StatusGone)
		return
	}
	if _, missing := errors.AsType[*app.NotFoundError](err); missing {
		markPrivate(r)
		writeDocument(w, http.StatusNotFound, []byte(noDocument))
		return
	}
	s.serverError(w, r, err)
}

// writeDocument answers with status and body, an ActivityPub document.
func writeDocument(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", activitypub.ContentType)
	w.WriteHeader(status)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(body)
}

// retryAfter returns d as a Retry-After value: whole seconds, rounded up.
func retryAfter(d time.Duration) string {
	return strconv.FormatInt(int64(math.Ceil(d.Seconds())), 10)
}

// blogOf returns the blog r's path names, or the zero PublicID, which no
// blog holds, for a segment that is no public ID: so that it answers as a
// blog that is not there, by the same path.
func blogOf(r *http.Request) account.PublicID {
	b, _ := account.ParsePublicID(r.PathValue("blog"))
	return b
}

// blogAddress returns the docAddress of the blog b whose document doc
// gives: an actor, which a browser is sent to the blog's page from, when
// browsed, or a collection.
func (s *Site) blogAddress(b account.PublicID, browsed bool, doc func(context.Context, account.PublicID) ([]byte, error)) docAddress {
	return docAddress{
		actor:   func(ctx context.Context) (string, bool, error) { return s.docs.BlogPage(ctx, b) },
		browsed: browsed,
		doc:     func(ctx context.Context) ([]byte, error) { return doc(ctx, b) },
	}
}

// blogActor serves a blog's actor.
func (s *Site) blogActor(w http.ResponseWriter, r *http.Request) {
	s.serveAPDocument(w, r, s.blogAddress(blogOf(r), true, s.docs.BlogActor))
}

// blogOutbox serves a blog's outbox.
func (s *Site) blogOutbox(w http.ResponseWriter, r *http.Request) {
	s.serveAPDocument(w, r, s.blogAddress(blogOf(r), false, s.docs.Outbox))
}

// blogFollowers serves a blog's followers.
func (s *Site) blogFollowers(w http.ResponseWriter, r *http.Request) {
	s.serveAPDocument(w, r, s.blogAddress(blogOf(r), false, s.docs.Followers))
}

// blogFollowing serves the accounts a blog follows.
func (s *Site) blogFollowing(w http.ResponseWriter, r *http.Request) {
	s.serveAPDocument(w, r, s.blogAddress(blogOf(r), false, s.docs.Following))
}

// postObject serves a post's object. A path whose parts are not a blog's
// and a post's public IDs and an object number names the zero ones,
// which no post holds, so that it answers as an object that is not there,
// by the same path.
func (s *Site) postObject(w http.ResponseWriter, r *http.Request) {
	ref := federation.ObjectRef{Blog: blogOf(r)}
	ref.Post, _ = account.ParsePublicID(r.PathValue("post"))
	// The number as Pisati writes it alone: no sign and no leading zero.
	if raw := r.PathValue("n"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && strconv.FormatInt(n, 10) == raw {
			ref.Number, _ = federation.ParseObjectNumber(n)
		}
	}
	s.serveAPDocument(w, r, docAddress{
		// The blog's actor first, as the object of a departed actor is gone
		// with it.
		actor:   func(ctx context.Context) (string, bool, error) { return s.docs.BlogPage(ctx, ref.Blog) },
		page:    func(ctx context.Context) (string, bool, error) { return s.docs.PostPage(ctx, ref) },
		browsed: true,
		doc:     func(ctx context.Context) ([]byte, error) { return s.docs.Object(ctx, ref) },
	})
}
