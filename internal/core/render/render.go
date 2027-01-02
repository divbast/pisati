// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark/v2/parser"
	ghtml "github.com/yuin/goldmark/v2/renderer/html"
)

// Version is the version of the renderer a render was made by. A stored
// render older than CurrentVersion is made again.
type Version uint32

// CurrentVersion is this renderer's version. It goes up whenever the same
// input would render differently.
const CurrentVersion Version = 3

// Fingerprint names the builds of the libraries a render depends on
// beyond this package's own code: the Markdown parser, the cleaner, the
// highlighter, the HTML tokenizer, the CSS parser, the maths engine and
// Temml. A stored render made under another Fingerprint is made again,
// as one older than CurrentVersion is, so a library update reaches every
// stored render. The zero Fingerprint names none: a Renderer made without
// one, as in a test.
type Fingerprint struct {
	s string
}

// fingerprintHexDigits is how many hex digits of SHA-256 a Fingerprint
// holds.
const fingerprintHexDigits = 16

// NewFingerprint returns the Fingerprint of parts, each naming one
// library's build, such as its module path and version: the first 16
// hex digits of SHA-256 over them, in order, so any change to any part
// gives another.
func NewFingerprint(parts []string) Fingerprint {
	h := sha256.New()
	for _, p := range parts {
		// The length first, so no two lists of parts hash alike.
		_, _ = h.Write([]byte(strconv.Itoa(len(p)) + ":" + p))
	}
	return Fingerprint{s: hex.EncodeToString(h.Sum(nil))[:fingerprintHexDigits]}
}

// String returns the fingerprint as the database keeps it: 16 hex
// digits, or "" for the zero Fingerprint.
func (f Fingerprint) String() string { return f.s }

// HTML is HTML this package made and cleaned, safe to place in a page as
// it is. Only this package makes one. The zero HTML is none.
type HTML struct {
	s string
}

// String returns the HTML.
func (h HTML) String() string { return h.s }

// IsZero reports whether h holds nothing.
func (h HTML) IsZero() bool { return h.s == "" }

// Config is what a Renderer is made with.
type Config struct {
	// MathsParser is the goldmark extension that finds maths, as the
	// maths library's NewParser gives it; nil when maths is not offered.
	// Its nodes are found by their MathTeX and MathDisplay methods.
	MathsParser parser.Extension
	// Fingerprint names the builds of the libraries renders depend on,
	// which the shell stamps each stored render with. The zero
	// Fingerprint names none.
	Fingerprint Fingerprint
	// Clock tells the time, which highlighting's budget,
	// HighlightBudget, is measured by. It is required, and must be safe
	// for concurrent use, as the Renderer is.
	Clock Clock
}

// Clock returns the current time, as time.Now does.
type Clock func() time.Time

// Renderer turns a post's Markdown into the HTML Pisati serves. It is
// safe for concurrent use.
type Renderer struct {
	clock       Clock
	fingerprint Fingerprint
	highlighter highlighter
	plain       *bodyParser
	maths       *bodyParser
	line        parser.Parser
	html        ghtml.Renderer
	lineHTML    ghtml.Renderer
}

// New returns a Renderer, or ErrNoClock for a Config with no Clock. The
// first call sets chroma's per-match limit, a global of chroma's, to
// HighlightMatchLimit.
// With a nil Config.MathsParser, Render refuses a text with maths on.
func New(c Config) (*Renderer, error) {
	if c.Clock == nil {
		return nil, ErrNoClock
	}
	setMatchLimit()
	h, err := newHighlighter()
	if err != nil {
		return nil, err
	}
	r := &Renderer{
		clock:       c.Clock,
		fingerprint: c.Fingerprint,
		highlighter: h,
		plain:       newBoundedParser(nil),
		line:        newLineParser(),
		html:        newBodyRenderer(),
		lineHTML:    newLineRenderer(),
	}
	if c.MathsParser != nil {
		r.maths = newBoundedParser(c.MathsParser)
	}
	return r, nil
}

// Fingerprint returns the Fingerprint r was made with.
func (r *Renderer) Fingerprint() Fingerprint { return r.fingerprint }

// Input is what a post is rendered from. The font, language and
// direction do not change the HTML, which the page places in an element
// that carries them.
type Input struct {
	Text   string
	Font   Font
	Lang   Lang
	Dir    Dir
	Base   BasePath
	Maths  MathsSwitch
	Trust  Trust
	IDs    IDPrefix
	Embeds EmbedHosts
	// Mentions are the links of the mentions found: a mention with one
	// renders as a link to it, and one without as text.
	Mentions MentionLinks
	// Spaces is how the blog's pages show the text's line breaks and
	// runs of spaces. Only Kept reads it: the page's HTML is the same.
	Spaces Spaces
}

