// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// The layout's measures and marks.
const (
	// textWidth is the most columns a line of text takes.
	textWidth = 70
	// minText is the fewest columns a nested list or quotation keeps for
	// its text: one nested deeper than that leaves this width to its
	// text, and stops indenting.
	minText = 20
	// codeIndent starts each line of code and display maths.
	codeIndent = "    "
	// nestIndent is how far a nested list is indented under its item.
	nestIndent = 2
	// bullet marks an item of a list that is not numbered.
	bullet = "*"
	// quoteMark starts each line of a quotation.
	quoteMark = ">"
	// ruleLine stands for a thematic break.
	ruleLine = "* * *"
	// maxListNumber is the largest start or value of a list that counts:
	// the cleaning policy keeps six digits, and a list counting from
	// there never overflows.
	maxListNumber = 999_999
	// imageOfMark is where Labels.ImageOf takes a picture's description.
	imageOfMark = "%s"
)

// ErrTooDeep is HTML whose elements nest deeper than the HTML parser
// allows.
var ErrTooDeep = errors.New("plaintext: the HTML nests deeper than the parser allows")

// Part is a piece of a post's cleaned HTML, and the page its relative
// links resolve against; with no Page, they stay as they are.
type Part struct {
	HTML string
	Page *url.URL
}

// Labels are the words a post's text puts in brackets for what text
// cannot show: a picture with no description, a picture with one, which
// ImageOf holds where its one %s stands, a video, a sound and an
// embedded page.
type Labels struct {
	Image, ImageOf, Video, Audio, Embed string
}

// Document is what a post's text is laid out from: its title and date,
// each one line of plain text, its body, and the blog's signature under
// it. Each may be empty.
type Document struct {
	Title, Date     string
	Body, Signature Part
}

// Layout returns d as plain text: the title and date, each on lines of
// its own, then the body, the signature, and the numbered list of the
// addresses they link to, separated by blank lines. Lines are at most 70
// columns wide, but for code, which keeps its own lines, and a word that
// cannot be broken, such as a long address. Each link, picture, video,
// sound and embedded page is followed by its address's number in
// brackets; each address has one number. Every control character is
// left out, but the line breaks and a tab inside code, and text that is
// not UTF-8 is replaced with U+FFFD. Line breaks are LF, no line ends in
// a space, and the text ends in one LF: a document with nothing in it is
// "\n". It returns ErrTooDeep for HTML nested deeper than the parser
// allows.
func Layout(d Document, l Labels) (string, error) {
	var lk links
	body, err := blocksOf(d.Body, l, &lk)
	if err != nil {
		return "", err
	}
	sig, err := blocksOf(d.Signature, l, &lk)
	if err != nil {
		return "", err
	}
	head := append(wrap(plainWords(d.Title), textWidth), wrap(plainWords(d.Date), textWidth)...)
	var b strings.Builder
	for _, section := range [][]string{head, lay(body, textWidth), lay(sig, textWidth), lk.lines()} {
		if len(section) == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		for _, line := range section {
			b.WriteString(strings.TrimRight(line, " \t"))
			b.WriteByte('\n')
		}
	}
	if b.Len() == 0 {
		return "\n", nil
	}
	return b.String(), nil
}

// blocksOf returns the blocks of p's HTML, without the subscribe form,
// numbering its links in lk.
func blocksOf(p Part, l Labels, lk *links) ([]block, error) {
	h := strings.ToValidUTF8(render.RemoveSubscribe(p.HTML), "\uFFFD")
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(h), ctx)
	if err != nil {
		// Reading from a string never fails, so the parser's one error
		// is its bound on how deep elements nest.
		return nil, fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	f := flow{labels: l, page: p.Page, links: lk}
	for _, n := range nodes {
		f.node(n)
	}
	f.flush()
	return f.blocks, nil
}

// block is a part of a text that stands apart from the parts around it.
//
//sumtype:decl
type block interface {
	isBlock()
}

// para is a paragraph or a heading: words, filled into lines.
type para struct {
	words []word
}

// pre is code or display maths: lines as they were written.
type pre struct {
	lines []string
}

// rule is a thematic break.
type rule struct{}

// list is a list's items.
type list struct {
	items []item
}

// item is an item of a list: its bullet or number, which is empty for
// content a list holds outside its items, and its blocks.
type item struct {
	marker string
	blocks []block
}

// quote is a quotation's blocks.
type quote struct {
	blocks []block
}

// table is a table's rows, each one paragraph, its cells separated.
type table struct {
	rows []para
}

