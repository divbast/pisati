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

// The pseudo-classes and pseudo-elements a kept selector may hold, each
// as it is written, in lower case, a functional one with its (. A
// selector holding any other is removed, a browser's own (-moz-…,
// -webkit-…) among them: what a pseudo-class not listed here tests,
// such as :has() or :host, may be outside the area, and a rule that
// matches by it could, with url(), send that to a server.
const (
	// statePseudos test the element's own state.
	statePseudos = ":hover :active :focus :focus-visible :focus-within :link :visited :any-link :target " +
		":checked :disabled :enabled :required :optional :valid :invalid :in-range :out-of-range " +
		":placeholder-shown :read-only :read-write :default :indeterminate :open"
	// wordPseudos take words: a language, or a direction.
	wordPseudos = ":lang( :dir("
	// listPseudos take selectors, each kept only with no combinator,
	// which would reach the ancestors and siblings of the element they
	// test, and with no pseudo-class but these.
	listPseudos = ":is( :where( :not( :matches("
	// structuralPseudos test the element's place among its siblings or
	// in the page. On the area itself that place is outside the area,
	// so nestedSelector removes them there.
	structuralPseudos = ":nth-child( :nth-last-child( :nth-of-type( :nth-last-of-type( :first-child :last-child " +
		":only-child :first-of-type :last-of-type :only-of-type :empty :root :scope"
	// elementPseudos are the pseudo-elements.
	elementPseudos = "::before ::after ::marker ::placeholder ::selection ::first-line ::first-letter ::backdrop " +
		"::file-selector-button"
	// legacyElements are the pseudo-elements CSS 2 wrote with one colon,
	// as browsers still read them.
	legacyElements = ":before :after :first-line :first-letter"
	// allowedPseudos is the whole list.
	allowedPseudos = statePseudos + " " + wordPseudos + " " + listPseudos + " " + structuralPseudos + " " +
		elementPseudos + " " + legacyElements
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
		if !pseudosAllowed(item) {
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
// siblings or in the page, however deep in :not() and the like.
func nestedSelector(item []cssToken, p cssPlace) (string, areaReach, bool) {
	c, ok := splitComplex(item)
	if !ok {
		return "", areaInside, false
	}
	first, last, deep := anchorSpan(c, p)
	if last < 0 {
		return unanchoredSelector(c, p, deep)
	}
	// A selector that starts with a custom property's name, such as
	// --&, reads to a parser as a custom property with no colon, even
	// straight inside @scope, so it is removed there too.
	if c.lead != "" || c.parts[0][0].kind == css.CustomPropertyNameToken ||
		p.kind != placeScopeRoot && !parserReadsNested(c) {
		return "", areaInside, false
	}
	// A compound before the first anchor is matched against the
	// anchor's ancestors or earlier siblings, which reach outside the
	// area, as html[data-theme=dark] & would: only *, which matches any
	// element, may stand there.
	if !onlyStars(c.parts[:first]) {
		return "", areaInside, false
	}
	if p.reach == areaMaybe && !staysInsideArea(c, p, first) {
		return "", areaInside, false
	}
	if last == len(c.parts)-1 {
		return c.serial(0), p.reach, true
	}
	if !descends(c.combs[last]) && p.reach == areaMaybe {
		return "", areaInside, false
	}
	return c.serial(0), areaInside, true
}

// anchorSpan returns the index of the first and of the last of c's
// compounds that hold an anchor at p, or -1 for both when none does, and
// whether an anchor sits inside a pseudo-class of any compound.
func anchorSpan(c complexSelector, p cssPlace) (first, last int, deep bool) {
	first, last = -1, -1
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
	return first, last, deep
}

// unanchoredSelector rewrites c, a selector at p that holds no anchor of
// its own: it is made relative to the anchor, unless an anchor sits
// inside a pseudo-class, or the combinator that leads it reaches out of
// the anchor's element.
func unanchoredSelector(c complexSelector, p cssPlace, deep bool) (string, areaReach, bool) {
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

// onlyStars reports whether each of parts is a lone *.
func onlyStars(parts [][]cssToken) bool {
	for _, part := range parts {
		if len(part) != 1 || !part[0].is(css.DelimToken, "*") {
			return false
		}
	}
	return true
}

// staysInsideArea reports whether c, whose anchor may be the area and
// whose first anchor is compound first, reaches nothing outside the area
// before it. A sibling combinator before the anchor reaches the area's
// earlier siblings, and a structural pseudo-class on it, or inside :not()
// and the like on it, tests the area's place among them.
func staysInsideArea(c complexSelector, p cssPlace, first int) bool {
	for _, comb := range c.combs[:first] {
		if !descends(comb) {
			return false
		}
	}
	for _, part := range c.parts {
		if top, _ := anchors(part, p); top && structural(part, p) {
			return false
		}
	}
	return true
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
	i = skipWhitespace(toks, i)
	if i == len(toks) {
		return "(" + root + ")", true
	}
	i, ok := limitStart(toks, i)
	if !ok {
		return "", false
	}
	inner, next := group(toks, i)
	limit, _, ok := topSelectors(inner)
	if !ok || next != len(toks) {
		return "", false
	}
	return "(" + root + ") to (" + limit + ")", true
}

// skipWhitespace returns the index of the first token of toks from i on
// that is not white space.
func skipWhitespace(toks []cssToken, i int) int {
	for i < len(toks) && toks[i].kind == css.WhitespaceToken {
		i++
	}
	return i
}

// limitStart returns the index of the token that opens the limit of a
// @scope prelude, whose "to" is the token toks[i]: the parenthesis after
// the word, or the token itself when it is the function to(. It returns
// false when the prelude has no limit there.
func limitStart(toks []cssToken, i int) (int, bool) {
	switch {
	case toks[i].kind == css.IdentToken && strings.ToLower(cssUnescape(toks[i].text)) == "to":
		i = skipWhitespace(toks, i+1)
		if i == len(toks) || toks[i].kind != css.LeftParenthesisToken {
			return 0, false
		}
		return i, true
	case toks[i].kind == css.FunctionToken && strings.ToLower(cssUnescape(toks[i].text)) == "to(":
		return i, true
	}
	return 0, false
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

// pseudoFrame is what the tokens pseudosAllowed reads are inside.
type pseudoFrame uint8

const (
	// frameSelector is the selector itself.
	frameSelector pseudoFrame = iota
	// frameList is the argument of one of listPseudos.
	frameList
	// frameWords is the argument of one of wordPseudos.
	frameWords
	// frameNth is the argument of an :nth-…() of structuralPseudos.
	frameNth
	// frameAttribute is an attribute selector, from [ to ].
	frameAttribute
)

// pseudoScan is where pseudosAllowed is in one frame.
type pseudoScan struct {
	frame pseudoFrame
	// compound is whether the selector being read in a frameList holds
	// a token yet, and spaced whether white space follows it: a token
	// after that would be joined to it by the descendant combinator.
	compound, spaced bool
}

// pseudosAllowed reports whether item, one selector, holds only the
// pseudo-classes and pseudo-elements of allowedPseudos, each with an
// argument of its kind: selectors with no combinator for listPseudos,
// names and strings for wordPseudos, and an An+B with no "of" for the
// :nth-…() ones. A pseudo-element is allowed only outside every
// function. It also returns false for a function or a parenthesis that
// follows no colon, which no selector holds. It reads item once, however
// deep its functions are.
func pseudosAllowed(item []cssToken) bool {
	stack := []pseudoScan{{frame: frameSelector}}
	for i := 0; i < len(item); i++ {
		tk := item[i]
		top := &stack[len(stack)-1]
		switch {
		case top.frame == frameAttribute && tk.kind == css.RightBracketToken,
			top.frame != frameAttribute && top.frame != frameSelector && tk.kind == css.RightParenthesisToken:
			stack = stack[:len(stack)-1]
			continue
		case isCloser(tk.kind):
			return false
		}
		opened, read, ok := top.token(item[i:])
		if !ok {
			return false
		}
		i += read - 1
		if opened != frameSelector {
			stack = append(stack, pseudoScan{frame: opened})
		}
	}
	return len(stack) == 1
}

// token reads the token rest starts with, in the frame s is in. It
// returns the frame the token opens, or frameSelector when it opens none;
// how many tokens it read; and false when a kept selector can't hold it.
func (s *pseudoScan) token(rest []cssToken) (pseudoFrame, int, bool) {
	tk := rest[0]
	switch s.frame {
	case frameAttribute:
		// An attribute selector holds no block and no colon.
		_, opens := closer(tk)
		return frameSelector, 1, !opens && tk.kind != css.ColonToken
	case frameWords:
		return frameSelector, 1, tk.of(css.IdentToken, css.StringToken, css.CommaToken, css.WhitespaceToken)
	case frameNth:
		return frameSelector, 1, nthToken(tk)
	case frameSelector, frameList:
	}
	return s.selectorToken(rest)
}

// nthToken reports whether tk may stand in the argument of an :nth-…()
// pseudo-class: part of An+B, such as 2n, + and 1, or even, but never
// "of", which is followed by a selector matched against the siblings.
func nthToken(tk cssToken) bool {
	switch {
	case tk.of(css.NumberToken, css.DimensionToken, css.WhitespaceToken),
		tk.is(css.DelimToken, "+"), tk.is(css.DelimToken, "-"):
		return true
	}
	return tk.kind == css.IdentToken && strings.ToLower(cssUnescape(tk.text)) != "of"
}

// selectorToken reads the token rest starts with, in a selector or the
// argument of one of listPseudos, with the name after it when it is a
// colon. It returns the frame they open, or frameSelector when they
// open none; how many tokens it read; and false when a kept selector
// can't hold them.
func (s *pseudoScan) selectorToken(rest []cssToken) (pseudoFrame, int, bool) {
	tk := rest[0]
	if s.frame == frameList {
		if read, ok, done := s.listToken(tk); done {
			return frameSelector, read, ok
		}
	}
	switch {
	case tk.kind == css.LeftBracketToken:
		return frameAttribute, 1, true
	case tk.of(css.FunctionToken, css.LeftParenthesisToken, css.LeftBraceToken):
		return frameSelector, 0, false
	case tk.kind != css.ColonToken:
		return frameSelector, 1, true
	case len(rest) < 2:
		return frameSelector, 0, false
	}
	return s.pseudoToken(rest)
}

// listToken reads the token tk in the argument of one of listPseudos,
// which may end a selector there: white space and a comma do. done is
// whether tk is read, with how many tokens and whether a kept selector
// can hold it; otherwise tk starts or continues a compound.
func (s *pseudoScan) listToken(tk cssToken) (read int, ok, done bool) {
	switch {
	case tk.kind == css.WhitespaceToken:
		s.spaced = s.compound
		return 1, true, true
	case tk.kind == css.CommaToken:
		s.compound, s.spaced = false, false
		return 1, true, true
	case s.spaced || combinatorOf(tk) != "":
		return 0, false, true
	}
	s.compound = true
	return 0, true, false
}

// pseudoToken reads the colon rest starts with, and the name after it,
// of a pseudo-class or a pseudo-element. It returns the frame they open,
// or frameSelector when they open none; how many tokens it read; and
// false when a kept selector can't hold them.
func (s *pseudoScan) pseudoToken(rest []cssToken) (pseudoFrame, int, bool) {
	name := ":" + strings.ToLower(cssUnescape(rest[1].text))
	listed := func(list string) bool { return slices.Contains(strings.Fields(list), name) }
	switch {
	case rest[1].kind == css.ColonToken:
		ok := s.frame == frameSelector && len(rest) > 2 && rest[2].kind == css.IdentToken &&
			slices.Contains(strings.Fields(elementPseudos), "::"+strings.ToLower(cssUnescape(rest[2].text)))
		return frameSelector, 3, ok
	case rest[1].kind == css.IdentToken:
		return frameSelector, 2, listed(statePseudos+" "+structuralPseudos) || s.frame == frameSelector && listed(legacyElements)
	case rest[1].kind != css.FunctionToken:
	case listed(listPseudos):
		return frameList, 2, true
	case listed(wordPseudos):
		return frameWords, 2, true
	case listed(structuralPseudos):
		return frameNth, 2, true
	}
	return frameSelector, 0, false
}

// structural reports whether part, a compound that holds an anchor at
// p, also holds one of structuralPseudos, at any depth, as in
// &:not(:first-child). The :scope that is itself the anchor, outside
// every block inside @scope, is not counted.
func structural(part []cssToken, p cssPlace) bool {
	depth := 0
	for i, tk := range part {
		if i > 0 && part[i-1].kind == css.ColonToken && tk.of(css.IdentToken, css.FunctionToken) {
			name := ":" + strings.ToLower(cssUnescape(tk.text))
			anchor := depth == 0 && name == ":scope" && (p.kind == placeScoped || p.kind == placeScopeRoot) &&
				(i < 2 || part[i-2].kind != css.ColonToken)
			if !anchor && slices.Contains(strings.Fields(structuralPseudos), name) {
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
