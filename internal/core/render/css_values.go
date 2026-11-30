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
	// scriptFunctions run script in old browsers: no writer keeps them.
	scriptFunctions = "expression("
	// scriptProperties run script in old browsers: no writer keeps them.
	scriptProperties = "behavior -moz-binding"
)

// declSite is where a declaration sits.
type declSite uint8

const (
	// siteStyle is a style rule, or an at-rule other than @font-face.
	siteStyle declSite = iota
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
// loads a URL.
func filterDeclaration(name cssToken, value []cssToken, o declOptions) (string, bool) {
	prop := strings.ToLower(cssUnescape(name.text))
	value = trimSpace(value)
	switch {
	case slices.Contains(strings.Fields(scriptProperties), prop),
		len(value) == 0 && name.kind != css.CustomPropertyNameToken,
		!plainTokens(value),
		o.site == siteFontFace && prop == "src" && o.trust != TrustRich:
		return "", false
	}
	text := strings.ToLower(cssUnescape(serialise(value)))
	if containsAny(text, strings.Fields(scriptFunctions)) || containsAny(text, strings.Fields(loaderFunctions)) {
		return "", false
	}
	loads := strings.Contains(text, "url(")
	if loads {
		// Any trust but TrustRich gets the safe set, so a value that is
		// none of the constants fails closed.
		if o.trust != TrustRich {
			return "", false
		}
		for _, tk := range value {
			if strings.Contains(strings.ToLower(cssUnescape(tk.text)), "url(") && !httpsURLToken(tk) {
				return "", false
			}
		}
	}
	return name.text + ":" + serialise(value), loads && o.site == siteFontFace && prop == "src"
}

// plainTokens reports whether toks hold none of the tokens a kept value
// or prelude never holds: a lone backslash, which escapes whatever is
// written after it; <!-- and -->; and braces and semicolons, which end
// a block or a declaration.
func plainTokens(toks []cssToken) bool {
	for _, tk := range toks {
		switch {
		case tk.is(css.DelimToken, `\`),
			tk.kind == css.CDOToken, tk.kind == css.CDCToken,
			tk.kind == css.LeftBraceToken, tk.kind == css.RightBraceToken,
			tk.kind == css.SemicolonToken:
			return false
		}
	}
	return true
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
		if s[i] == '\n' {
			i++
			continue
		}
		j := i
		for j < len(s) && j-i < 6 && isHex(s[j]) {
			j++
		}
		if j == i {
			c, n := utf8.DecodeRuneInString(s[i:])
			b.WriteRune(c)
			i += n
			continue
		}
		// Six hex digits are at most 0xFFFFFF, which a rune holds.
		var c rune
		for _, d := range s[i:j] {
			c = c<<4 | hexValue(d)
		}
		if c == 0 || !utf8.ValidRune(c) {
			c = utf8.RuneError
		}
		b.WriteRune(c)
		i = j
		if i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			i++
		}
	}
	return b.String()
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