func (para) isBlock()  {}
func (pre) isBlock()   {}
func (rule) isBlock()  {}
func (list) isBlock()  {}
func (quote) isBlock() {}
func (table) isBlock() {}

// lay returns the lines of bs, at most w columns wide, with a blank line
// between blocks.
func lay(bs []block, w int) []string {
	var out []string
	for _, b := range bs {
		lines := layBlock(b, w)
		if len(lines) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, lines...)
	}
	return out
}

// layBlock returns the lines of b, at most w columns wide.
func layBlock(b block, w int) []string {
	switch b := b.(type) {
	case para:
		return wrap(b.words, w)
	case pre:
		lines := make([]string, len(b.lines))
		for i, line := range b.lines {
			lines[i] = indent(codeIndent, line)
		}
		return lines
	case rule:
		return []string{ruleLine}
	case list:
		var lines []string
		for _, it := range b.items {
			lines = append(lines, layItem(it, w)...)
		}
		return lines
	case quote:
		return layQuote(b, w)
	case table:
		var lines []string
		for _, r := range b.rows {
			lines = append(lines, wrap(r.words, w)...)
		}
		return lines
	}
	panic(fmt.Sprintf("plaintext: unknown block %T", b))
}

// layItem returns the lines of it: its marker before its first line,
// and its other lines under the first's text, but a nested list's,
// which are indented by two. It keeps blank lines between its blocks,
// but before a nested list. With too little room to indent, nothing is
// indented, and the marker is the first word of its first paragraph, or
// a line of its own.
func layItem(it item, w int) []string {
	hang, nest := 0, nestIndent
	if it.marker != "" {
		hang = Columns(it.marker) + 1
	}
	blocks := it.blocks
	lines := itemLines{marker: it.marker, marked: it.marker == ""}
	if w-max(hang, nest) < minText {
		hang, nest = 0, 0
		blocks, lines.out = cramItem(it)
		lines.marked = true
	}
	for _, b := range blocks {
		_, nested := b.(list)
		in := hang
		if nested {
			in = nest
		}
		laid := layBlock(b, w-in)
		if len(laid) == 0 {
			continue
		}
		if len(lines.out) > 0 && !nested {
			lines.out = append(lines.out, "")
		}
		lines.add(b, laid, in)
	}
	if !lines.marked {
		lines.out = append(lines.out, it.marker)
	}
	return lines.out
}

// cramItem returns the blocks and the lines of it, which has too little
// room to indent, before its blocks are laid: the marker joins the first
// word of its first paragraph, or stands as a line of its own.
func cramItem(it item) ([]block, []string) {
	if it.marker == "" {
		return it.blocks, nil
	}
	if p, ok := first(it.blocks); ok {
		words := append([]word{{text: it.marker}}, p.words...)
		return append([]block{para{words: words}}, it.blocks[1:]...), nil
	}
	return it.blocks, []string{it.marker}
}

// itemLines gathers the lines of an item.
type itemLines struct {
	out    []string
	marker string
	// marked is whether the marker is in out already.
	marked bool
}

// add appends the lines of the block b of the item, each indented by in.
// The marker goes before the first line of a block that is not a nested
// list, or as a line of its own before the others.
func (l *itemLines) add(b block, lines []string, in int) {
	_, nested := b.(list)
	for i, line := range lines {
		if !l.marked && i == 0 && !nested {
			l.out = append(l.out, l.marker+" "+line)
			l.marked = true
			continue
		}
		if !l.marked {
			l.out = append(l.out, l.marker)
			l.marked = true
		}
		l.out = append(l.out, indent(strings.Repeat(" ", in), line))
	}
}

// first returns the first of bs when it is a paragraph.
func first(bs []block) (para, bool) {
	if len(bs) == 0 {
		return para{}, false
	}
	p, ok := bs[0].(para)
	return p, ok
}

// layQuote returns the lines of q, each after a quote mark, or as they
// are when q has too little room to mark them.
func layQuote(q quote, w int) []string {
	in := len(quoteMark) + 1
	if w-in < minText {
		return lay(q.blocks, w)
	}
	lines := lay(q.blocks, w-in)
	for i, line := range lines {
		if line == "" {
			lines[i] = quoteMark
			continue
		}
		lines[i] = quoteMark + " " + line
	}
	return lines
}

// indent returns line after prefix, or "" for an empty line.
func indent(prefix, line string) string {
	if line == "" {
		return ""
	}
	return prefix + line
}

