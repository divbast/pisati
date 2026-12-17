// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The values the allow-list admits. A length may be negative only in
// voffset, the one attribute MathML Core lets move content; voffset and
// mathsize are also bounded (see placement).
var (
	lengthValue = regexp.MustCompile(`^(\d+(\.\d+)?|\.\d+)(em|ex|pt|px|mu|%)?$`)
	offsetValue = regexp.MustCompile(`^-?(\d+(\.\d+)?|\.\d+)(em|pt)$`)
	sizeValue   = regexp.MustCompile(`^(\d+(\.\d+)?|\.\d+)(em|%)$`)
	hexColour   = regexp.MustCompile(`^#[0-9A-Fa-f]{3,8}$`)
	namedColour = regexp.MustCompile(`^[A-Za-z]+$`)
	levelValue  = regexp.MustCompile(`^\+?\d{1,3}$`)
	spanValue   = regexp.MustCompile(`^[1-9]\d{0,2}$`)
)

const (
	// texEncoding is the one encoding an annotation may have.
	texEncoding = "application/x-tex"
	// eqnSpanClass is the class of the one span the allow-list admits.
	eqnSpanClass = "tml-eqn"
)

// Check parses mathml as XML, strictly, and checks it against the
// allow-list: MathML Core's elements and attributes, as Temml writes
// them, with values of the forms they take. It returns the document
// written afresh, every text and attribute value escaped, with only one
// change: class tokens that are not Temml's or the output pass's are
// dropped, and a class left empty with them. Anything else outside the
// allow-list is refused with an error wrapping [ErrUnchecked] that names
// the element or attribute, never the text or a value.
//
// The allow-list:
//   - the root is one math element, and holds no other;
//   - elements: annotation, math, merror, mfrac, mi, mmultiscripts, mn,
//     mo, mover, mpadded, mphantom, mprescripts, mroot, mrow, ms, mspace,
//     msqrt, mstyle, msub, msubsup, msup, mtable, mtd, mtext, mtr, munder,
//     munderover and semantics, which are MathML Core's but for a,
//     maction and annotation-xml; menclose, with notation; and an empty
//     span of class tml-eqn, with no other attribute, directly inside
//     mtext;
//   - annotation only directly inside semantics, holding only text, and
//     only with encoding="application/x-tex";
//   - on every element class, dir (ltr, rtl), displaystyle,
//     mathbackground, mathcolor, mathsize, mathvariant (normal only) and
//     scriptlevel; on math, display (block, inline); on mo, accent, fence,
//     form (prefix, infix, postfix), largeop, lspace, maxsize, minsize,
//     movablelimits, rspace, separator, stretchy and symmetric; on mover,
//     munder and munderover, accent and accentunder; on mfrac,
//     linethickness; on mspace and mpadded, width, height, depth, lspace
//     and voffset; on mtd, columnspan and rowspan (1 to 999);
//   - a length is a number, with em, ex, pt, px, mu or % or no unit, and
//     never negative, but for voffset, which is in em or pt, between
//     -20 em and 20 em or -200 pt and 200 pt; a mathsize is in em or %,
//     as Temml writes it, at most 20 em or 2,000 %; a scriptlevel is never
//     negative;
//   - along each path from the root, with 10 pt read as 1 em, the font
//     a mathsize sets is at most 20 times the math element's, and the
//     voffsets add up to at most 20 em of the math element's font (a
//     voffset in em counted at the font it is in); a colour is #, then 3 to 8 hex digits, or
//     a name of letters only; a boolean is true or false.
func Check(mathml string) (string, error) {
	root, err := parse(mathml)
	if err != nil {
		return "", err
	}
	checked, err := check(root)
	if err != nil {
		return "", err
	}
	return checked.String(), nil
}

// check checks root, a parsed document, against the allow-list, and
// returns it with the class tokens outside the list dropped.
func check(root element) (element, error) {
	if root.name != "math" {
		return element{}, unchecked("element", root.name)
	}
	return checkElement(root, "", placement{scale: 1})
}