// Output is a render of a post.
type Output struct {
	// Body is the post's HTML; Excerpt is the HTML of what comes before
	// its <!--more-->, and zero when it has none.
	Body, Excerpt HTML
	// Summary is the post's plain text, at most SummaryRunes characters;
	// DisplayTitle is its first sentence, at most DisplayTitleRunes, or
	// "" when it has no text.
	Summary, DisplayTitle string
	// Tags are the post's tags, each once, in the order first written,
	// at most MaxTags; Mentions its mentions, each once.
	Tags     []Tag
	Mentions []Mention
	// Needs is what the page showing the post needs.
	Needs Needs
	// Signature is whether the blog's signature follows the post.
	Signature SignatureRule
	// MathsFailed counts the spans of maths shown as TeX, as they were
	// not drawn.
	MathsFailed int
	// Version is the renderer's, and Fingerprint the libraries' it was
	// made with.
	Version     Version
	Fingerprint Fingerprint
}

// Render renders in, drawing its maths with m when in.Maths is MathsOn.
// It returns ErrTextTooLong for a text of more than MaxTextBytes,
// ErrNoMaths for maths on with no maths parser or a nil m, and an error
// wrapping ErrTooDeep for a text whose HTML nests too deep to clean.
//
// The pipeline, in order: (1) with FontCode the whole text is one
// preformatted block, nothing parsed; else goldmark parses it; (2) a walk
// records tags, mentions and shortcodes, gives headings IDs and replaces
// maths with placeholders; (3) goldmark writes HTML, raw HTML as it is,
// and fenced code in a language chroma knows as chroma's classes;
// (4) cleaning: the style filter, for the rich set, then bluemonday with
// the policy for in.Trust and in.Embeds, then the balancing pass; (5) the
// byte rewrites; (6) Needs is read from the cleaned HTML; (7) each
// placeholder found is swapped for its maths, and the stand-in for
// <!--emailsub-->, when the text has one at the top, for
// SubscribePlaceholder. The excerpt runs the same
// steps on the source before <!--more-->.
func (r *Renderer) Render(in Input, m Maths) (Output, error) {
	_, out, err := r.render(in, m)
	return out, err
}

// render is Render, also returning the body as step (4) left it.
func (r *Renderer) render(in Input, m Maths) (string, Output, error) {
	return r.renderPage(in, m, publishPage)
}

// Publishing falls back to plain code when time runs out. A comparison
// needs to know that the highlighting could differ on a later render.
type renderMode uint8

const (
	publishPage renderMode = iota
	comparePage
)

func (r *Renderer) renderPage(in Input, m Maths, mode renderMode) (string, Output, error) {
	if len(in.Text) > MaxTextBytes {
		return "", Output{}, ErrTextTooLong
	}
	p := r.plain
	if in.Maths == MathsOn {
		if r.maths == nil || isNoMaths(m) {
			return "", Output{}, ErrNoMaths
		}
		p = r.maths
	}
	nonce := mathNonce(in.Text)
	b := newBudget(r.clock)
	b.mode = mode
	body, err := r.renderPart(p, in, in.Text, nonce, b)
	if err != nil {
		return "", Output{}, err
	}
	var excerpt rendered
	if body.hasMore {
		if excerpt, err = r.renderPart(p, in, in.Text[:body.more], nonce, b); err != nil {
			return "", Output{}, err
		}
	}

	bodySpans, excerptSpans := found(body.html, nonce, body.spans), found(excerpt.html, nonce, excerpt.spans)
	var bodyResults, excerptResults []MathResult
	if len(bodySpans)+len(excerptSpans) > 0 {
		bodyResults, excerptResults = drawAll(m, bodySpans, excerptSpans)
	}
	// MathsFailed counts the body's spans: the excerpt's are its own,
	// drawn from the same results. The spans past MaxMathSpans the walk
	// wrote as TeX count too.
	bodyHTML, bodyDrawn, failed := swap(body.html, bodySpans, bodyResults)
	failed += body.undrawn
	excerptHTML, excerptDrawn, _ := swap(excerpt.html, excerptSpans, excerptResults)
	bodyHTML, excerptHTML = placeSubscribe(bodyHTML, nonce), placeSubscribe(excerptHTML, nonce)

	if mode == comparePage && b.interrupted {
		return "", Output{}, ErrHighlightBudget
	}

	needs := body.needs.union(excerpt.needs)
	needs.Maths = bodyDrawn || excerptDrawn
	needs.Code = body.code || excerpt.code
	summary, title := summaryOf(body.plain)
	signature := SignatureShown
	if body.nosig {
		signature = SignatureHidden
	}
	return body.cleaned, Output{
		Body:         HTML{s: bodyHTML},
		Excerpt:      HTML{s: excerptHTML},
		Summary:      summary,
		DisplayTitle: title,
		Tags:         body.tags,
		Mentions:     body.mentions,
		Needs:        needs,
		Signature:    signature,
		MathsFailed:  failed,
		Version:      CurrentVersion,
		Fingerprint:  r.fingerprint,
	}, nil
}

// rendered is a text taken through steps (1) to (6).
type rendered struct {
	// cleaned is the HTML as step (4) left it; html is it after the
	// byte rewrites, with its placeholders still in it.
	cleaned, html string
	spans         []placedSpan
	undrawn       int
	tags          []Tag
	mentions      []Mention
	plain         string
	needs         Needs
	more          int
	hasMore       bool
	nosig         bool
	code          bool
}

