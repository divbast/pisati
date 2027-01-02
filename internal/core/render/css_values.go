// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tdewolff/parse/v2/css"
)

// The parts of values blog CSS loses. Each is matched in lower case
// after every CSS escape is read, so u\72l( is url(.
const (
	// loaderFunctions are the functions other than url() that load what
	// a URL names, or draw another element: no writer keeps them.
	// -webkit-image-set( and -webkit-cross-fade( hold two of them.
	loaderFunctions = "image( image-set( cross-fade( element( src( paint("
	// conditionFunctions choose a value by a condition on the page, and
	// light-dark() by the reader's theme: with a URL in the value, which
	// is chosen tells a server how the page outside the area is. No
	// writer keeps the first; light-dark() is kept only without a URL,
	// in colourProperties.
	conditionFunctions = "if( style("
	themeFunction      = "light-dark("
	// colourProperties take light-dark(): they take a colour, as every
	// property whose name ends in -color does. fill and stroke take a
	// URL too, so light-dark() is kept in none of them beside one.
	colourProperties = "color fill stroke"
	// substitutionFunctions stand for a value the CSS does not hold: a
	// custom property's, which may be one the page sets outside the area,
	// an attribute's, or the browser's own. A declaration holding one is
	// valid or not by that value, so one that also loads a URL would tell
	// a server of it. No writer keeps the two together, and no custom
	// property holds a URL for one to stand for.
	substitutionFunctions = "var( attr( env("
	// scriptFunctions run script in old browsers: no writer keeps them.
	scriptFunctions = "expression("
	// scriptProperties run script in old browsers: no writer keeps them.
	scriptProperties = "behavior -moz-binding"
)

// The names a writer's @font-face and @counter-style can't take, each in
// lower case: a writer's rule of that name would change Pisati's own
// text outside the area, as both are named for the whole page.
const (
	// genericFamilies are CSS's generic font families.
	genericFamilies = "serif sans-serif monospace cursive fantasy system-ui ui-serif ui-sans-serif " +
		"ui-monospace ui-rounded math emoji fangsong"
	// cssWideKeywords are the values every property takes, and default,
	// which CSS keeps.
	cssWideKeywords = "inherit initial unset revert revert-layer default"
	// pisatiFontFamilies are the families Pisati's own stylesheets name,
	// separated by commas, as web/css names them.
	pisatiFontFamilies = "-apple-system,arial,bitstream charter,cambria,cascadia code,charter,consolas," +
		"dejavu sans mono,georgia,helvetica neue,liberation mono,menlo,monospace,noto sans,noto serif," +
		"roboto,sans-serif,segoe ui,segoe ui mono,serif,sf mono,sitka text,system-ui,ui-monospace,ui-serif"
	// predefinedCounterStyles are CSS Counter Styles' predefined ones,
	// which lists use by default and Pisati's stylesheets may name.
	predefinedCounterStyles = "decimal decimal-leading-zero arabic-indic armenian upper-armenian " +
		"lower-armenian bengali cambodian khmer cjk-decimal devanagari georgian gujarati gurmukhi hebrew " +
		"kannada lao malayalam mongolian myanmar oriya persian lower-roman upper-roman tamil telugu thai " +
		"tibetan lower-alpha lower-latin upper-alpha upper-latin lower-greek hiragana hiragana-iroha " +
		"katakana katakana-iroha disc circle square disclosure-open disclosure-closed cjk-earthly-branch " +
		"cjk-heavenly-stem cjk-ideographic japanese-informal japanese-formal korean-hangul-formal " +
		"korean-hanja-informal korean-hanja-formal simp-chinese-informal simp-chinese-formal " +
		"trad-chinese-informal trad-chinese-formal ethiopic-numeric none"
)

// refusedCounterStyles returns the counter style names a writer's
// @counter-style can't take.
func refusedCounterStyles() []string {
	return strings.Fields(predefinedCounterStyles + " " + cssWideKeywords)
}

