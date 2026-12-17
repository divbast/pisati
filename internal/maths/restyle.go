// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"regexp"
	"slices"
	"strings"
)

// The classes the output pass writes in place of Temml's inline styles.
// Pisati's stylesheet draws each.
const (
	classBold         = "m-bold"
	classNegThin      = "m-neg-thin"
	classNegMed       = "m-neg-med"
	classNegThick     = "m-neg-thick"
	classStart0       = "m-ps-0"
	classStartArray   = "m-ps-arr"
	classStart1em     = "m-ps-1em"
	classStartCases   = "m-ps-cases"
	classEnd0         = "m-pe-0"
	classEndArray     = "m-pe-arr"
	classEnd1em       = "m-pe-1em"
	classEndCases     = "m-pe-cases"
	classRuleEnd      = "m-rule-end"
	classRuleBottom   = "m-rule-bottom"
	classFull         = "m-full"
	classTagCell      = "m-tag-cell"
	classBoxed        = "m-boxed"
	classColorbox     = "m-colorbox"
	classFcolorbox    = "m-fcolorbox"
	classCanceltoLine = "m-cancelto-line"
	classCanceltoPad  = "m-cancelto-pad"
	classLap          = "m-lap"
	classRel          = "m-rel"
	classFlex         = "m-flex"
)

// The style values the output pass reads.
var (
	depthValue       = regexp.MustCompile(`^\d{1,2}$`)
	fcolorboxBorder  = regexp.MustCompile(`^0\.0667em solid #[0-9A-Fa-f]{3,8}$`)
	widthPseudoValue = regexp.MustCompile(`width$`)
)

// declarations are one style attribute's declarations, by property, the
// last of each winning, as in CSS. The pass removes each it maps.
type declarations map[string]string

// parseStyle splits a style attribute into its declarations, with
// properties lower-cased and white space around each part trimmed.
// A declaration with no colon is skipped.
func parseStyle(style string) declarations {
	d := declarations{}
	for part := range strings.SplitSeq(style, ";") {
		prop, value, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		d[strings.ToLower(strings.TrimSpace(prop))] = strings.TrimSpace(value)
	}
	return d
}

// decl is one declaration: a property and its value.
type decl struct{ prop, value string }

// take removes every one of want and reports true when all are there
// with exactly those values; otherwise it removes none and reports
// false.
func (d declarations) take(want ...decl) bool {
	for _, w := range want {
		if v, ok := d[w.prop]; !ok || v != w.value {
			return false
		}
	}
	for _, w := range want {
		delete(d, w.prop)
	}
	return true
}

// pop removes prop and returns its value, if it is there.
func (d declarations) pop(prop string) (string, bool) {
	v, ok := d[prop]
	delete(d, prop)
	return v, ok
}

// restyle is the output pass: it removes every style attribute in root,
// rewriting each declaration Temml writes into a MathML attribute or a
// class, by this mapping, and dropping every other:
//   - color:#… becomes mathcolor; color:undefined, a Temml slip, and any
//     other colour are dropped;
//   - math-depth:N becomes scriptlevel="N";
//   - display:block math is dropped (display="block" does the same);
//   - font-weight:bold becomes m-bold;
//   - margin-left of exactly -0.1667em, -0.2222em or -0.2778em becomes
//     m-neg-thin, m-neg-med or m-neg-thick; any other is dropped;
//   - on mtd, padding:0;width:50% becomes m-tag-cell, and padding-left of
//     0, 0em or 0pt, 0.1389em, 1em or 5.9776pt becomes m-ps-0, m-ps-arr,
//     m-ps-1em or m-ps-cases, with padding-right's m-pe-… twins;
//   - border-right and border-bottom of 0.06em solid become m-rule-end
//     and m-rule-bottom;
//   - on mtable, width:100% becomes m-full;
//   - padding:3pt;border:1px solid becomes m-boxed;
//     padding:0.3em;border:0.0667em solid #… becomes m-fcolorbox, and
//     padding:0.3em alone m-colorbox;
//   - left:0.1em;width:90% becomes m-cancelto-line, and
//     padding:0.5ex 0.1em 0 0 m-cancelto-pad;
//   - position:absolute;right:0;bottom:0 becomes m-lap,
//     position:relative m-rel, and display:flex m-flex.
//
// It also drops attribute values MathML Core ignores, so that TeX that
// writes them still draws: an mpadded's lspace in Temml's width
// pseudo-unit ("-1width"); a mathvariant other than "normal" (\verb's
// "monospace", \mathbin's "italic"); and an mpadded's negative height
// or depth (\rule with a lift below zero). A "+" before an mpadded's
// height or depth, which Temml writes there, is dropped too.
// The classes join the element's own, after them.
func restyle(root element) element {
	out := element{name: root.name, attrs: make([]attr, 0, len(root.attrs)), children: make([]node, 0, len(root.children))}
	var style string
	for _, a := range root.attrs {
		if a.name == "style" {
			style = a.value
		} else if kept, ok := restyledAttr(root.name, a); ok {
			out.attrs = append(out.attrs, kept)
		}
	}
	if style != "" {
		out = applyStyle(out, parseStyle(style))
	}
	for _, c := range root.children {
		switch c := c.(type) {
		case element:
			out.children = append(out.children, restyle(c))
		case chars:
			out.children = append(out.children, c)
		}
	}
	return out
}