// renderPart takes text, all of in.Text or the part before its
// <!--more-->, through steps (1) to (6), parsed by p, highlighting code
// within b.
func (r *Renderer) renderPart(p *bodyParser, in Input, text, nonce string, b *budget) (rendered, error) {
	var out rendered
	var raw string
	if in.Font == FontCode {
		raw = "<pre><code>" + html.EscapeString(text) + "</code></pre>\n"
		out.plain = tidy(text)
	} else {
		source := []byte(text)
		doc := p.Parse(source)
		var plain strings.Builder
		plainText(doc, source, &plain, forSummary)
		out.plain = tidy(plain.String())
		out.more, out.hasMore = moreOffset(doc, source)
		placeSubscribeMark(doc, source, nonce)
		w := newWalk(source, in.Base, nonce)
		w.links = in.Mentions
		w.highlight = highlighting{h: r.highlighter, budget: b}
		w.children(doc, outsideLink)
		out.spans, out.undrawn, out.tags, out.mentions, out.nosig, out.code = w.spans, w.undrawn, w.tags, w.mentions, w.nosig, w.code
		var b strings.Builder
		if err := r.html.Render(&b, source, doc); err != nil {
			return rendered{}, fmt.Errorf("render: writing the HTML: %w", err)
		}
		raw = b.String()
	}
	cleaned, err := cleanHTML(raw, in.Trust, in.Embeds)
	if err != nil {
		return rendered{}, err
	}
	out.cleaned = cleaned
	out.needs = needsOf(cleaned)
	out.html = rewrite(cleaned, in.Trust, in.IDs)
	return out, nil
}

// Tags returns the tags Render records of text in font f with maths
// switched sw: each once, in the order first written, at most MaxTags,
// found by the same parser and walk, but with nothing drawn, written or
// cleaned. It returns ErrTextTooLong for a text of more than
// MaxTextBytes, and ErrNoMaths for maths on with no maths parser.
func (r *Renderer) Tags(text string, f Font, sw MathsSwitch) ([]Tag, error) {
	w, err := r.scan(text, f, sw)
	if err != nil {
		return nil, err
	}
	return w.tags, nil
}

// Mentions returns the mentions Render records of text in font f with
// maths switched sw: each once, its case aside, as first written, in that
// order, found as Tags finds tags. It returns what Tags returns.
func (r *Renderer) Mentions(text string, f Font, sw MathsSwitch) ([]Mention, error) {
	w, err := r.scan(text, f, sw)
	if err != nil {
		return nil, err
	}
	return w.mentions, nil
}

// scan parses text in font f with maths switched sw, and walks it as
// Render does, with nothing drawn, written or cleaned: it returns the
// walk, which for the code font, which parses nothing, has found nothing,
// or the errors Tags returns.
func (r *Renderer) scan(text string, f Font, sw MathsSwitch) (*walk, error) {
	if len(text) > MaxTextBytes {
		return nil, ErrTextTooLong
	}
	p := r.plain
	if sw == MathsOn {
		if r.maths == nil {
			return nil, ErrNoMaths
		}
		p = r.maths
	}
	source := []byte(text)
	w := newWalk(source, BasePath{}, mathNonce(text))
	if f != FontCode {
		w.children(p.Parse(source), outsideLink)
	}
	return w, nil
}

// RenderLine renders text, a line of inline Markdown such as a blog's
// description, for a writer of trust t: no block element, no IDs, no
// frames or media and no maths. Its hashtags link under base. It returns
// ErrTextTooLong for a text of more than MaxTextBytes, and an error
// wrapping ErrTooDeep as Render does.
func (r *Renderer) RenderLine(text string, base BasePath, t Trust) (HTML, error) {
	if len(text) > MaxTextBytes {
		return HTML{}, ErrTextTooLong
	}
	source := []byte(text)
	doc := r.line.Parse(source)
	newWalk(source, base, "").children(doc, outsideLink)
	var b strings.Builder
	if err := r.lineHTML.Render(&b, source, doc); err != nil {
		return HTML{}, fmt.Errorf("render: writing the HTML: %w", err)
	}
	cleaned, err := cleanSet(b.String(), t, EmbedHosts{}, setLine)
	if err != nil {
		return HTML{}, err
	}
	return HTML{s: rewriteLinks(cleaned, t)}, nil
}

// LineText returns the plain text of text, a line of inline Markdown as
// RenderLine takes, for a page's description and its preview card: its
// words without their markup, a link's text without its address and no
// raw HTML, on one line, as a post's summary is, with each run of white
// space one space, none at either end, and no control character or bidi
// override. It returns ErrTextTooLong for a text of more than
// MaxTextBytes.
func (r *Renderer) LineText(text string) (string, error) {
	if len(text) > MaxTextBytes {
		return "", ErrTextTooLong
	}
	source := []byte(text)
	var b strings.Builder
	plainText(r.line.Parse(source), source, &b, forSummary)
	return tidy(b.String()), nil
}