// familyOf returns what value, an @font-face's font-family, names: one
// quoted name, or one made of words, that is the writer's own, or a name
// no writer may take; or familyRefused for any other value.
func familyOf(value []cssToken) familyName {
	value = trimSpace(value)
	var words []string
	for _, tk := range value {
		switch {
		case tk.kind == css.StringToken && len(value) == 1:
			words = strings.Fields(strings.Trim(cssUnescape(tk.text), `"'`))
		case tk.kind == css.IdentToken:
			words = append(words, cssUnescape(tk.text))
		case tk.kind != css.WhitespaceToken:
			return familyRefused
		}
	}
	family := strings.ToLower(strings.Join(words, " "))
	switch {
	case family == "",
		slices.Contains(strings.Fields(genericFamilies+" "+cssWideKeywords), family),
		slices.Contains(strings.Split(pisatiFontFamilies, ","), family):
		return familyRefused
	}
	return familyOwn
}

// declSite is where a declaration sits.
type declSite uint8

const (
	// The zero declSite, which has no name, is a style rule, or an
	// at-rule other than @font-face.
	_ declSite = iota
	// siteFontFace is @font-face, whose src loads a font.
	siteFontFace
)

// declOptions are what decides whether a declaration is kept: the
// writer's trust, and where it sits.
type declOptions struct {
	trust Trust
	site  declSite
}

// declaration reads a declaration, name: value, up to its ; or the }
// after it, and returns it as kept, or "" when it is removed, and true.
// It returns false, having read nothing, when the tokens are no
// declaration: they hold no colon after a name, or, but for a custom
// property, a { at the outermost level, so they are a nested style rule.
func (r *rewriter) declaration(o declOptions) (string, bool, error) {
	start := r.pos
	name := r.peek()
	if name.kind != css.IdentToken && name.kind != css.CustomPropertyNameToken {
		return "", false, nil
	}
	r.advance()
	r.skipSpace()
	if r.peek().kind != css.ColonToken {
		r.pos = start
		return "", false, nil
	}
	r.advance()
	value, found, err := r.value(name)
	if err != nil || !found {
		r.pos = start
		return "", false, err
	}
	if r.peek().kind == css.SemicolonToken {
		r.advance()
	}
	decl, remote := filterDeclaration(name, value, o)
	if remote {
		r.remote = true
	}
	if o.site == siteFontFace && strings.ToLower(cssUnescape(name.text)) == "font-family" && r.family != familyRefused {
		r.family = familyOf(value)
	}
	return decl, true, nil
}

// value reads a declaration's value up to the ; or } after it, which it
// leaves to be read. Unless name is a custom property's, a { at the outermost
// level means the tokens are a style rule: it returns false.
func (r *rewriter) value(name cssToken) ([]cssToken, bool, error) {
	custom := name.kind == css.CustomPropertyNameToken
	start := r.pos
	var open []css.TokenType
	for {
		tk := r.peek()
		if tk.kind == css.ErrorToken {
			return nil, false, &CSSSyntaxError{Line: tk.line}
		}
		if len(open) == 0 {
			switch {
			case tk.kind == css.SemicolonToken || tk.kind == css.RightBraceToken:
				return r.toks[start:r.pos], true, nil
			case tk.kind == css.LeftBraceToken && !custom:
				return nil, false, nil
			}
		}
		if c, ok := closer(tk); ok {
			open = append(open, c)
		} else if isCloser(tk.kind) {
			if len(open) == 0 || open[len(open)-1] != tk.kind {
				return nil, false, &CSSSyntaxError{Line: tk.line}
			}
			open = open[:len(open)-1]
		}
		r.advance()
	}
}

