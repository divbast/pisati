// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

// MaxCSSBytes is the longest custom CSS a blog may have, in bytes.
const MaxCSSBytes = 64 << 10

// BlogAreaClass is the class of the element that holds a blog's own
// area. Every rule RewriteCSS keeps matches only that element or what is
// inside it.
const BlogAreaClass = "blog-area"

// BlogFrameClass is the class of the element around BlogAreaClass's,
// whose rules are Pisati's alone: no blog rule selects it, and no
// writer's class names it.
const BlogFrameClass = "blog-frame"

// The ways RewriteCSS refuses. Each is returned as it is, or inside a
// CSSSyntaxError, so its message is fixed and never holds the CSS.
var (
	// ErrCSSTooLong is CSS of more than MaxCSSBytes bytes.
	ErrCSSTooLong = errors.New("the CSS is longer than " + strconv.Itoa(MaxCSSBytes) + " bytes")
	// ErrCSSSyntax is CSS that can't be read. RewriteCSS returns it as a
	// *CSSSyntaxError, which says on which line.
	ErrCSSSyntax = errors.New("the CSS can't be read")
)

// CSSSyntaxError is CSS that can't be read, with the line of the first
// token that can't be, counted from 1.
type CSSSyntaxError struct {
	// Line is the line, counted from 1. A carriage return, a form feed
	// and a carriage return before a line feed each end one, as in CSS.
	Line int
}

// Error returns a fixed message with the line, never the CSS.
func (e *CSSSyntaxError) Error() string {
	return ErrCSSSyntax.Error() + " at line " + strconv.Itoa(e.Line)
}

// Is reports whether target is ErrCSSSyntax.
func (e *CSSSyntaxError) Is(target error) bool {
	return target == ErrCSSSyntax
}

// BlogCSS is a blog's custom CSS as RewriteCSS leaves it. The zero
// BlogCSS is a blog with none.
type BlogCSS struct {
	// text is the whole rewritten CSS, or "" for none.
	text string
	// remoteFonts is whether a kept @font-face loads a URL.
	remoteFonts bool
}

// Text returns the rewritten CSS, all of it inside one @layer custom
// rule, or "" for the zero BlogCSS.
func (b BlogCSS) Text() string {
	return b.text
}

// RemoteFonts reports whether a kept @font-face loads a font from a URL.
func (b BlogCSS) RemoteFonts() bool {
	return b.remoteFonts
}

// IsZero reports whether b holds no CSS.
func (b BlogCSS) IsZero() bool {
	return b.text == ""
}

// RewriteCSS returns src, a blog's custom CSS, rewritten for a writer of
// trust t, so that every rule it keeps matches only the element of class
// BlogAreaClass or what is inside it:
//
//   - a selector that starts with html, body, :root, :scope or &, or a
//     run of them joined by spaces or >, starts with .blog-area instead;
//     every other is prefixed with ".blog-area ". Nested rules stay
//     nested, made explicitly relative to their parent, and one whose
//     match could leave the area is removed.
//   - @media, @supports, @container, @layer, @starting-style and @scope
//     are kept, with the same rules inside; @scope's root and limit are
//     rewritten as selectors are, and a missing root is .blog-area. A
//     @container that asks for more than the nearest container's size
//     is removed.
//   - A selector keeps only the pseudo-classes and pseudo-elements on
//     one list; one holding any other is removed.
//   - @keyframes, @font-face, @counter-style and @font-palette-values are
//     kept as they are, but those named pisati-…, with their
//     declarations checked; every other at-rule is removed.
//   - A declaration that loads a URL is removed, except, for TrustRich,
//     url() of an absolute https URL; so is a safe writer's @font-face
//     src; and expression(), behavior and -moz-binding for everyone.
//   - Comments are dropped, and white space is kept as one space, or
//     none where no token needs it.
//
// The result is inside one @layer custom rule. Any trust but TrustRich
// is treated as TrustSafe. CSS longer than MaxCSSBytes is refused with
// ErrCSSTooLong; CSS that can't be read, such as a block never closed,
// a closing bracket with none open, or a declaration with no colon, with
// a *CSSSyntaxError.
func RewriteCSS(src string, t Trust) (BlogCSS, error) {
	if len(src) > MaxCSSBytes {
		return BlogCSS{}, ErrCSSTooLong
	}
	toks, err := lexCSS(normaliseCSS(src))
	if err != nil {
		return BlogCSS{}, err
	}
	r := &rewriter{toks: toks, trust: t}
	if err := r.ruleList(cssPlace{kind: placeTop}, endAtEOF); err != nil {
		return BlogCSS{}, err
	}
	if len(r.out) == 0 {
		return BlogCSS{}, nil
	}
	return BlogCSS{text: "@layer custom{" + string(r.out) + "}", remoteFonts: r.remote}, nil
}

