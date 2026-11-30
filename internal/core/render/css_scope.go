// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"

	"github.com/tdewolff/parse/v2/css"
)

// areaSelector is the selector of the blog's area.
const areaSelector = "." + BlogAreaClass

// The compounds that stand for the area itself when a selector outside
// every style rule starts with them: at the top of a stylesheet, & and
// :scope are :root.
const (
	areaTypes   = "html body"
	areaClasses = "root scope"
)

// The selector functions whose conditions are matched against elements
// other than the subject and the compounds before it: a rule holding one
// could match or not by what the page holds outside the area, and with
// url() send that to a server. No writer keeps them.
const (
	// outsideFunctions always look outside: :has() at later siblings and
	// descendants, :host(), :host-context() and ::part() across shadow
	// trees.
	outsideFunctions = "has( host( host-context( part("
	// listFunctions take a selector list; one holding a combinator
	// reaches the ancestors and siblings of the element they test.
	listFunctions = "is( where( not( matches( -webkit-any( -moz-any("
)

// complexSelector is one selector of a list: its compound selectors and
// the combinators between them.
type complexSelector struct {
	// lead is a combinator written before the first compound, as in
	// "> p", or "".
	lead string
	// parts are the compounds, each its tokens.
	parts [][]cssToken
	// combs are the combinators: combs[i] joins parts[i] and
	// parts[i+1]. Each is " ", ">", "+", "~" or "||".
	combs []string
}

// combinatorOf returns the combinator tk is, or "" for none.
func combinatorOf(tk cssToken) string {
	switch {
	case tk.kind == css.WhitespaceToken:
		return " "
	case tk.kind == css.ColumnToken:
		return "||"
	case tk.is(css.DelimToken, ">"), tk.is(css.DelimToken, "+"), tk.is(css.DelimToken, "~"):
		return tk.text
	}
	return ""
}

// splitComplex returns item, one selector of a list, as its compounds
// and combinators, and false when it is empty, ends with a combinator or
// has two in a row.
func splitComplex(item []cssToken) (complexSelector, bool) {
	var (
		c       complexSelector
		cur     []cssToken
		pending string
		depth   int
	)
	for _, tk := range trimSpace(item) {
		if depth == 0 {
			if comb := combinatorOf(tk); comb != "" {
				switch {
				case comb == " ":
					if pending == "" {
						pending = comb
					}
				case pending != "" && pending != " ":
					return complexSelector{}, false
				default:
					pending = comb
				}
				continue
			}
		}
		if pending != "" {
			if len(cur) == 0 {
				c.lead = pending
			} else {
				c.parts = append(c.parts, cur)
				c.combs = append(c.combs, pending)
				cur = nil
			}
			pending = ""
		}
		cur = append(cur, tk)
		if _, ok := closer(tk); ok {
			depth++
		} else if isCloser(tk.kind) {
			depth--
		}
	}
	if pending != "" || len(cur) == 0 {
		return complexSelector{}, false
	}
	c.parts = append(c.parts, cur)
	return c, true
}

// serial returns the selector from compound from on, written with no
// space around a combinator but the descendant one.
func (c complexSelector) serial(from int) string {
	var b strings.Builder
	for i := from; i < len(c.parts); i++ {
		if i > from {
			b.WriteString(c.combs[i-1])
		}
		for _, tk := range c.parts[i] {
			b.WriteString(tk.text)
		}
	}
	return b.String()
}

// descends reports whether comb keeps what follows it inside what comes
// before it: the descendant and child combinators.
func descends(comb string) bool {
	return comb == " " || comb == ">"
}

// isArea reports whether part, a compound at the start of a selector
// outside every style rule, stands for the area itself: html, body,
// :root, :scope or &.
func isArea(part []cssToken) bool {
	switch len(part) {
	case 1:
		return part[0].kind == css.IdentToken && slices.Contains(strings.Fields(areaTypes), strings.ToLower(cssUnescape(part[0].text))) ||
			part[0].is(css.DelimToken, "&")
	case 2:
		return part[0].kind == css.ColonToken && part[1].kind == css.IdentToken &&
			slices.Contains(strings.Fields(areaClasses), strings.ToLower(cssUnescape(part[1].text)))
	}
	return false
}