// filterDeclaration returns the declaration name: value as kept with o,
// or "" when it is removed, and whether it is a kept @font-face src that
// loads a URL. Beside what the constants above name, it removes a custom
// property whose value holds url(, for every writer.
func filterDeclaration(name cssToken, value []cssToken, o declOptions) (string, bool) {
	prop := strings.ToLower(cssUnescape(name.text))
	// A name spelt with an escape, such as -\-x, is a custom property
	// too.
	custom := strings.HasPrefix(prop, "--")
	value = trimSpace(value)
	if declarationRefused(prop, custom, value, o) {
		return "", false
	}
	text := strings.ToLower(cssUnescape(serialise(value)))
	loads := strings.Contains(text, "url(")
	if valueRefused(text, prop, custom, loads, value) {
		return "", false
	}
	if loads && !urlsKept(value, o) {
		return "", false
	}
	return name.text + ":" + serialise(value), loads && o.site == siteFontFace && prop == "src"
}

// declarationRefused reports whether the declaration of the property prop,
// a custom one when custom, is removed by its name or by the tokens of
// its value: a script property, an empty value, tokens a kept value never
// holds, or a @font-face src that is not for TrustRich.
func declarationRefused(prop string, custom bool, value []cssToken, o declOptions) bool {
	ranges := o.site == siteFontFace && prop == "unicode-range"
	switch {
	case slices.Contains(strings.Fields(scriptProperties), prop),
		len(value) == 0 && !custom,
		!plainTokens(value) && (!ranges || !plainTokens(withoutRanges(value))),
		o.site == siteFontFace && prop == "src" && o.trust != TrustRich:
		return true
	}
	return false
}

// valueRefused reports whether the value of the property prop is removed
// for the functions it holds. text is the value in lower case, unescaped
// and serialised, and loads whether it holds url(.
func valueRefused(text, prop string, custom, loads bool, value []cssToken) bool {
	switch {
	case containsAny(text, strings.Fields(scriptFunctions)), containsAny(text, strings.Fields(loaderFunctions)),
		holdsFunction(value, strings.Fields(conditionFunctions)),
		holdsFunction(value, []string{themeFunction}) && (loads || !colourProperty(prop)),
		loads && (custom || holdsFunction(value, strings.Fields(substitutionFunctions))):
		return true
	}
	return false
}

// urlsKept reports whether value, which holds url(, may be kept with o:
// only for TrustRich, and only when each URL is a plain https one. Any
// trust but TrustRich gets the safe set, so a value that is none of the
// constants fails closed.
func urlsKept(value []cssToken, o declOptions) bool {
	if o.trust != TrustRich {
		return false
	}
	for _, tk := range value {
		if strings.Contains(strings.ToLower(cssUnescape(tk.text)), "url(") && !httpsURLToken(tk) {
			return false
		}
	}
	return true
}

// colourProperty reports whether prop, a property's name in lower case
// with its escapes read, takes a colour: one of colourProperties, or a
// name ending in -color. A custom property never does, as it may stand
// for any value.
func colourProperty(prop string) bool {
	return !strings.HasPrefix(prop, "--") &&
		(slices.Contains(strings.Fields(colourProperties), prop) || strings.HasSuffix(prop, "-color"))
}

// holdsFunction reports whether toks hold a function named one of
// names, each with its (, in lower case after unescaping.
func holdsFunction(toks []cssToken, names []string) bool {
	return slices.ContainsFunc(toks, func(tk cssToken) bool {
		return tk.kind == css.FunctionToken && slices.Contains(names, strings.ToLower(cssUnescape(tk.text)))
	})
}

