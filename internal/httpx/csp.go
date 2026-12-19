// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
)

const cspHeader = "Content-Security-Policy"

// DataOnlyPolicy is the Content-Security-Policy of an answer that is data
// and no page, as each of an API's is: it loads nothing, and nothing may
// frame it, as OWASP's REST Security Cheat Sheet gives for an API.
const DataOnlyPolicy = "default-src 'none'; frame-ancestors 'none'"

// CSP is the Content-Security-Policy of one response. It starts as the
// strict policy every response has,
//
//	default-src 'none'; script-src 'nonce-<n>'; style-src 'self';
//	img-src 'self'; font-src 'self'; connect-src 'self';
//	form-action 'self'; frame-ancestors 'none'; base-uri 'none';
//	object-src 'none'; report-uri /_/csp-report; report-to csp
//
// in one line, with the response's nonce as <n>, and with
// upgrade-insecure-requests at the end over https. A handler widens its
// own response's policy through WithCSP, and only in the ways CSP's
// methods allow, none of which widens script-src: a script runs only
// with the nonce whatever a handler does, and NoScript lets none run. Nothing it allows outlasts the
// one response. The only other widening is dev mode's, which
// SecurityHeaders makes for the Vite dev server.
//
// The zero CSP is the strict policy without a nonce, which runs no script.
// SecurityHeaders makes each response's.
type CSP struct {
	nonce       string
	upgrade     bool
	dev         devServer
	styleAttrs  bool
	httpsFrames bool
	httpsMedia  bool
	httpsImages bool
	httpsFonts  bool
	// dataOnly makes the policy DataOnlyPolicy, whatever else it holds.
	dataOnly  bool
	cardStyle string
	// frames and media are the origins frame-src and media-src name,
	// each once, sorted, while https: does not stand for them all.
	frames, media []string
}

// devServer is where the Vite dev server is: its origin, and its
// hot-update WebSocket's. Both are empty outside dev mode.
type devServer struct {
	origin, socket string
}

// NoScript allows no script at all: script-src 'none', and the policy
// names no nonce, so the response may be kept by a shared cache without
// handing one visitor's nonce to the next. Nonce then gives none. It is
// the one change of a policy that narrows it. In dev mode it does
// nothing, as Vite's client runs on every page with the nonce.
func (c *CSP) NoScript() {
	if c.dev.origin != "" {
		return
	}
	c.nonce = ""
}

// DataOnly makes the policy DataOnlyPolicy, for an answer that is data
// and no page: it narrows the policy, as NoScript does, and no other
// method then changes what is sent, in dev mode too, as no page of Vite's
// is served.
func (c *CSP) DataOnly() {
	c.dataOnly = true
}

// AllowStyleAttributes allows style attributes, as a rich post's HTML
// has them: style-src-attr 'unsafe-inline'. Style elements and style
// sheets stay as strict.
func (c *CSP) AllowStyleAttributes() {
	c.styleAttrs = true
}

// AllowHTTPSFrames allows frames from any https URL: frame-src https:.
func (c *CSP) AllowHTTPSFrames() {
	c.httpsFrames = true
}

// AllowHTTPSMedia allows audio and video from any https URL:
// media-src https:.
func (c *CSP) AllowHTTPSMedia() {
	c.httpsMedia = true
}

// AllowHTTPSImages allows images from any https URL, as a page showing a
// post has them: img-src 'self' https:.
func (c *CSP) AllowHTTPSImages() {
	c.httpsImages = true
}

// AllowHTTPSFonts allows fonts from any https URL, as a blog's CSS that
// loads remote fonts has them: font-src 'self' https:.
func (c *CSP) AllowHTTPSFonts() {
	c.httpsFonts = true
}

// AllowFrameSources allows frames from each of o: frame-src names each
// once, in order. After AllowHTTPSFrames it adds nothing, as https:
// allows them all already; an empty o adds nothing either.
func (c *CSP) AllowFrameSources(o []SourceOrigin) {
	c.frames = addOrigins(c.frames, o)
}

// AllowMediaSources allows audio and video from each of o: media-src
// names each once, in order. After AllowHTTPSMedia it adds nothing, as
// https: allows them all already; an empty o adds nothing either.
func (c *CSP) AllowMediaSources(o []SourceOrigin) {
	c.media = addOrigins(c.media, o)
}

