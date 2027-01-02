// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// The priorities of the core's inline parsers: after CommonMark's own,
// so a # or an @ inside a code span, an autolink or raw HTML is theirs.
const (
	hashtagPriority = 900
	mentionPriority = 901
)

// tokenParsers is the parser extension that adds the core's hashtag and
// mention parsers.
type tokenParsers struct{}

// ParserOptions implements parser.Extension.
func (tokenParsers) ParserOptions(_ *parser.Config) []parser.Option {
	return []parser.Option{parser.WithInlineParsers(
		util.Prioritized[parser.InlineParser](hashtagParser{}, hashtagPriority),
		util.Prioritized[parser.InlineParser](mentionParser{}, mentionPriority),
	)}
}

// boxGuardPriority puts boxGuard before goldmark's task boxes (0).
const boxGuardPriority = -1

// boxGuard leaves a task box only before white space or the line's end, as
// GitHub does: goldmark takes one whatever follows, so that a list item
// that starts with a link named x would lose the link. It hands what is
// no box to the link parser, which the box's parser comes before.
type boxGuard struct{}

// ParserOptions implements parser.Extension.
func (boxGuard) ParserOptions(_ *parser.Config) []parser.Option {
	return []parser.Option{
		parser.WithInlineParsers(util.Prioritized[parser.InlineParser](boxGuard{}, boxGuardPriority)),
	}
}

// Trigger implements parser.InlineParser.
func (boxGuard) Trigger() []byte { return []byte{'['} }

// Parse implements parser.InlineParser.
func (boxGuard) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node { //nolint:ireturn // goldmark's parser.InlineParser fixes this signature
	item, ok := parent.Parent().(*ast.ListItem)
	if !ok || item.FirstChild() != parent || parent.HasChildren() {
		return nil
	}
	line, _ := block.PeekLine()
	if len(line) < 4 || !util.IsSpace(line[1]) && line[1] != 'x' && line[1] != 'X' || line[2] != ']' || util.IsSpace(line[3]) {
		return nil
	}
	return parser.NewLinkParser().Parse(parent, block, pc)
}

// newBodyParser returns the parser of a post's body: CommonMark,
// strikethrough, task lists and autolinks (email addresses among them),
// footnotes, the typographer, hashtags and mentions, with GFM's tables
// when tables is not nil and maths when maths is not nil. Each parser
// gets extensions of its own, as goldmark asks.
func newBodyParser(tables, maths parser.Extension) parser.Parser { //nolint:ireturn // goldmark's parser.New returns its Parser interface
	exts := []parser.Extension{
		tables,
		extension.NewStrikethroughParser(),
		extension.NewTaskListItemParser(),
		boxGuard{},
		extension.NewLinkifyParser(),
		extension.NewFootnoteParser(),
		extension.NewTypographerParser(),
		tokenParsers{},
		maths,
	}
	exts = slices.DeleteFunc(exts, func(e parser.Extension) bool { return e == nil })
	return parser.New(parser.WithExtensions(exts...))
}

// The priorities CommonMark gives its block and inline parsers, which a
// line's parser keeps.
const (
	paragraphPriority = 1000
	codeSpanPriority  = 100
	linkPriority      = 200
	autoLinkPriority  = 300
	rawHTMLPriority   = 400
	emphasisPriority  = 500
)

// newLineParser returns the parser of a line of inline Markdown: no
// block but the paragraph, so a heading's or a list's marker stays text,
// and the body parser's inline syntax but footnotes and maths.
func newLineParser() parser.Parser { //nolint:ireturn // goldmark's parser.New returns its Parser interface
	return parser.New(
		parser.WithDefaultParsers(false),
		parser.WithBlockParsers(util.Prioritized(parser.NewParagraphParser(), paragraphPriority)),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), codeSpanPriority),
			util.Prioritized(parser.NewLinkParser(), linkPriority),
			util.Prioritized(parser.NewAutoLinkParser(), autoLinkPriority),
			util.Prioritized(parser.NewRawHTMLParser(), rawHTMLPriority),
			util.Prioritized(parser.NewEmphasisParser(), emphasisPriority),
		),
		parser.WithExtensions(
			extension.NewStrikethroughParser(),
			extension.NewLinkifyParser(),
			extension.NewTypographerParser(),
			tokenParsers{},
		),
	)
}