// normaliseCSS returns s as a browser reads it before it tokenizes: each
// byte that is not UTF-8, and each NUL, as U+FFFD, and each carriage
// return, carriage return and line feed, and form feed as one line feed.
func normaliseCSS(s string) string {
	s = strings.ToValidUTF8(s, "�")
	return strings.NewReplacer("\x00", "�", "\r\n", "\n", "\r", "\n", "\f", "\n").Replace(s)
}

// cssToken is one token of a stylesheet: its type, its text as written,
// and the line it starts on. A comment is a whitespace token, and a run
// of them one.
type cssToken struct {
	kind css.TokenType
	text string
	line int
}

// of reports whether tk is of one of kinds.
func (tk cssToken) of(kinds ...css.TokenType) bool {
	return slices.Contains(kinds, tk.kind)
}

// isDelim reports whether tk is the delimiter s.
func (tk cssToken) isDelim(s string) bool {
	return tk.kind == css.DelimToken && tk.text == s
}

// lexCSS returns s's tokens, ended by one ErrorToken on the last line. A
// comment left open, a string with a line break in it and a broken url()
// are refused, each at its line.
func lexCSS(s string) ([]cssToken, error) {
	l := css.NewLexer(parse.NewInputString(s))
	toks := make([]cssToken, 0, len(s)/4)
	line := 1
	// Each token the lexer returns reads at least one byte, so this
	// bounds the loop however it behaves.
	for range len(s) + 1 {
		kind, data := l.Next()
		if kind == css.ErrorToken {
			break
		}
		text := string(data)
		if kind == css.BadStringToken || kind == css.BadURLToken ||
			kind == css.CommentToken && (len(text) < 4 || !strings.HasSuffix(text, "*/")) {
			return nil, &CSSSyntaxError{Line: line}
		}
		if kind == css.CommentToken {
			kind = css.WhitespaceToken
		}
		next := line + strings.Count(text, "\n")
		if kind == css.WhitespaceToken {
			if n := len(toks); n > 0 && toks[n-1].kind == css.WhitespaceToken {
				line = next
				continue
			}
			text = " "
		}
		toks = append(toks, cssToken{kind: kind, text: text, line: line})
		line = next
	}
	return append(toks, cssToken{kind: css.ErrorToken, line: line}), nil
}

// placeKind is where in a stylesheet a rule sits, which says how its
// selectors are rewritten.
type placeKind uint8

const (
	// placeTop is outside every style rule and @scope: selectors are
	// made to start with .blog-area.
	placeTop placeKind = iota
	// placeNested is inside a style rule: selectors are relative to the
	// parent rule's.
	placeNested
	// placeScopeRoot is directly inside @scope, or an at-rule there:
	// selectors are relative to the scope's root.
	placeScopeRoot
	// placeScoped is inside a style rule inside @scope: selectors are
	// relative to the parent rule's, and :scope is the scope's root.
	placeScoped
	// placeNone is where no rule is kept: a list of descriptors.
	placeNone
)