// splitList returns toks split at each comma outside every block.
func splitList(toks []cssToken) [][]cssToken {
	var (
		items [][]cssToken
		start int
		depth int
	)
	for i, tk := range toks {
		switch {
		case tk.kind == css.CommaToken && depth == 0:
			items = append(items, toks[start:i])
			start = i + 1
		case isCloser(tk.kind):
			depth--
		default:
			if _, ok := closer(tk); ok {
				depth++
			}
		}
	}
	return append(items, toks[start:])
}

// selectorList rewrites each selector of prelude with one, keeps those
// it keeps, and returns them joined, whether any may match the area
// itself, and whether any is left.
func selectorList(prelude []cssToken, one func([]cssToken) (string, areaReach, bool)) (string, areaReach, bool) {
	if !preludeOK(prelude) {
		return "", areaInside, false
	}
	var kept []string
	reach := areaInside
	for _, item := range splitList(prelude) {
		if readsOutside(item) {
			continue
		}
		s, r, ok := one(item)
		if !ok {
			continue
		}
		kept = append(kept, s)
		if r == areaMaybe {
			reach = areaMaybe
		}
	}
	return strings.Join(kept, ","), reach, len(kept) > 0
}

// topSelectors rewrites the selectors of a style rule outside every
// style rule and @scope, so each matches only inside the area.
func topSelectors(prelude []cssToken) (string, areaReach, bool) {
	return selectorList(prelude, topSelector)
}

// topSelector rewrites item, one selector outside every style rule and
// @scope. A run of compounds at its start that stand for the area,
// joined by descendant or child combinators, becomes .blog-area, when
// what follows is joined to it by one of those or nothing follows;
// every other selector is prefixed with ".blog-area ", so it matches
// only inside the area. One that starts with a combinator is removed.
func topSelector(item []cssToken) (string, areaReach, bool) {
	c, ok := splitComplex(item)
	if !ok || c.lead != "" {
		return "", areaInside, false
	}
	run := 0
	for run < len(c.parts) && isArea(c.parts[run]) && (run == 0 || descends(c.combs[run-1])) {
		run++
	}
	switch {
	case run == len(c.parts):
		return areaSelector, areaMaybe, true
	case run > 0 && descends(c.combs[run-1]):
		return areaSelector + c.combs[run-1] + c.serial(run), areaInside, true
	}
	return areaSelector + " " + c.serial(0), areaInside, true
}

// nestedSelectors rewrites the selectors of a style rule at p, inside a
// style rule or @scope.
func nestedSelectors(prelude []cssToken, p cssPlace) (string, areaReach, bool) {
	return selectorList(prelude, func(item []cssToken) (string, areaReach, bool) {
		return nestedSelector(item, p)
	})
}

// anchors reports whether part, a compound, holds an anchor outside
// every block in it, and whether it holds one inside a block. The anchor
// is &, the parent's elements, and inside @scope also :scope, its root.
func anchors(part []cssToken, p cssPlace) (bool, bool) {
	top, deep := false, false
	depth := 0
	for i, tk := range part {
		anchor := tk.is(css.DelimToken, "&") ||
			(p.kind == placeScoped || p.kind == placeScopeRoot) && tk.kind == css.ColonToken && i+1 < len(part) &&
				part[i+1].kind == css.IdentToken && strings.ToLower(cssUnescape(part[i+1].text)) == "scope" &&
				(i == 0 || part[i-1].kind != css.ColonToken)
		switch {
		case anchor && depth == 0:
			top = true
		case anchor:
			deep = true
		}
		if _, ok := closer(tk); ok {
			depth++
		} else if isCloser(tk.kind) {
			depth--
		}
	}
	return top, deep
}