// newBodyRenderer returns goldmark's HTML renderer with raw HTML written
// as it is, since cleaning follows; GFM's tables with align attributes,
// as the safe set has no style; strikethrough; footnotes; the core's own
// nodes and task list items; and code blocks as the walk highlighted
// them, or plain.
func newBodyRenderer() html.Renderer { //nolint:ireturn // goldmark's html.New returns its Renderer interface
	nodes := coreNodeRenderers(html.NodeRendererFunc(renderParagraph))
	nodes[ast.KindCodeBlock] = html.NodeRendererFunc(renderCodeBlock)
	return html.New(
		html.WithUnsafe(),
		html.WithExtensions(
			extension.NewTableHTMLRenderer(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
			extension.NewStrikethroughHTMLRenderer(),
			extension.NewFootnoteHTMLRenderer(),
		),
		html.WithNodeRenderers(nodes),
	)
}

// newLineRenderer returns the renderer of a line: the body's, with no
// paragraph element.
func newLineRenderer() html.Renderer { //nolint:ireturn // goldmark's html.New returns its Renderer interface
	return html.New(
		html.WithUnsafe(),
		html.WithExtensions(extension.NewStrikethroughHTMLRenderer()),
		html.WithNodeRenderers(coreNodeRenderers(html.NodeRendererFunc(renderLineParagraph))),
	)
}

// coreNodeRenderers returns the renderers of the core's own nodes, with
// paragraph for paragraphs.
func coreNodeRenderers(paragraph html.NodeRenderer) map[ast.NodeKind]html.NodeRenderer {
	return map[ast.NodeKind]html.NodeRenderer{
		ast.KindParagraph:    paragraph,
		kindHashtag:          html.NodeRendererFunc(renderHashtag),
		kindMention:          html.NodeRendererFunc(renderMention),
		kindPlaceholder:      html.NodeRendererFunc(renderPlaceholder),
		kindBlockPlaceholder: html.NodeRendererFunc(renderPlaceholder),
		kindUndrawn:          html.NodeRendererFunc(renderUndrawn),
		kindBlockUndrawn:     html.NodeRendererFunc(renderUndrawn),
	}
}

// renderLineParagraph writes a line's paragraph as its content alone,
// with a line break between two.
func renderLineParagraph(w io.Writer, _ []byte, n ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	if !entering && n.NextSibling() != nil {
		_, err := io.WriteString(w, "\n")
		return ast.WalkContinue, err
	}
	return ast.WalkContinue, nil
}

// walk is step (2): one pass over a parsed text that records its tags,
// mentions, whether it hides its signature and whether it highlighted a
// block, gives its headings their IDs, highlights each fenced block it
// can while its budget lasts, turns a hashtag or mention inside a link
// back into text, and replaces each maths node with a placeholder.
type walk struct {
	source   []byte
	base     BasePath
	nonce    string
	headings headingIDs

	spans       []placedSpan
	undrawn     int
	tags        []Tag
	tagKeys     map[string]bool
	mentions    []Mention
	mentionKeys map[string]bool
	// links are the links its mentions are given.
	links MentionLinks
	nosig bool
	code  bool

	// highlight highlights code blocks, within budget; with a zero
	// highlight, the walk highlights none.
	highlight highlighting
}

// highlighting is a highlighter and the budget it highlights within.
type highlighting struct {
	h      highlighter
	budget *budget
}

// newWalk returns a walk over source, whose hashtags link under base and
// whose placeholders carry nonce.
func newWalk(source []byte, base BasePath, nonce string) *walk {
	return &walk{source: source, base: base, nonce: nonce, tagKeys: map[string]bool{}, mentionKeys: map[string]bool{}}
}

// place is where in a text a node is: inside a link or an image's text,
// or not.
type place uint8

const (
	// outsideLink is a node no link or image holds.
	outsideLink place = iota
	// insideLink is a node inside a link's or an image's text, where a
	// hashtag or a mention is only text.
	insideLink
)

// children walks n's children, which are at p.
func (w *walk) children(n ast.Node, p place) {
	for c := n.FirstChild(); c != nil; {
		// Taken first: the walk may replace c.
		next := c.NextSibling()
		w.node(c, p)
		c = next
	}
}

// node walks n, which is at p.
func (w *walk) node(n ast.Node, p place) {
	if isNosig(n, w.source) {
		w.nosig = true
	}
	if m, ok := n.(mathsNode); ok {
		w.placeMaths(n, m)
		return
	}
	switch n := n.(type) {
	case *hashtag:
		if p == insideLink {
			toText(n, "#"+n.written)
			return
		}
		w.tag(n)
	case *mention:
		if p == insideLink {
			toText(n, n.written)
			return
		}
		w.mention(n)
	case *ast.Heading:
		var b strings.Builder
		plainText(n, w.source, &b, forSummary)
		id := w.headings.next(tidy(b.String()))
		n.SetAttribute("id", text.NewMultiLineValueFromString(id, text.IdentityDecoder))
		w.children(n, p)
	case *ast.CodeBlock:
		w.highlightBlock(n)
	case *ast.Link, *ast.Image:
		w.children(n, insideLink)
	default:
		w.children(n, p)
	}
}

// placeMaths records maths node n, which is m, and puts a placeholder in
// its place; past MaxMathSpans, it puts the TeX in its place instead.
func (w *walk) placeMaths(n ast.Node, m mathsNode) {
	if len(w.spans) >= MaxMathSpans {
		w.undrawn++
		n.Parent().ReplaceChild(n, newUndrawn(n, m.MathTeX()))
		return
	}
	mode := MathInline
	if m.MathDisplay() {
		mode = MathDisplay
	}
	_, block := n.(ast.BlockNode)
	class := placeholderClass(w.nonce, len(w.spans))
	tag := inlineTag(class)
	if block {
		tag = blockTag(class)
	}
	w.spans = append(w.spans, placedSpan{span: MathSpan{TeX: m.MathTeX(), Mode: mode}, tag: tag, block: block})
	n.Parent().ReplaceChild(n, newPlaceholder(n, class))
}

// highlightBlock leaves code block n's highlighted HTML in its
// highlightedAttr, when its language is one chroma knows and the budget
// lasts; else n stays plain.
func (w *walk) highlightBlock(n *ast.CodeBlock) {
	b := w.highlight.budget
	if b == nil {
		return
	}
	if b.spent() {
		// A block that would stay plain even with time left does not
		// prevent a comparison. Publishing can skip the lookup.
		if b.mode == comparePage && !b.interrupted {
			_, b.interrupted = lexerOf(n, w.source)
		}
		return
	}
	l, ok := lexerOf(n, w.source)
	if !ok {
		return
	}
	out, ok := w.highlight.h.highlight(l, n.Value.Str(w.source), b)
	if !ok {
		return
	}
	n.SetAttribute(highlightedAttr, text.NewMultiLineValueFromString(out, text.IdentityDecoder))
	w.code = true
}

// tag records hashtag h, its first spelling, unless its tag is recorded
// or MaxTags are, and sets its link.
func (w *walk) tag(h *hashtag) {
	key := TagKey(h.written)
	h.href = w.base.String() + "tag/" + url.PathEscape(key)
	if w.tagKeys[key] || len(w.tags) >= MaxTags {
		return
	}
	w.tagKeys[key] = true
	w.tags = append(w.tags, Tag{written: h.written, key: key})
}

// mention records m, its first spelling, unless it is recorded, and sets
// its link, if it has one.
func (w *walk) mention(m *mention) {
	m.href, _ = w.links.link(m.written)
	key := strings.ToLower(m.written)
	if w.mentionKeys[key] {
		return
	}
	w.mentionKeys[key] = true
	w.mentions = append(w.mentions, Mention{s: m.written})
}

// toText replaces n with a text node holding s.
func toText(n ast.Node, s string) {
	n.Parent().ReplaceChild(n, ast.NewText(text.NewSingleLineValueFromString(s, text.IdentityDecoder)))
}