// areaReach is whether the elements a rule matches may include the
// blog's area itself, rather than only what is inside it.
type areaReach uint8

const (
	// areaInside is a rule that matches only what is inside the area.
	areaInside areaReach = iota
	// areaMaybe is a rule that may match the area itself.
	areaMaybe
)

// cssPlace is where a rule sits: its kind, and whether its parent may be
// the area itself.
type cssPlace struct {
	kind  placeKind
	reach areaReach
}

// listEnd is how a list of rules ends.
type listEnd uint8

const (
	// endAtEOF is the stylesheet itself, which ends with its text.
	endAtEOF listEnd = iota
	// endAtBrace is a block, which ends with a closing brace.
	endAtBrace
)

// declForm is how a block writes the declarations directly inside it.
type declForm uint8

const (
	// declsPlain writes them as they are: a style rule's block.
	declsPlain declForm = iota
	// declsWrapped writes each run of them inside &{…}: the block of an
	// at-rule nested in a style rule or @scope, where they apply to the
	// parent's elements as & does.
	declsWrapped
)

// rewriter reads a stylesheet's tokens and writes what it keeps.
type rewriter struct {
	toks  []cssToken
	pos   int
	trust Trust
	// out is what is kept so far.
	out []byte
	// remote is whether a kept @font-face loads a URL.
	remote bool
	// family is what the @font-face being read names its family.
	family familyName
}

// familyName is what an @font-face names its font family.
type familyName uint8

const (
	// familyNone is no name: the @font-face does nothing, and is removed.
	familyNone familyName = iota
	// familyOwn is a name of the writer's own.
	familyOwn
	// familyRefused is a name no writer may take, or a value that is not
	// one name: the @font-face is removed.
	familyRefused
)

// mark is a point in the output, to go back to when what follows it is
// removed.
type mark struct {
	n      int
	remote bool
}

// mark returns the point the output is at.
func (r *rewriter) mark() mark {
	return mark{n: len(r.out), remote: r.remote}
}

// reset removes what was written since m.
func (r *rewriter) reset(m mark) {
	r.out = r.out[:m.n]
	r.remote = m.remote
}

// write writes s.
func (r *rewriter) write(s string) {
	r.out = append(r.out, s...)
}

// peek returns the token at the current position: the final ErrorToken
// once every other is read.
func (r *rewriter) peek() cssToken {
	return r.toks[r.pos]
}

// advance moves past the current token, never past the final one.
func (r *rewriter) advance() {
	if r.pos < len(r.toks)-1 {
		r.pos++
	}
}

// skipSpace moves past white space.
func (r *rewriter) skipSpace() {
	for r.peek().kind == css.WhitespaceToken {
		r.advance()
	}
}

// stopSet is which tokens end a scan, at the outermost level.
type stopSet uint8

const (
	// stopSemicolon ends a scan at ;.
	stopSemicolon stopSet = 1 << iota
	// stopOpen ends a scan at {, which otherwise opens a block.
	stopOpen
	// stopClose ends a scan at }, which otherwise closes nothing.
	stopClose
)

// closer returns the token that closes the block tk opens, and true; or
// false when tk opens none.
func closer(tk cssToken) (css.TokenType, bool) {
	switch {
	case tk.of(css.LeftParenthesisToken, css.FunctionToken):
		return css.RightParenthesisToken, true
	case tk.of(css.LeftBracketToken):
		return css.RightBracketToken, true
	case tk.of(css.LeftBraceToken):
		return css.RightBraceToken, true
	}
	return css.ErrorToken, false
}

// isCloser reports whether k closes a block.
func isCloser(k css.TokenType) bool {
	return k == css.RightParenthesisToken || k == css.RightBracketToken || k == css.RightBraceToken
}

