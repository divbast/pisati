// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"context"
	"strings"
)

const permissionsHeader = "Permissions-Policy"

// allowlist is who a feature of a Permissions-Policy is allowed to: no
// one, the page's own origin, or exactly some origins, as the policy
// writes it, (), (self) or ("https://a" "https://b").
type allowlist uint8

const (
	// allowNone denies the feature to everyone: ().
	allowNone allowlist = iota
	// allowSelf allows it to the page's own origin alone: (self).
	allowSelf
)

// permission is one feature of a Permissions-Policy, with its allowlist.
type permission struct {
	feature string
	allow   allowlist
}

// Permissions is the Permissions-Policy of one response. It starts as
// every response's, permissionFeatures, which denies every feature but
// passkeys, and a handler changes its own response's through
// WithPermissions, only in the way DelegateToFrames allows. Nothing it
// allows outlasts the one response. The zero Permissions is every
// response's policy.
type Permissions struct {
	// frames are the origins the frame features are delegated to, each
	// once, sorted.
	frames []string
}

// framesFeature reports whether f is one of the features a page delegates
// to the frames it embeds, so that a video player may go full screen,
// float, and play what needs a key: encrypted-media, fullscreen and
// picture-in-picture. Every other feature stays denied to them.
func framesFeature(f string) bool {
	return f == "encrypted-media" || f == "fullscreen" || f == "picture-in-picture"
}

// DelegateToFrames lets the frames from each of o use the features
// framesFeature names, which the response's page then allows to exactly
// the origins of every call, and to no other, itself included. An empty o
// adds nothing.
func (p *Permissions) DelegateToFrames(o []SourceOrigin) {
	p.frames = addOrigins(p.frames, o)
}

// value returns the policy as Permissions-Policy's value: each feature
// of permissionFeatures with its allowlist, a frame feature's the frames'
// origins when any are delegated.
func (p *Permissions) value() string {
	quoted := make([]string, len(p.frames))
	for i, o := range p.frames {
		quoted[i] = `"` + o + `"`
	}
	frames := "(" + strings.Join(quoted, " ") + ")"
	features := permissionFeatures()
	parts := make([]string, len(features))
	for i, f := range features {
		switch {
		case len(p.frames) > 0 && framesFeature(f.feature):
			parts[i] = f.feature + "=" + frames
		case f.allow == allowSelf:
			parts[i] = f.feature + "=(self)"
		default:
			parts[i] = f.feature + "=()"
		}
	}
	return strings.Join(parts, ", ")
}

// WithPermissions lets the handler answering the request ctx belongs to
// change its own response's Permissions-Policy: widen is given the
// response's Permissions, and the response is sent with what widen leaves
// in it. It reports whether widen ran, which it does not for a context
// that did not pass through SecurityHeaders, or once the response's
// header has been written, as WithCSP. Like the ResponseWriter, it is for
// the handler's own goroutine.
func WithPermissions(ctx context.Context, widen func(*Permissions)) bool {
	p, ok := ctx.Value(policyKey{}).(*policy)
	if !ok || p.sent {
		return false
	}
	widen(&p.perms)
	return true
}