// value returns the policy as Content-Security-Policy's value.
func (c *CSP) value() string {
	if c.dataOnly {
		return DataOnlyPolicy
	}
	if c.cardStyle != "" {
		return "default-src 'none'; style-src 'self' 'sha256-" + c.cardStyle + "'; img-src data:; frame-ancestors *; base-uri 'none'; form-action 'none'; report-uri /_/csp-report; report-to csp"
	}
	var b strings.Builder
	b.WriteString("default-src 'none'; script-src")
	if c.nonce != "" {
		b.WriteString(" 'nonce-" + c.nonce + "'")
	} else {
		b.WriteString(" 'none'")
	}
	b.WriteString("; style-src 'self'")
	if c.dev.origin != "" {
		// Style sheets come from the dev server's origin. The style
		// elements Vite's client adds, for CSS that TypeScript imports,
		// are inline, which no origin allows: the client gives them the
		// page's nonce, read from its csp-nonce meta element.
		b.WriteString(" " + c.dev.origin)
		if c.nonce != "" {
			b.WriteString(" 'nonce-" + c.nonce + "'")
		}
	}
	b.WriteString("; img-src 'self'")
	if c.httpsImages {
		b.WriteString(" https:")
	}
	b.WriteString("; font-src 'self'")
	if c.httpsFonts {
		b.WriteString(" https:")
	}
	b.WriteString("; connect-src 'self'")
	if c.dev.origin != "" {
		b.WriteString(" " + c.dev.origin + " " + c.dev.socket)
		// When the dev server goes away, Vite's client polls for its
		// return from a worker it makes from a blob: URL. Without
		// worker-src, workers fall back to script-src, which refuses
		// blob:; 'self' keeps the site's own workers, as script-src
		// allows them outside dev mode.
		b.WriteString("; worker-src 'self' blob:")
	}
	// https: allows every origin a list could name.
	switch {
	case c.httpsMedia:
		b.WriteString("; media-src https:")
	case len(c.media) > 0:
		b.WriteString("; media-src " + strings.Join(c.media, " "))
	}
	switch {
	case c.httpsFrames:
		b.WriteString("; frame-src https:")
	case len(c.frames) > 0:
		b.WriteString("; frame-src " + strings.Join(c.frames, " "))
	}
	b.WriteString("; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
	if c.styleAttrs {
		b.WriteString("; style-src-attr 'unsafe-inline'")
	}
	// report-uri is for the browsers that know no report-to, which the
	// policy declares beside it.
	b.WriteString("; report-uri /_/csp-report; report-to csp")
	if c.upgrade {
		b.WriteString("; upgrade-insecure-requests")
	}
	return b.String()
}

// policy is one response's CSP and Permissions-Policy, and whether the
// response's header has been written, after which neither reaches it.
type policy struct {
	csp   CSP
	perms Permissions
	sent  bool
}

// write sets the CSP and the Permissions-Policy in h, the header about
// to be written.
func (p *policy) write(h http.Header) {
	p.sent = true
	h.Set(cspHeader, p.csp.value())
	h.Set(permissionsHeader, p.perms.value())
}

// policyKey is the context key of a response's policy.
type policyKey struct{}

// WithCSP lets the handler answering the request ctx belongs to widen
// its own response's policy: widen is given the response's CSP, and the
// response is sent with what widen leaves in it. WithCSP reports whether
// widen ran. It does not for a context that did not pass through
// SecurityHeaders, or once the response's header has been written, when
// the policy can no longer change. Like the ResponseWriter, it is for the
// handler's own goroutine.
func WithCSP(ctx context.Context, widen func(*CSP)) bool {
	p, ok := ctx.Value(policyKey{}).(*policy)
	if !ok || p.sent {
		return false
	}
	widen(&p.csp)
	return true
}

// newNonce returns a new nonce: 128 bits from crypto/rand, in standard
// base64, which every CSP level accepts.
func newNonce() string {
	b := random128()
	return base64.StdEncoding.EncodeToString(b[:])
}

// EmbedCard allows other sites to frame a public card. Its styles are local
// or hashed. The blank inline icon needs no request to the site.
func (c *CSP) EmbedCard(styleHash [32]byte) {
	c.cardStyle = base64.StdEncoding.EncodeToString(styleHash[:])
	c.nonce = ""
}