// scan reads tokens up to one of stops at the outermost level, which it
// leaves to be read, and returns them and that token. Inside the
// tokens, every block must close with the token that matches it. The end
// of the text before a stop, or a closing token that matches no block,
// is refused at its line.
func (r *rewriter) scan(stops stopSet) ([]cssToken, cssToken, error) {
	start := r.pos
	var open []css.TokenType
	for {
		tk := r.peek()
		if tk.kind == css.ErrorToken {
			return nil, tk, &CSSSyntaxError{Line: tk.line}
		}
		if len(open) == 0 {
			switch {
			case tk.kind == css.SemicolonToken && stops&stopSemicolon != 0,
				tk.kind == css.LeftBraceToken && stops&stopOpen != 0,
				tk.kind == css.RightBraceToken && stops&stopClose != 0:
				return r.toks[start:r.pos], tk, nil
			}
		}
		if c, ok := closer(tk); ok {
			open = append(open, c)
		} else if isCloser(tk.kind) {
			if len(open) == 0 || open[len(open)-1] != tk.kind {
				return nil, tk, &CSSSyntaxError{Line: tk.line}
			}
			open = open[:len(open)-1]
		}
		r.advance()
	}
}

// skipBlock moves past the rest of a block whose { is read, and its }.
func (r *rewriter) skipBlock() error {
	if _, _, err := r.scan(stopClose); err != nil {
		return err
	}
	r.advance()
	return nil
}

// ruleList reads a list of rules at place p, up to the end that end
// names, and writes what it keeps.
func (r *rewriter) ruleList(p cssPlace, end listEnd) error {
	for {
		r.skipSpace()
		tk := r.peek()
		switch {
		case tk.of(css.ErrorToken):
			if end == endAtBrace {
				return &CSSSyntaxError{Line: tk.line}
			}
			return nil
		case tk.of(css.RightBraceToken):
			if end == endAtEOF {
				return &CSSSyntaxError{Line: tk.line}
			}
			r.advance()
			return nil
		case tk.of(css.CDOToken, css.CDCToken):
			r.advance()
		case tk.of(css.AtKeywordToken):
			if err := r.atRule(p); err != nil {
				return err
			}
		default:
			if err := r.styleRule(p); err != nil {
				return err
			}
		}
	}
}

// styleRule reads a style rule at place p, and writes it with its
// selectors rewritten, unless none is left.
func (r *rewriter) styleRule(p cssPlace) error {
	start := r.peek()
	prelude, stop, err := r.scan(stopSemicolon | stopOpen | stopClose)
	if err != nil {
		return err
	}
	if stop.kind != css.LeftBraceToken {
		return &CSSSyntaxError{Line: start.line}
	}
	r.advance()
	var (
		sel   string
		reach areaReach
		ok    bool
	)
	if p.kind == placeTop {
		sel, reach, ok = topSelectors(prelude)
	} else {
		sel, reach, ok = nestedSelectors(prelude, p)
	}
	child := cssPlace{kind: placeNested, reach: reach}
	if p.kind == placeScoped || p.kind == placeScopeRoot {
		child = cssPlace{kind: placeScoped, reach: areaMaybe}
	}
	m := r.mark()
	r.write(sel + "{")
	if err := r.block(child, declsPlain); err != nil {
		return err
	}
	r.write("}")
	if !ok {
		r.reset(m)
	}
	return nil
}

// block reads the rest of a style rule's block, or of an at-rule's
// nested at place p, whose { is read: declarations, nested style rules
// and at-rules, up to its }. It writes declarations as form says.
func (r *rewriter) block(p cssPlace, form declForm) error {
	// between is what to write before the next item: ";" after a
	// declaration, "}" to close a run of wrapped ones.
	between := ""
	for {
		r.skipSpace()
		tk := r.peek()
		switch {
		case tk.of(css.ErrorToken):
			return &CSSSyntaxError{Line: tk.line}
		case tk.of(css.SemicolonToken):
			r.advance()
			continue
		case tk.of(css.RightBraceToken):
			r.advance()
			if form == declsWrapped && between != "" {
				r.write("}")
			}
			return nil
		}
		m := r.mark()
		if tk.kind != css.AtKeywordToken {
			next, found, err := r.blockDeclaration(form, between)
			if err != nil {
				return err
			}
			if found {
				between = next
				continue
			}
		}
		kept, err := r.blockNestedRule(p, form, between, m, tk)
		if err != nil {
			return err
		}
		if kept {
			between = ""
		}
	}
}