// restyledAttr returns the attribute a of the element named el as
// [restyle] keeps it, and false when it drops it.
func restyledAttr(el string, a attr) (attr, bool) {
	switch {
	case a.name == "lspace" && el == "mpadded" && widthPseudoValue.MatchString(a.value):
		return attr{}, false
	case a.name == "mathvariant" && a.value != "normal":
		return attr{}, false
	case (a.name == "height" || a.name == "depth") && el == "mpadded" && strings.HasPrefix(a.value, "-"):
		return attr{}, false
	case (a.name == "height" || a.name == "depth") && el == "mpadded" && strings.HasPrefix(a.value, "+"):
		return attr{name: a.name, value: strings.TrimPrefix(a.value, "+")}, true
	default:
		return a, true
	}
}

// applyStyle returns el with d's declarations mapped as [restyle] says.
func applyStyle(el element, d declarations) element {
	if v, ok := d.pop("color"); ok && hexColour.MatchString(v) {
		el = setAttr(el, "mathcolor", v)
	}
	if v, ok := d.pop("math-depth"); ok && depthValue.MatchString(v) {
		el = setAttr(el, "scriptlevel", v)
	}
	var classes []string
	add := func(when bool, class string) {
		if when {
			classes = append(classes, class)
		}
	}
	d.take(decl{"display", "block math"})
	add(d.take(decl{"font-weight", "bold"}), classBold)
	switch v, _ := d.pop("margin-left"); v {
	case "-0.1667em":
		classes = append(classes, classNegThin)
	case "-0.2222em":
		classes = append(classes, classNegMed)
	case "-0.2778em":
		classes = append(classes, classNegThick)
	}
	if el.name == "mtd" {
		add(d.take(decl{"padding", "0"}, decl{"width", "50%"}), classTagCell)
		v, _ := d.pop("padding-left")
		add(true, cellPadding(v, classStart0, classStartArray, classStart1em, classStartCases))
		v, _ = d.pop("padding-right")
		add(true, cellPadding(v, classEnd0, classEndArray, classEnd1em, classEndCases))
	}
	add(d.take(decl{"border-right", "0.06em solid"}), classRuleEnd)
	add(d.take(decl{"border-bottom", "0.06em solid"}), classRuleBottom)
	add(el.name == "mtable" && d.take(decl{"width", "100%"}), classFull)
	add(d.take(decl{"padding", "3pt"}, decl{"border", "1px solid"}), classBoxed)
	if fcolorboxBorder.MatchString(d["border"]) && d.take(decl{"padding", "0.3em"}) {
		delete(d, "border")
		classes = append(classes, classFcolorbox)
	}
	add(d.take(decl{"padding", "0.3em"}), classColorbox)
	add(d.take(decl{"left", "0.1em"}, decl{"width", "90%"}), classCanceltoLine)
	add(d.take(decl{"padding", "0.5ex 0.1em 0 0"}), classCanceltoPad)
	add(d.take(decl{"position", "absolute"}, decl{"right", "0"}, decl{"bottom", "0"}), classLap)
	add(d.take(decl{"position", "relative"}), classRel)
	add(d.take(decl{"display", "flex"}), classFlex)
	return addClasses(el, classes)
}

// cellPadding returns the class for an mtd's padding on one side, of
// the four given for 0, 0.1389em, 1em and 5.9776pt, or "" for any other.
func cellPadding(v, zero, array, oneEm, cases string) string {
	switch v {
	case "0", "0em", "0pt":
		return zero
	case "0.1389em":
		return array
	case "1em":
		return oneEm
	case "5.9776pt":
		return cases
	default:
		return ""
	}
}

// setAttr returns el with the attribute name set to value: in its place
// if el has it, else last.
func setAttr(el element, name, value string) element {
	for i, a := range el.attrs {
		if a.name == name {
			el.attrs[i].value = value
			return el
		}
	}
	el.attrs = append(el.attrs, attr{name: name, value: value})
	return el
}

// addClasses returns el with classes after its own; "" is skipped.
func addClasses(el element, classes []string) element {
	classes = slices.DeleteFunc(classes, func(c string) bool { return c == "" })
	if len(classes) == 0 {
		return el
	}
	for i, a := range el.attrs {
		if a.name == "class" {
			el.attrs[i].value = strings.Join(append(strings.Fields(a.value), classes...), " ")
			return el
		}
	}
	el.attrs = append(el.attrs, attr{name: "class", value: strings.Join(classes, " ")})
	return el
}
