// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"context"
	"strings"
)

const permissionsHeader = "Permissions-Policy"

// framesFeatures are the features a page delegates to the frames it
// embeds, separated by spaces, so that a video player may go full
// screen, float, and play what needs a key; every other feature stays
// denied to them.
const framesFeatures = "encrypted-media fullscreen picture-in-picture"

// Permissions is the Permissions-Policy of one response. It starts as
// permissionsPolicy, which denies every feature but passkeys, and a
// handler changes its own response's through WithPermissions, only in
// the way DelegateToFrames allows. Nothing it allows outlasts the one
// response. The zero Permissions is permissionsPolicy.
type Permissions struct {
	// frames are the origins the frame features are delegated to, each
	// once, sorted.
	frames []string
}

// DelegateToFrames lets the frames from each of o use the features in
// framesFeatures, encrypted-media, fullscreen and picture-in-picture,
// which the response's page then allows to exactly the origins of every
// call, and to no other, itself included. An empty o adds nothing.
func (p *Permissions) DelegateToFrames(o []SourceOrigin) {
	p.frames = addOrigins(p.frames, o)
}

// value returns the policy as Permissions-Policy's value.
func (p *Permissions) value() string {
	if len(p.frames) == 0 {
		return permissionsPolicy
	}
	quoted := make([]string, len(p.frames))
	for i, o := range p.frames {
		quoted[i] = `"` + o + `"`
	}
	list := "(" + strings.Join(quoted, " ") + ")"
	v := permissionsPolicy
	for f := range strings.FieldsSeq(framesFeatures) {
		v = strings.Replace(v, f+"=()", f+"="+list, 1)
	}
	return v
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