// blockDeclaration reads a declaration at the next item of a block, and
// writes it as form says after what between holds. It returns what to
// write before the next item, and whether the item was a declaration at
// all, kept or not.
func (r *rewriter) blockDeclaration(form declForm, between string) (next string, found bool, err error) {
	decl, found, err := r.declaration(declOptions{trust: r.trust})
	if err != nil {
		return between, false, err
	}
	if !found || decl == "" {
		return between, found, nil
	}
	switch {
	case form == declsPlain:
		r.write(between)
	case between == "":
		r.write("&{")
	default:
		r.write(";")
	}
	r.write(decl)
	return ";", true, nil
}

// blockNestedRule reads the nested at-rule or style rule at the next item
// of a block at place p, after closing what between holds. m is the mark
// before the item, and tk is its first token. It returns whether the rule
// kept anything; when it kept
// nothing, the output is as it was before the item.
func (r *rewriter) blockNestedRule(p cssPlace, form declForm, between string, m mark, tk cssToken) (bool, error) {
	if form == declsWrapped && between != "" {
		r.write("}")
	} else {
		r.write(between)
	}
	n := len(r.out)
	var err error
	if tk.kind == css.AtKeywordToken {
		err = r.atRule(p)
	} else {
		err = r.styleRule(p)
	}
	if err != nil {
		return false, err
	}
	if len(r.out) == n {
		// Nothing was kept, so what came before it is still open.
		r.reset(m)
		return false, nil
	}
	return true, nil
}

// descriptors reads the rest of a block of declarations alone, whose {
// is read, up to its }, and writes the declarations kept with o. An
// at-rule inside is removed; anything else is refused.
func (r *rewriter) descriptors(o declOptions) error {
	var kept []string
	for {
		r.skipSpace()
		tk := r.peek()
		switch {
		case tk.of(css.ErrorToken):
			return &CSSSyntaxError{Line: tk.line}
		case tk.of(css.SemicolonToken):
			r.advance()
			continue
		case tk.of(css.RightBraceToken):
			r.advance()
			r.write(strings.Join(kept, ";"))
			return nil
		case tk.of(css.AtKeywordToken):
			if err := r.atRule(cssPlace{kind: placeNone}); err != nil {
				return err
			}
			continue
		}
		decl, found, err := r.declaration(o)
		if err != nil {
			return err
		}
		if !found {
			return &CSSSyntaxError{Line: tk.line}
		}
		if decl != "" {
			kept = append(kept, decl)
		}
	}
}

// keyframes reads the rest of a @keyframes block, whose { is read, and
// writes each keyframe whose selector is only keywords, percentages and
// commas.
func (r *rewriter) keyframes() error {
	for {
		r.skipSpace()
		tk := r.peek()
		switch {
		case tk.of(css.ErrorToken):
			return &CSSSyntaxError{Line: tk.line}
		case tk.of(css.RightBraceToken):
			r.advance()
			return nil
		case tk.of(css.AtKeywordToken):
			if err := r.atRule(cssPlace{kind: placeNone}); err != nil {
				return err
			}
			continue
		}
		prelude, stop, err := r.scan(stopSemicolon | stopOpen | stopClose)
		if err != nil {
			return err
		}
		if stop.kind != css.LeftBraceToken {
			return &CSSSyntaxError{Line: tk.line}
		}
		r.advance()
		m := r.mark()
		r.write(serialise(prelude) + "{")
		if err := r.descriptors(declOptions{trust: r.trust}); err != nil {
			return err
		}
		r.write("}")
		if !keyframeSelector(prelude) {
			r.reset(m)
		}
	}
}

