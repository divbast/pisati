// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"net/url"
	"slices"
	"strings"

	xhtml "golang.org/x/net/html"
)

// Origin is where a frame or a piece of media a post embeds is served
// from: https://host, with :port when the port is not 443. The page's
// security policy lets exactly these origins in. Origins compare with ==.
type Origin struct {
	s string
}

// String returns the origin, as in https://player.vimeo.com.
func (o Origin) String() string { return o.s }

// Needs is what the page showing a post needs beyond its own: the maths
// stylesheet and fonts, the highlighting stylesheet, inline styles, and
// the origins its frames and its media load from, each sorted and once.
// Code is set when the highlighter colours a block of the post's own
// Markdown, never by a class its writer wrote.
type Needs struct {
	Maths, Code, Styles bool
	Frames, Media       []Origin
}

// needsOf reads what h, a cleaned body, needs: whether it holds a style
// attribute, and the origin of each frame's src and each audio, video
// and source element's.
func needsOf(h string) Needs {
	var n Needs
	frames := map[Origin]bool{}
	media := map[Origin]bool{}
	z := xhtml.NewTokenizer(strings.NewReader(h))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		if tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		for _, a := range tok.Attr {
			switch a.Key {
			case "style":
				n.Styles = true
			case "src":
				o, ok := originOf(a.Val)
				if !ok {
					continue
				}
				switch tok.Data {
				case "iframe":
					frames[o] = true
				case "audio", "video", "source":
					media[o] = true
				}
			}
		}
	}
	n.Frames = sortedOrigins(frames)
	n.Media = sortedOrigins(media)
	return n
}

// originOf returns the origin of the https URL u, and false for any
// other URL, and for one whose host is not ASCII letters, digits, dots
// and hyphens: a security policy names a host only so, so a frame from
// any other is left for the policy to block.
func originOf(u string) (Origin, bool) {
	p, err := url.Parse(u)
	if err != nil || !strings.EqualFold(p.Scheme, "https") {
		return Origin{}, false
	}
	host := strings.ToLower(p.Hostname())
	if host == "" || strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.-") != "" {
		return Origin{}, false
	}
	if port := p.Port(); port != "" && port != "443" {
		host += ":" + port
	}
	return Origin{s: "https://" + host}, true
}

// sortedOrigins returns the origins of set, sorted.
func sortedOrigins(set map[Origin]bool) []Origin {
	if len(set) == 0 {
		return nil
	}
	out := make([]Origin, 0, len(set))
	for o := range set {
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b Origin) int { return strings.Compare(a.s, b.s) })
	return out
}

// NeedsOf returns what h needs of the page that shows it: whether it
// holds a style attribute, and the origins of its frames and media. Maths
// and Code are false: only Render knows them.
func NeedsOf(h HTML) Needs {
	return needsOf(h.s)
}

// Union returns the needs of n and m together.
func (n Needs) Union(m Needs) Needs {
	return n.union(m)
}

// union returns the needs of a and b together.
func (n Needs) union(m Needs) Needs {
	join := func(a, b []Origin) []Origin {
		set := map[Origin]bool{}
		for _, o := range slices.Concat(a, b) {
			set[o] = true
		}
		return sortedOrigins(set)
	}
	return Needs{
		Maths:  n.Maths || m.Maths,
		Code:   n.Code || m.Code,
		Styles: n.Styles || m.Styles,
		Frames: join(n.Frames, m.Frames),
		Media:  join(n.Media, m.Media),
	}
}