// ptPerEm reads a size in pt as em: 10 pt to the em, so that Temml's
// size caps, 20 em and 200 pt, are one cap.
const ptPerEm = 10

// percentPerEm reads a mathsize in % as a factor of the font size.
const percentPerEm = 100

// placement is how far an element's ancestors have moved it and how
// they have scaled its font, both in em of the math element's font.
// Each voffset and mathsize is bounded on its own, and so is their
// effect along each path from the root: nested voffsets add up, and a
// voffset in em grows with the font a mathsize sets.
type placement struct {
	// offset is the sum of the size of every voffset from the root to
	// here, in em of the math element's font.
	offset float64
	// scale is the font size here, as a factor of the math element's.
	scale float64
}

// place returns the placement of el, whose parent's is p, refusing a
// mathsize that would make the font more than 20 times the math
// element's, and a voffset that would move el, with its ancestors' moves
// added, more than 20 em of the math element's font. A mathsize, in em
// or %, scales the parent's font. Both attributes have already passed
// allowedAttr.
func place(el element, p placement) (placement, error) {
	for _, a := range el.attrs {
		if a.name != "mathsize" {
			continue
		}
		n, unit := parseSize(a.value)
		if unit == "%" {
			p.scale *= n / percentPerEm
		} else {
			p.scale *= n
		}
		if p.scale > defaultMaxSize {
			return placement{}, unchecked("attribute", a.name)
		}
	}
	for _, a := range el.attrs {
		if a.name != "voffset" {
			continue
		}
		n, unit := parseSize(a.value)
		if unit == "pt" {
			p.offset += math.Abs(n) / ptPerEm
		} else {
			p.offset += math.Abs(n) * p.scale
		}
		if p.offset > defaultMaxSize {
			return placement{}, unchecked("attribute", a.name)
		}
	}
	return p, nil
}

// parseSize returns the number and the unit of v, a voffset or a
// mathsize that allowedAttr admitted: a number, a sign maybe, then em,
// pt or %.
func parseSize(v string) (float64, string) {
	for _, unit := range []string{"em", "pt", "%"} {
		if number, ok := strings.CutSuffix(v, unit); ok {
			n, err := strconv.ParseFloat(number, 64)
			if err != nil {
				// allowedAttr has matched v to a number already.
				panic("maths: a size allowedAttr admitted is not a number: " + err.Error())
			}
			return n, unit
		}
	}
	panic("maths: a size allowedAttr admitted has no unit")
}

// unchecked returns an error wrapping [ErrUnchecked] that names what,
// an element or an attribute.
func unchecked(kind, name string) error {
	return fmt.Errorf("%w: %s %s", ErrUnchecked, kind, quoteName(name))
}

// checkElement checks el, whose parent is the element named parent ("" for
// the root) and placed at p, and its children.
func checkElement(el element, parent string, p placement) (element, error) {
	switch {
	case !allowedElement(el.name):
		return element{}, unchecked("element", el.name)
	case el.name == "math" && parent != "":
		return element{}, unchecked("element", el.name)
	case el.name == "span":
		return checkSpan(el, parent)
	case el.name == "annotation":
		return checkAnnotation(el, parent)
	}
	out := element{name: el.name, attrs: make([]attr, 0, len(el.attrs)), children: make([]node, 0, len(el.children))}
	for _, a := range el.attrs {
		if a.name == "class" {
			if v := allowedClasses(a.value); v != "" {
				out.attrs = append(out.attrs, attr{name: a.name, value: v})
			}
			continue
		}
		if !allowedAttr(el.name, a) {
			return element{}, unchecked("attribute", a.name)
		}
		out.attrs = append(out.attrs, a)
	}
	p, err := place(el, p)
	if err != nil {
		return element{}, err
	}
	for _, c := range el.children {
		switch c := c.(type) {
		case element:
			kid, err := checkElement(c, el.name, p)
			if err != nil {
				return element{}, err
			}
			out.children = append(out.children, kid)
		case chars:
			out.children = append(out.children, c)
		}
	}
	return out, nil
}