// keyframeSelector reports whether toks, a keyframe's selector, is only
// keywords, percentages, commas and white space, and not empty.
func keyframeSelector(toks []cssToken) bool {
	if len(trimSpace(toks)) == 0 {
		return false
	}
	for _, tk := range toks {
		if !tk.of(css.IdentToken, css.PercentageToken, css.CommaToken, css.WhitespaceToken) {
			return false
		}
	}
	return true
}

// The at-rules RewriteCSS keeps, by what is inside them.
const (
	// groupRules hold rules, rewritten as at the place the at-rule sits.
	groupRules = "media supports container layer starting-style"
	// namedRules are kept as they are, but for a name starting pisati-,
	// and only outside every style rule.
	namedRules = "keyframes counter-style font-palette-values"
)

// atRule reads an at-rule at place p and writes it if it is kept.
func (r *rewriter) atRule(p cssPlace) error {
	at := r.peek()
	name := strings.ToLower(cssUnescape(at.text[1:]))
	r.advance()
	prelude, stop, err := r.scan(stopSemicolon | stopOpen | stopClose)
	if err != nil {
		return err
	}
	prelude = trimSpace(prelude)
	switch {
	case stop.of(css.SemicolonToken):
		r.advance()
		r.layerStatement(name, prelude, p)
		return nil
	case stop.of(css.RightBraceToken):
		// An at-rule with no block ends where its parent's does.
		return nil
	}
	r.advance()
	switch {
	case p.kind == placeNone || !preludeOK(prelude):
		return r.skipBlock()
	case slices.Contains(strings.Fields(groupRules), name):
		return r.groupRule(name, prelude, p)
	case name == "scope":
		return r.scopeRule(prelude)
	case p.kind != placeTop:
		return r.skipBlock()
	case name == "font-face" && len(prelude) == 0:
		return r.fontFace()
	case slices.Contains(strings.Fields(namedRules), name) && ownName(prelude, name):
		return r.namedRule(name, prelude)
	}
	return r.skipBlock()
}

// layerStatement writes a @layer statement, which has no block, when it
// sits at the top and names its layers.
func (r *rewriter) layerStatement(name string, prelude []cssToken, p cssPlace) {
	if name == "layer" && p.kind == placeTop && len(prelude) > 0 && preludeOK(prelude) {
		r.write("@layer " + serialise(prelude) + ";")
	}
}

// fontFace reads the rest of a @font-face rule, whose { is read, and
// writes it when it defines a font family of Pisati's own.
func (r *rewriter) fontFace() error {
	m := r.mark()
	r.family = familyNone
	r.write("@font-face{")
	if err := r.descriptors(declOptions{trust: r.trust, site: siteFontFace}); err != nil {
		return err
	}
	r.write("}")
	if r.family != familyOwn {
		r.reset(m)
	}
	return nil
}

// namedRule reads the rest of the named rule name, whose { is read, with
// the own name in prelude, and writes it as it is.
func (r *rewriter) namedRule(name string, prelude []cssToken) error {
	r.write("@" + name + " " + prelude[0].text + "{")
	var err error
	if name == "keyframes" {
		err = r.keyframes()
	} else {
		err = r.descriptors(declOptions{trust: r.trust})
	}
	if err != nil {
		return err
	}
	r.write("}")
	return nil
}

// groupRule reads the rest of the group rule name, whose { is read, at
// place p, and writes it with the rules inside it rewritten.
func (r *rewriter) groupRule(name string, prelude []cssToken, p cssPlace) error {
	if name == "starting-style" && len(prelude) > 0 || name == "container" && !sizeQuery(prelude) {
		return r.skipBlock()
	}
	head := "@" + name
	if len(prelude) > 0 {
		head += " " + serialise(prelude)
	}
	r.write(head + "{")
	var err error
	if p.kind == placeTop {
		err = r.ruleList(p, endAtBrace)
	} else {
		err = r.block(p, declsWrapped)
	}
	if err != nil {
		return err
	}
	r.write("}")
	return nil
}