// inline gathers a paragraph's words.
type inline struct {
	words []word
	cur   strings.Builder
	joint joint
	// notes are the numbers of the links that ended in the current word.
	notes []note
}

// note is a link's number, and the byte of the current word where its
// link ended.
type note struct {
	at   int
	text string
}

// text adds s: a space ends a word, and a control character is left
// out.
func (in *inline) text(s string) {
	for _, r := range s {
		switch {
		case isSpace(r):
			in.end()
		case unicode.IsControl(r):
		default:
			in.cur.WriteRune(r)
		}
	}
}

// end ends the current word, if there is one, with each link's number
// after the word it belongs to, which only here is known whole.
func (in *inline) end() {
	if in.cur.Len() == 0 {
		return
	}
	rest, number, from := in.cur.String(), "", 0
	for _, n := range in.notes {
		// Two numbers in one word both follow it, in order. A link that
		// ends before the last number's place has its word's end already:
		// to look for it again for every link of a long word would take
		// the square of its length.
		to := from
		if n.at > from {
			to += wordEnd(rest[from:], n.at-from)
		}
		in.words = append(in.words, word{text: number + rest[from:to], joint: in.joint})
		number, from, in.joint = n.text, to, jointKept
	}
	in.words = append(in.words, word{text: number + rest[from:], joint: in.joint})
	in.cur.Reset()
	in.notes = nil
	in.joint = jointSpace
}

// kept adds the link's number s after a kept space: after the current
// word, once it has ended, or after the last one when none has begun.
func (in *inline) kept(s string) {
	if in.cur.Len() > 0 {
		in.notes = append(in.notes, note{at: in.cur.Len(), text: s})
		return
	}
	in.cur.WriteString(s)
	in.joint = jointKept
}

// wordEnd returns where the word that s[:at] ends in ends in s: past the
// letters and digits that follow, and an apostrophe between two of them.
// It returns at when no word ends there, as in a script written without
// spaces.
func wordEnd(s string, at int) int {
	// A mark at the end is the script's of the letter it is on.
	if r, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(s[:at], extends)); !inWord(r) {
		return at
	}
	for at < len(s) {
		r, size := utf8.DecodeRuneInString(s[at:])
		if r == '\'' || r == '’' {
			next, n := utf8.DecodeRuneInString(s[at+size:])
			r, size = next, size+n
		}
		if !inWord(r) {
			break
		}
		at += size
	}
	return at
}

// inWord reports whether r goes on the word before it: a digit, a mark of
// the character before it, or a letter, but one of a script written
// without spaces, where the end of a word cannot be seen. The long vowel
// marks ー and ｰ are Japanese, though Unicode gives them no script.
func inWord(r rune) bool {
	if unicode.IsLetter(r) {
		return r != 'ー' && r != 'ｰ' && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer,
			unicode.Myanmar)
	}
	return unicode.IsDigit(r) || extends(r)
}

// lineBreak ends the current line.
func (in *inline) lineBreak() {
	in.end()
	in.words = append(in.words, word{joint: jointLine})
}

// take returns the words gathered, and starts again.
func (in *inline) take() []word {
	in.end()
	ws := in.words
	in.words = nil
	return ws
}

// hasText reports whether ws holds a word of text.
func hasText(ws []word) bool {
	for _, w := range ws {
		if w.joint != jointLine {
			return true
		}
	}
	return false
}

// plainWords returns the words of s, a line of plain text.
func plainWords(s string) []word {
	var in inline
	in.text(s)
	return in.take()
}

// plain returns the words of s, separated by one space.
func plain(s string) string {
	ws := plainWords(s)
	texts := make([]string, len(ws))
	for i, w := range ws {
		texts[i] = w.text
	}
	return strings.Join(texts, " ")
}

// isSpace reports whether r separates words: a space, but a no-break
// space.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) && r != '\u00A0' && r != '\u2007' && r != '\u202F'
}

// flow turns HTML into blocks. A flat flow, for a table's cell, turns it
// into the words of one paragraph.
type flow struct {
	labels Labels
	page   *url.URL
	links  *links
	flat   bool
	blocks []block
	in     inline
}

// sub returns a new flow that numbers links as f does.
func (f *flow) sub(flat bool) *flow {
	return &flow{labels: f.labels, page: f.page, links: f.links, flat: flat}
}

// flush ends the current paragraph.
func (f *flow) flush() {
	if ws := f.in.take(); hasText(ws) {
		f.blocks = append(f.blocks, para{words: ws})
	}
}