// checkSpan checks a span: empty, directly inside mtext, and with
// class="tml-eqn" alone, the equation number Temml's stylesheet counts.
func checkSpan(el element, parent string) (element, error) {
	if parent != "mtext" || len(el.children) != 0 || len(el.attrs) != 1 ||
		el.attrs[0] != (attr{name: "class", value: eqnSpanClass}) {
		return element{}, unchecked("element", el.name)
	}
	return el, nil
}

// checkAnnotation checks an annotation: directly inside semantics,
// holding text alone, with encoding="application/x-tex" alone.
func checkAnnotation(el element, parent string) (element, error) {
	if parent != "semantics" || len(el.attrs) != 1 || el.attrs[0].name != "encoding" {
		return element{}, unchecked("element", el.name)
	}
	if el.attrs[0].value != texEncoding {
		return element{}, unchecked("attribute", "encoding")
	}
	for _, c := range el.children {
		if _, ok := c.(chars); !ok {
			return element{}, unchecked("element", el.name)
		}
	}
	return el, nil
}

// allowedElement reports whether the allow-list holds an element named
// name. span and annotation have rules of their own.
func allowedElement(name string) bool {
	switch name {
	case "annotation", "math", "menclose", "merror", "mfrac", "mi", "mmultiscripts", "mn", "mo", "mover",
		"mpadded", "mphantom", "mprescripts", "mroot", "mrow", "ms", "mspace", "msqrt", "mstyle", "msub",
		"msubsup", "msup", "mtable", "mtd", "mtext", "mtr", "munder", "munderover", "semantics", "span":
		return true
	default:
		return false
	}
}

// allowedAttr reports whether the allow-list admits a, not a class, on
// the element named el.
func allowedAttr(el string, a attr) bool {
	rule, known := attrRules()[a.name]
	if !known || (rule.on != nil && !slices.Contains(rule.on, el)) {
		return false
	}
	return rule.value(a.value)
}

// attrRule is what the allow-list admits of one attribute: the elements
// it may be on, nil for any element, and the values it may take.
type attrRule struct {
	on    []string
	value func(string) bool
}

// attrRules returns the allow-list's attributes, but class, each with its
// rule. An attribute it does not hold is refused.
func attrRules() map[string]attrRule {
	anyOf := func(options ...string) func(string) bool {
		return func(v string) bool { return slices.Contains(options, v) }
	}
	matching := func(form *regexp.Regexp) func(string) bool { return form.MatchString }
	sized := func(form *regexp.Regexp) func(string) bool {
		return func(v string) bool { return allowedSize(v, form) }
	}
	colour := func(v string) bool { return hexColour.MatchString(v) || namedColour.MatchString(v) }
	length := matching(lengthValue)
	mo := []string{"mo"}
	box := []string{"mspace", "mpadded"}
	under := []string{"mover", "munder", "munderover"}
	return map[string]attrRule{
		"dir":            {nil, anyOf("ltr", "rtl")},
		"displaystyle":   {nil, isBoolean},
		"mathbackground": {nil, colour},
		"mathcolor":      {nil, colour},
		"mathsize":       {nil, sized(sizeValue)},
		"mathvariant":    {nil, anyOf("normal")},
		"scriptlevel":    {nil, matching(levelValue)},
		"display":        {[]string{"math"}, anyOf("block", "inline")},
		"fence":          {mo, isBoolean},
		"largeop":        {mo, isBoolean},
		"movablelimits":  {mo, isBoolean},
		"separator":      {mo, isBoolean},
		"stretchy":       {mo, isBoolean},
		"symmetric":      {mo, isBoolean},
		"form":           {mo, anyOf("prefix", "infix", "postfix")},
		"maxsize":        {mo, length},
		"minsize":        {mo, length},
		"rspace":         {mo, length},
		"lspace":         {[]string{"mo", "mspace", "mpadded"}, length},
		"accent":         {append([]string{"mo"}, under...), isBoolean},
		"accentunder":    {under, isBoolean},
		"linethickness":  {[]string{"mfrac"}, length},
		"width":          {box, length},
		"height":         {box, length},
		"depth":          {box, length},
		"voffset":        {box, sized(offsetValue)},
		"columnspan":     {[]string{"mtd"}, matching(spanValue)},
		"rowspan":        {[]string{"mtd"}, matching(spanValue)},
		"notation":       {[]string{"menclose"}, allowedNotation},
	}
}

