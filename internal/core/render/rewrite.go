// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import "strings"

// The attributes the byte rewrites add. No writer may set rel,
// referrerpolicy, sandbox or allow: the policies drop each, so the only
// ones served are these.
const (
	// frameSandbox is every frame's sandbox: its scripts run, in their
	// own origin, and may open windows that leave the sandbox, but may
	// not navigate the page or submit forms.
	frameSandbox = "allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox"
	// frameAllow is every frame's permissions, which the page's
	// Permissions-Policy grants to exactly the frames' origins.
	frameAllow = "fullscreen; picture-in-picture; encrypted-media"
)

// rewrite makes the byte rewrites on h, which cleaning wrote with
// x/net/html: its serialiser escapes <, >, &, ' and " in every text and
// attribute value and drops no element, so each string below is found
// only where it is markup. In order: a safe-set link's rel="nofollow
// becomes rel="ugc nofollow; every image gets referrerpolicy="no-referrer";
// every frame's empty sandbox gets its tokens and an allow list; and
// every id, and every link to one inside the post, gets the post's ID
// prefix. A rich-set link that opens a new window has its noopener from
// the balancing pass.
func rewrite(h string, t Trust, ids IDPrefix) string {
	h = rewriteLinks(h, t)
	h = strings.ReplaceAll(h, ` sandbox=""`, ` sandbox="`+frameSandbox+`" allow="`+frameAllow+`"`)
	p := ids.String()
	h = strings.ReplaceAll(h, ` id="`, ` id="`+p)
	return strings.ReplaceAll(h, ` href="#`, ` href="#`+p)
}

// rewriteLinks makes the rewrites of links and images, the first two of
// rewrite's, which a line of inline Markdown gets too.
func rewriteLinks(h string, t Trust) string {
	// Any trust but TrustRich is the safe set's, as in newPolicy.
	if t != TrustRich {
		h = strings.ReplaceAll(h, ` rel="nofollow`, ` rel="ugc nofollow`)
	}
	return strings.ReplaceAll(h, `<img`, `<img referrerpolicy="no-referrer"`)
}