// nestedSelector rewrites item, one selector at p, inside a style rule
// or @scope, where it matches relative to the anchor's elements, which
// match only in the area, or, when p's reach is areaMaybe, may be the
// area itself. A selector with no anchor is made explicitly relative to
// it, as the browser reads it. It is kept when what it matches stays
// inside the anchor's element, or inside that element's parent while the
// anchor is never the area; it is removed when its anchor is only inside
// a pseudo-class, as in :not(&), which matches anywhere, or when a
// compound but * comes before its first anchor. When the anchor may be
// the area, it is removed too when a sibling combinator comes before
// the first anchor, or an anchor's compound tests its place among its
// siblings.
func nestedSelector(item []cssToken, p cssPlace) (string, areaReach, bool) {
	c, ok := splitComplex(item)
	if !ok {
		return "", areaInside, false
	}
	first, last, deep := -1, -1, false
	for i, part := range c.parts {
		top, inside := anchors(part, p)
		if top {
			if first < 0 {
				first = i
			}
			last = i
		}
		deep = deep || inside
	}
	if last < 0 {
		switch {
		case deep:
			return "", areaInside, false
		case c.lead == "":
			return "& " + c.serial(0), areaInside, true
		case c.lead == ">" || p.reach == areaInside:
			return "&" + c.lead + c.serial(0), areaInside, true
		}
		return "", areaInside, false
	}
	if c.lead != "" || p.kind != placeScopeRoot && !parserReadsNested(c) {
		return "", areaInside, false
	}
	// A compound before the first anchor is matched against the
	// anchor's ancestors or earlier siblings, which reach outside the
	// area, as html[data-theme=dark] & would: only *, which matches any
	// element, may stand there.
	for _, part := range c.parts[:first] {
		if len(part) != 1 || !part[0].is(css.DelimToken, "*") {
			return "", areaInside, false
		}
	}
	if p.reach == areaMaybe {
		// When the anchor may be the area, a sibling combinator before
		// it reaches the area's earlier siblings, and a structural
		// pseudo-class on it tests the area's place among them: both
		// are outside the area.
		for _, comb := range c.combs[:first] {
			if !descends(comb) {
				return "", areaInside, false
			}
		}
		for _, part := range c.parts {
			if top, _ := anchors(part, p); top && structural(part) {
				return "", areaInside, false
			}
		}
	}
	if last == len(c.parts)-1 {
		return c.serial(0), p.reach, true
	}
	if !descends(c.combs[last]) && p.reach == areaMaybe {
		return "", areaInside, false
	}
	return c.serial(0), areaInside, true
}

// parserReadsNested reports whether c, a selector inside a style rule,
// starts as tdewolff's parser needs to read the rule as a nested one
// rather than a broken declaration: with a name or a delimiter, but *
// before anything but a name, a delimiter or a combinator other than ||,
// which the parser joins to it, as it does to what follows a space. A selector it can't read is removed, so
// what is kept reads the same to every parser after this one.
func parserReadsNested(c complexSelector) bool {
	first := c.parts[0]
	tk := first[0]
	switch {
	case tk.kind == css.IdentToken:
		return true
	case tk.is(css.DelimToken, "*") && len(first) == 1 && len(c.combs) > 0 && c.combs[0] == " ":
		next := c.parts[1][0]
		return next.kind == css.IdentToken || next.kind == css.DelimToken
	case tk.is(css.DelimToken, "*") && len(first) == 1:
		return len(c.combs) == 0 || c.combs[0] != "||"
	case tk.is(css.DelimToken, "*"):
		return first[1].kind == css.IdentToken || first[1].kind == css.DelimToken
	}
	return tk.kind == css.DelimToken
}