// The words a @container query that is kept may hold.
const (
	// sizeFeatures are the features of a container's size, with the
	// min- and max- forms of those that take a range.
	sizeFeatures = "width height inline-size block-size aspect-ratio orientation " +
		"min-width max-width min-height max-height min-inline-size max-inline-size " +
		"min-block-size max-block-size min-aspect-ratio max-aspect-ratio"
	// sizeValues are the values orientation takes.
	sizeValues = "portrait landscape"
	// queryWords join and negate the conditions of a query.
	queryWords = "and or not"
)

// sizeQuery reports whether prelude, a @container rule's, asks only for
// the size of the nearest container: conditions in parentheses, each
// holding only sizeFeatures, numbers, lengths and comparisons, joined by
// queryWords. It returns false for any other, which could match by what
// the page holds outside the area: one that names a container, which
// may be one of Pisati's own around the area, and style(),
// scroll-state() and anchored() queries, as for every other function.
func sizeQuery(prelude []cssToken) bool {
	depth, conditions := 0, 0
	for _, tk := range prelude {
		word := strings.ToLower(cssUnescape(tk.text))
		switch {
		case tk.kind == css.WhitespaceToken:
		case tk.kind == css.LeftParenthesisToken:
			depth++
			conditions++
		case tk.kind == css.RightParenthesisToken:
			depth--
		case tk.kind == css.IdentToken && slices.Contains(strings.Fields(queryWords), word):
		case depth == 0:
			return false
		case tk.kind == css.IdentToken && slices.Contains(strings.Fields(sizeFeatures+" "+sizeValues), word),
			tk.of(css.NumberToken, css.DimensionToken, css.ColonToken),
			tk.kind == css.DelimToken && strings.ContainsAny(tk.text, "<>=/"):
		default:
			return false
		}
	}
	return conditions > 0
}

// scopeRule reads the rest of a @scope rule, whose { is read, and writes
// it with its root and limit rewritten as selectors, unless they are
// not of @scope's form or no selector is left in them.
func (r *rewriter) scopeRule(prelude []cssToken) error {
	head, ok := scopePrelude(prelude)
	if !ok {
		return r.skipBlock()
	}
	r.write("@scope " + head + "{")
	if err := r.block(cssPlace{kind: placeScopeRoot, reach: areaMaybe}, declsWrapped); err != nil {
		return err
	}
	r.write("}")
	return nil
}

// ownName reports whether prelude, the prelude of the named at-rule
// name, is one name and not one of Pisati's own, which start pisati-.
func ownName(prelude []cssToken, name string) bool {
	if len(prelude) != 1 {
		return false
	}
	tk := prelude[0]
	switch {
	case tk.kind == css.IdentToken,
		tk.kind == css.CustomPropertyNameToken && name == "font-palette-values",
		tk.kind == css.StringToken && name == "keyframes":
	default:
		return false
	}
	n := strings.ToLower(cssUnescape(tk.text))
	if name == "counter-style" && slices.Contains(refusedCounterStyles(), n) {
		return false
	}
	n = strings.TrimLeft(n, "\"'-")
	return !strings.HasPrefix(n, "pisati-")
}

// trimSpace returns toks without white space at either end.
func trimSpace(toks []cssToken) []cssToken {
	for len(toks) > 0 && toks[0].kind == css.WhitespaceToken {
		toks = toks[1:]
	}
	for len(toks) > 0 && toks[len(toks)-1].kind == css.WhitespaceToken {
		toks = toks[:len(toks)-1]
	}
	return toks
}

// serialise returns toks as written, white space as one space, with none
// at either end.
func serialise(toks []cssToken) string {
	var b strings.Builder
	for _, tk := range trimSpace(toks) {
		b.WriteString(tk.text)
	}
	return b.String()
}