// boundary ends the current paragraph, or in a flat flow the current
// word.
func (f *flow) boundary() {
	if f.flat {
		f.in.end()
		return
	}
	f.flush()
}

// add ends the current paragraph and adds b after it; a flat flow
// ends the current word instead.
func (f *flow) add(b block) {
	f.boundary()
	if !f.flat {
		f.blocks = append(f.blocks, b)
	}
}

// children adds each child of n.
func (f *flow) children(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		f.node(c)
	}
}

// node adds n: its text, or its element.
func (f *flow) node(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		f.in.text(n.Data)
	case html.ElementNode:
		f.element(n)
	case html.ErrorNode, html.DocumentNode, html.CommentNode, html.DoctypeNode, html.RawNode:
	}
}

// element adds the element n.
func (f *flow) element(n *html.Node) {
	switch n.Data {
	case "script", "style", "template", "noscript", "head", "title":
		// What a page never shows.
	case "br":
		f.breakLine()
	case "pre":
		f.pre(n)
	case "code":
		f.code(textOf(n))
	case "math":
		f.math(n)
	case "a":
		f.link(n)
	case "img":
		f.image(n)
	case "video", "audio", "iframe":
		f.media(n, f.mediaLabel(n.Data))
	case "hr":
		f.add(rule{})
	case "ul", "ol":
		f.list(n)
	case "blockquote":
		f.quote(n)
	case "table":
		f.table(n)
	default:
		if !isBlockElement(n.Data) {
			f.children(n)
			return
		}
		f.boundary()
		f.children(n)
		f.boundary()
	}
}

// breakLine adds a br element: a line break, or the end of the word where
// the text is flat.
func (f *flow) breakLine() {
	if f.flat {
		f.in.end()
		return
	}
	f.in.lineBreak()
}

// mediaLabel returns the label of a media element of the given name: a
// video, an audio or an iframe.
func (f *flow) mediaLabel(name string) string {
	switch name {
	case "video":
		return f.labels.Video
	case "audio":
		return f.labels.Audio
	}
	return f.labels.Embed
}

// isBlockElement reports whether the element name is a block of text,
// which starts a paragraph of its own.
func isBlockElement(name string) bool {
	switch name {
	case "address", "article", "aside", "caption", "center", "dd", "details", "dialog", "div", "dl", "dt",
		"fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6", "header",
		"hgroup", "legend", "li", "main", "nav", "p", "section", "summary", "td", "th", "tr":
		return true
	}
	return false
}

// pre adds the code n holds, as written.
func (f *flow) pre(n *html.Node) {
	t := preText(n)
	if f.flat {
		f.in.end()
		f.in.text(t)
		f.in.end()
		return
	}
	if lines := codeLines(t); len(lines) > 0 {
		f.add(pre{lines: lines})
	}
}

// code adds t, code in a line, between backquotes.
func (f *flow) code(t string) {
	if t = plain(t); t != "" {
		f.in.text("`" + t + "`")
	}
}

// math adds the maths n holds as its TeX: code in a line, or display
// maths as a block of code.
func (f *flow) math(n *html.Node) {
	tex, display := render.MathTeX(n)
	if !display || f.flat {
		f.code(tex)
		return
	}
	if lines := codeLines(tex); len(lines) > 0 {
		f.add(pre{lines: lines})
	}
}

// link adds the link n's text and its address's number. A footnote's
// mark is its number after a caret, in brackets, and a footnote's way
// back to its mark is left out.
func (f *flow) link(n *html.Node) {
	switch attr(n, "role") {
	case "doc-backlink":
		return
	case "doc-noteref":
		if t := plain(textOf(n)); t != "" {
			f.in.text("[^" + t + "]")
		}
		return
	}
	f.children(n)
	f.number(attr(n, "href"))
}

// number adds the number of the address ref, if it has one.
func (f *flow) number(ref string) {
	if num, ok := f.links.number(ref, f.page); ok {
		f.in.kept(num)
	}
}

// image adds the picture n as its description in brackets, or the label
// for a picture with none, and its address's number.
func (f *flow) image(n *html.Node) {
	label := f.labels.Image
	if alt := plain(attr(n, "alt")); alt != "" {
		label = strings.Replace(f.labels.ImageOf, imageOfMark, alt, 1)
	}
	f.in.end()
	f.in.text("[" + label + "]")
	f.number(attr(n, "src"))
}

// media adds the video, sound or frame n as its own paragraph: label in
// brackets, and the number of its address, or of its first source's.
func (f *flow) media(n *html.Node, label string) {
	src := attr(n, "src")
	for c := n.FirstChild; c != nil && src == ""; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "source" {
			src = attr(c, "src")
		}
	}
	f.boundary()
	f.in.text("[" + label + "]")
	f.number(src)
	f.boundary()
}