// scopePrelude rewrites a @scope rule's prelude, (root) to (limit), with
// either part left out, so the root and the limit are selectors of the
// area, and the root is the area when it is left out. It returns false
// when the prelude is not of that form or a part keeps no selector.
func scopePrelude(prelude []cssToken) (string, bool) {
	toks := trimSpace(prelude)
	root, i := areaSelector, 0
	if len(toks) > 0 && toks[0].kind == css.LeftParenthesisToken {
		inner, next := group(toks, 0)
		s, _, ok := topSelectors(inner)
		if !ok {
			return "", false
		}
		root, i = s, next
	}
	for i < len(toks) && toks[i].kind == css.WhitespaceToken {
		i++
	}
	if i == len(toks) {
		return "(" + root + ")", true
	}
	switch {
	case toks[i].kind == css.IdentToken && strings.ToLower(cssUnescape(toks[i].text)) == "to":
		i++
		for i < len(toks) && toks[i].kind == css.WhitespaceToken {
			i++
		}
		if i == len(toks) || toks[i].kind != css.LeftParenthesisToken {
			return "", false
		}
	case toks[i].kind == css.FunctionToken && strings.ToLower(cssUnescape(toks[i].text)) == "to(":
	default:
		return "", false
	}
	inner, next := group(toks, i)
	limit, _, ok := topSelectors(inner)
	if !ok || next != len(toks) {
		return "", false
	}
	return "(" + root + ") to (" + limit + ")", true
}

// group returns the tokens inside the block toks[i] opens, and the index
// after the token that closes it. scan has checked every block closes.
func group(toks []cssToken, i int) ([]cssToken, int) {
	depth := 0
	for j := i; j < len(toks); j++ {
		if _, ok := closer(toks[j]); ok {
			depth++
		} else if isCloser(toks[j].kind) {
			depth--
			if depth == 0 {
				return toks[i+1 : j], j + 1
			}
		}
	}
	return toks[i+1:], len(toks)
}

// readsOutside reports whether item, one selector, holds a condition
// matched against elements other than its subject and its compounds:
// one of outsideFunctions, :host, :nth-child() or :nth-last-child() with
// "of", or one of listFunctions with a combinator in its argument.
func readsOutside(item []cssToken) bool {
	for i, tk := range item {
		name := strings.ToLower(cssUnescape(tk.text))
		switch {
		case tk.kind == css.IdentToken && name == "host" && i > 0 && item[i-1].kind == css.ColonToken:
			return true
		case tk.kind != css.FunctionToken:
		case slices.Contains(strings.Fields(outsideFunctions), name):
			return true
		case strings.HasPrefix(name, "nth-"):
			inner, _ := group(item, i)
			if slices.ContainsFunc(inner, func(a cssToken) bool {
				return a.kind == css.IdentToken && strings.ToLower(cssUnescape(a.text)) == "of"
			}) {
				return true
			}
		case slices.Contains(strings.Fields(listFunctions), name):
			inner, _ := group(item, i)
			for _, arg := range splitList(inner) {
				// An argument that is no selector, such as a lone +, is
				// refused too, as it can't be shown to hold no combinator.
				c, ok := splitComplex(arg)
				if !ok && len(trimSpace(arg)) > 0 || len(c.parts) > 1 || c.lead != "" {
					return true
				}
			}
		}
	}
	return false
}

// structuralPrefixes and structuralClasses name the pseudo-classes that
// test an element's place among its siblings.
const (
	structuralPrefixes = "nth- first- last- only-"
	structuralClasses  = "empty"
)

// structural reports whether part, a compound, holds a pseudo-class
// that tests the element's place among its siblings, such as
// :nth-child() or :first-child, outside every block in it.
func structural(part []cssToken) bool {
	depth := 0
	for i, tk := range part {
		if depth == 0 && i > 0 && part[i-1].kind == css.ColonToken &&
			(tk.kind == css.IdentToken || tk.kind == css.FunctionToken) {
			name := strings.TrimSuffix(strings.ToLower(cssUnescape(tk.text)), "(")
			if name == structuralClasses || slices.ContainsFunc(strings.Fields(structuralPrefixes), func(p string) bool {
				return strings.HasPrefix(name, p)
			}) {
				return true
			}
		}
		if _, ok := closer(tk); ok {
			depth++
		} else if isCloser(tk.kind) {
			depth--
		}
	}
	return false
}