// plainTokens reports whether toks hold none of the tokens a kept value
// or prelude never holds: a lone backslash, which escapes whatever is
// written after it; <!-- and -->; braces and semicolons, which end a
// block or a declaration; and a unicode range, such as u+a, which
// browsers now read as a name, a + and more, but for @font-face's
// unicode-range, which declOptions allows.
func plainTokens(toks []cssToken) bool {
	for _, tk := range toks {
		switch {
		case tk.isDelim(`\`), tk.kind == css.UnicodeRangeToken,
			tk.kind == css.CDOToken, tk.kind == css.CDCToken,
			tk.kind == css.LeftBraceToken, tk.kind == css.RightBraceToken,
			tk.kind == css.SemicolonToken:
			return false
		}
	}
	return true
}

// withoutRanges returns toks without their unicode ranges.
func withoutRanges(toks []cssToken) []cssToken {
	var kept []cssToken
	for _, tk := range toks {
		if tk.kind != css.UnicodeRangeToken {
			kept = append(kept, tk)
		}
	}
	return kept
}

// preludeOK reports whether toks, a selector or an at-rule's prelude,
// may be kept: plain tokens that load nothing and run nothing.
func preludeOK(toks []cssToken) bool {
	if !plainTokens(toks) {
		return false
	}
	text := strings.ToLower(cssUnescape(serialise(toks)))
	return !strings.Contains(text, "url(") && !containsAny(text, strings.Fields(scriptFunctions)) && !containsAny(text, strings.Fields(loaderFunctions))
}

// httpsURLToken reports whether tk is url() written plainly, holding an
// absolute https URL.
func httpsURLToken(tk cssToken) bool {
	if tk.kind != css.URLToken || len(tk.text) < 5 || !strings.EqualFold(tk.text[:4], "url(") ||
		!strings.HasSuffix(tk.text, ")") {
		return false
	}
	inner := strings.Trim(tk.text[4:len(tk.text)-1], " \t\n")
	if inner != "" && (inner[0] == '"' || inner[0] == '\'') {
		if len(inner) < 2 || inner[len(inner)-1] != inner[0] {
			return false
		}
		inner = inner[1 : len(inner)-1]
	}
	return httpsURL(cssUnescape(inner))
}

// httpsURL reports whether u is an absolute https URL with a host, and
// holds no white space, control character or backslash, which browsers
// read otherwise than they are written.
func httpsURL(u string) bool {
	if strings.ContainsFunc(u, func(c rune) bool { return c <= ' ' || c == 0x7f || c == '\\' }) {
		return false
	}
	p, err := url.Parse(u)
	return err == nil && p.Scheme == "https" && p.Host != ""
}

// cssUnescape returns s with each CSS escape replaced by the character
// it stands for, as CSS Syntax reads them: a backslash and up to six hex
// digits, with one white space after them, is that code point, or
// U+FFFD for zero, a surrogate or one past U+10FFFF; a backslash before a
// line feed is nothing; one before any other character is that
// character; and one at the end is U+FFFD.
func cssUnescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			i++
			continue
		}
		i++
		if i == len(s) {
			b.WriteRune(utf8.RuneError)
			break
		}
		c, next, kept := escapeAt(s, i)
		if kept {
			b.WriteRune(c)
		}
		i = next
	}
	return b.String()
}

// escapeAt reads the escape of s whose backslash is just before s[i], and
// i is less than len(s). It returns the character it stands for, the
// index after the escape, and false for a backslash before a line feed,
// which stands for nothing.
func escapeAt(s string, i int) (c rune, next int, kept bool) {
	if s[i] == '\n' {
		return 0, i + 1, false
	}
	j := i
	for j < len(s) && j-i < 6 && isHex(s[j]) {
		j++
	}
	if j == i {
		c, n := utf8.DecodeRuneInString(s[i:])
		return c, i + n, true
	}
	// Six hex digits are at most 0xFFFFFF, which a rune holds.
	for _, d := range s[i:j] {
		c = c<<4 | hexValue(d)
	}
	if c == 0 || !utf8.ValidRune(c) {
		c = utf8.RuneError
	}
	if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
		j++
	}
	return c, j, true
}

// hexValue returns the value of d, a hex digit.
func hexValue(d rune) rune {
	switch {
	case d <= '9':
		return d - '0'
	case d >= 'a':
		return d - 'a' + 10
	}
	return d - 'A' + 10
}

// isHex reports whether c is a hex digit.
func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