// allowedSize reports whether v, a voffset or a mathsize, matches form
// and is at most Temml's default size caps either way: 20 em, 200 pt,
// or 2,000 % for a mathsize. Temml caps only sizes above zero, and a
// voffset moves what it holds without moving its box, so an uncapped
// one could draw over the rest of the page; [place] bounds them along
// each path too.
func allowedSize(v string, form *regexp.Regexp) bool {
	if !form.MatchString(v) {
		return false
	}
	n, unit := parseSize(v)
	switch unit {
	case "pt":
		return math.Abs(n) <= defaultMaxSizePt
	case "%":
		return n <= defaultMaxSize*percentPerEm
	default:
		return math.Abs(n) <= defaultMaxSize
	}
}

// isBoolean reports whether v is a MathML boolean.
func isBoolean(v string) bool { return v == "true" || v == "false" }

// allowedNotation reports whether v is one or more of the notations
// Temml writes on menclose, separated by spaces.
func allowedNotation(v string) bool {
	tokens := strings.Fields(v)
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		switch t {
		case "actuarial", "bottom", "box", "circle", "downdiagonalstrike", "horizontalstrike", "longdiv",
			"phasorangle", "top", "updiagonalstrike":
		default:
			return false
		}
	}
	return true
}

// allowedClasses returns the tokens of v that are Temml's classes, or
// the output pass's, in their order, separated by one space.
func allowedClasses(v string) string {
	var kept []string
	for t := range strings.FieldsSeq(v) {
		if allowedClass(t) {
			kept = append(kept, t)
		}
	}
	return strings.Join(kept, " ")
}

// allowedClass reports whether t is a class Temml writes that its
// stylesheet or Pisati's draws with, or one the output pass writes.
// Temml's classes for links, labels and references (tml-eqref,
// tml-label, tml-ref and tml-eqn-N) are left out: they go with commands
// that name a place in the page.
func allowedClass(t string) bool {
	switch t {
	// Temml's.
	case "actuarial", "chr-lrg", "chr-lrg-vec", "chr-med", "chr-med-vec", "chr-sml", "chr-sml-vec",
		"circle-pad", "downstrike", "ff-narrow", "ff-nudge-left", "ff-squash", "longdiv-arc", "longdiv-top",
		"mathcal", "mathscr", "menclose", "phasor-angle", "phasor-bottom", "sout", "special-fraction",
		"textcircle", "tml-cancel", "tml-cancelto", "tml-display", "tml-eqn", "tml-fbox", "tml-hat-1",
		"tml-hat-2", "tml-hat-3", "tml-hat-4", "tml-jot", "tml-left", "tml-lrg-pad", "tml-med-pad",
		"tml-overline", "tml-prime", "tml-right", "tml-shift-left", "tml-small", "tml-sml-pad", "tml-tag",
		"tml-tageqn", "tml-tilde-2", "tml-tilde-3", "tml-tilde-4", "tml-underline", "tml-vec",
		"tml-xcancel", "upstrike", "wbk-acc", "wbk-lrg", "wbk-lrg-acc", "wbk-lrg-vec", "wbk-med",
		"wbk-med-acc", "wbk-med-vec", "wbk-sml", "wbk-sml-acc", "wbk-sml-vec":
		return true
	// The output pass's.
	case classBold, classNegThin, classNegMed, classNegThick,
		classStart0, classStartArray, classStart1em, classStartCases,
		classEnd0, classEndArray, classEnd1em, classEndCases,
		classRuleEnd, classRuleBottom, classFull, classTagCell, classBoxed, classColorbox, classFcolorbox,
		classCanceltoLine, classCanceltoPad, classLap, classRel, classFlex:
		return true
	default:
		return false
	}
}