// list adds the list n: each item marked with a bullet, or with its
// number as a browser counts it, from the list's start, down when it is
// reversed, and from an item's own value.
func (f *flow) list(n *html.Node) {
	if f.flat {
		f.boundary()
		f.children(n)
		f.boundary()
		return
	}
	count := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isElement(c, "li") {
			count++
		}
	}
	ordered := n.Data == "ol"
	_, reversed := attrOK(n, "reversed")
	step, next := 1, 1
	if reversed {
		step, next = -1, count
	}
	if v, ok := numberOf(n, "start"); ok {
		next = v
	}
	var l list
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		s := f.sub(false)
		s.node(c)
		s.flush()
		if !isElement(c, "li") {
			if len(s.blocks) > 0 {
				l.items = append(l.items, item{blocks: s.blocks})
			}
			continue
		}
		marker := bullet
		if ordered {
			if v, ok := numberOf(c, "value"); ok {
				next = v
			}
			marker = strconv.Itoa(next) + "."
			next += step
		}
		l.items = append(l.items, item{marker: marker, blocks: s.blocks})
	}
	if len(l.items) > 0 {
		f.add(l)
	}
}

// quote adds the quotation n.
func (f *flow) quote(n *html.Node) {
	if f.flat {
		f.boundary()
		f.children(n)
		f.boundary()
		return
	}
	s := f.sub(false)
	s.children(n)
	s.flush()
	if len(s.blocks) > 0 {
		f.add(quote{blocks: s.blocks})
	}
}

// table adds the table n: its caption as a paragraph, then its rows,
// each a line with its cells separated by a bar.
func (f *flow) table(n *html.Node) {
	if f.flat {
		f.boundary()
		f.children(n)
		f.boundary()
		return
	}
	f.flush()
	var t table
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case isElement(c, "caption"):
			if ws := f.flatWords(c); hasText(ws) {
				f.blocks = append(f.blocks, para{words: ws})
			}
		case isElement(c, "tr"):
			t.rows = f.row(t.rows, c)
		case isElement(c, "thead"), isElement(c, "tbody"), isElement(c, "tfoot"):
			for r := c.FirstChild; r != nil; r = r.NextSibling {
				if isElement(r, "tr") {
					t.rows = f.row(t.rows, r)
				}
			}
		}
	}
	if len(t.rows) > 0 {
		f.blocks = append(f.blocks, t)
	}
}

// row returns rows with the row tr after them, unless all its cells are
// empty.
func (f *flow) row(rows []para, tr *html.Node) []para {
	var ws []word
	full, first := false, true
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if !isElement(c, "td") && !isElement(c, "th") {
			continue
		}
		cell := f.flatWords(c)
		full = full || hasText(cell)
		if !first {
			ws = append(ws, word{text: "|"})
		}
		ws = append(ws, cell...)
		first = false
	}
	if !full {
		return rows
	}
	return append(rows, para{words: ws})
}

// flatWords returns the words of n, laid flat.
func (f *flow) flatWords(n *html.Node) []word {
	s := f.sub(true)
	s.children(n)
	return s.in.take()
}

// preText returns the text of the pre n, with a line break for each br.
func preText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case isElement(c, "br"):
				b.WriteByte('\n')
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

// codeLines returns the lines of code t, without its control characters
// but tabs, the spaces at the end of each line, and the blank lines at
// its start and end.
func codeLines(t string) []string {
	t = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' {
			return -1
		}
		return r
	}, t)
	lines := strings.Split(t, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return trimBlank(lines)
}

// textOf returns the text in n.
func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				b.WriteString(c.Data)
			}
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// isElement reports whether n is the element name.
func isElement(n *html.Node, name string) bool {
	return n.Type == html.ElementNode && n.Data == name
}

// attr returns the value of n's attribute key, or "".
func attr(n *html.Node, key string) string {
	v, _ := attrOK(n, key)
	return v
}

// attrOK returns the value of n's attribute key, with no namespace, and
// whether n has it.
func attrOK(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// numberOf returns n's attribute key as a list number, and whether it
// is one: a whole number from 0 to maxListNumber.
func numberOf(n *html.Node, key string) (int, bool) {
	i, err := strconv.Atoi(strings.TrimSpace(attr(n, key)))
	return i, err == nil && i >= 0 && i <= maxListNumber
}
