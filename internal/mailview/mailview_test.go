// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview_test

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// update rewrites the golden files from what the package writes now:
// go test ./internal/mailview -run 'Golden' -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what the package writes now")

// The values every test's messages are written with.
const (
	site     = "Riverside"
	base     = "https://riverside.example"
	blogURL  = "https://riverside.example/notes/"
	postURL  = "https://riverside.example/notes/a-post"
	unsubURL = "https://riverside.example/_/unsubscribe/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	link     = "https://riverside.example/_/subscription/BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

// at is the moment every account message names.
var at = time.Date(2026, time.November, 26, 14, 5, 0, 0, time.UTC)

// placeholder is the unsubscribe placeholder of every test's mailing.
var placeholder = mailview.Placeholder([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})

// palette is the colours of every test's HTML message.
func palette(t *testing.T) mail.Palette {
	t.Helper()
	hue, err := blog.ParseAccentHue("200")
	if err != nil {
		t.Fatal(err)
	}
	return mail.PaletteFor(hue)
}

// golden compares got with testdata/golden/name, or rewrites the file
// under -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Join("testdata", "golden"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	}()
	if *update {
		if err := dir.WriteFile(name, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := dir.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n got: %q\nwant: %q", name, got, want)
	}
}

// goldenParts compares each part of p with its golden file, and checks
// the text part is format=flowed of no line too long, and decodes to
// text that holds no placeholder.
func goldenParts(t *testing.T, name string, p mailview.Parts) {
	t.Helper()
	golden(t, name+".subject.txt", p.Subject+"\n")
	golden(t, name+".txt", p.Flowed)
	if p.HTML != "" {
		golden(t, name+".html.golden", p.HTML)
	}
	for line := range strings.SplitSeq(p.Flowed, "\n") {
		if n := len([]rune(line)); n > mailkit.FlowedWidth && strings.Contains(strings.TrimSpace(line), " ") {
			t.Errorf("%s: the line %q is %d characters, and could be broken", name, line, n)
		}
	}
	if strings.Contains(p.Flowed+p.HTML, mailview.UnsubscribePlaceholderPrefix) {
		t.Errorf("%s still holds the placeholder", name)
	}
}

// accountValues is every value any account message names.
func accountValues() mailview.AccountValues {
	return mailview.AccountValues{
		Site: site, Base: base, Username: "ana", Browser: "Firefox", System: "Linux",
		What: msg.MailAdminResetWhat(msg.English, app.ResetPassword),
		Link: "https://riverside.example/login/reset/CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC", At: at, CodesLeft: 3,
		Blog: "harbour", Standing: blog.StandingSuspended, Reason: "Spam links", Signups: 2, Reports: 1,
		Token: madeToken(),
	}
}

// madeToken is the token every token-made message tells of: the
// approved text's example.
func madeToken() app.TokenInfo {
	name, err := apitoken.NewName("laptop publishing script")
	if err != nil {
		panic(err)
	}
	scopes, err := apitoken.NewScopes(apitoken.ScopeRead, apitoken.ScopeCreate)
	if err != nil {
		panic(err)
	}
	return app.TokenInfo{
		Name: name, Scopes: scopes, AllBlogs: true, Made: at,
		Ends: time.Date(2027, time.March, 18, 9, 0, 0, 0, time.UTC),
	}
}

// accountKinds are the kinds Account writes.
var accountKinds = []mail.Kind{
	mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
	mail.KindAdminReset, mail.KindReset, mail.KindAddressConfirm, mail.KindAddressChanging,
	mail.KindAddressRemoved, mail.KindAddressTaken, mail.KindAddressReported, mail.KindBlogStanding,
	mail.KindAdminDigest, mail.KindTokenMade,
}

// TestAccountGolden: every account message, as plain text alone, signed
// with the site's name and address, against its golden files.
func TestAccountGolden(t *testing.T) {
	for _, k := range accountKinds {
		t.Run(k.String(), func(t *testing.T) {
			p, err := mailview.Account(msg.English, k, accountValues())
			if err != nil {
				t.Fatalf("Account(%s) = %v", k, err)
			}
			if p.HTML != "" {
				t.Errorf("Account(%s) has an HTML part", k)
			}
			if !strings.HasSuffix(p.Flowed, "\n\n-- \nRiverside\nhttps://riverside.example") {
				t.Errorf("Account(%s) does not end with the signature: %q", k, p.Flowed)
			}
			goldenParts(t, "account-"+k.String(), p)
		})
	}
	// A blog's standing, hidden with no reason, and made normal again.
	for _, c := range []struct {
		name     string
		standing blog.Standing
	}{{"hidden", blog.StandingHidden}, {"normal", blog.StandingNormal}} {
		v := accountValues()
		v.Standing, v.Reason = c.standing, ""
		p, err := mailview.Account(msg.English, mail.KindBlogStanding, v)
		if err != nil {
			t.Fatalf("Account(blog-standing, %s) = %v", c.name, err)
		}
		goldenParts(t, "account-blog-standing-"+c.name, p)
	}
	p, err := mailview.Admin(msg.English, site, "Planned\tdowntime", "The site is down on Sunday\r\nfrom 2 to 4.   \n\n")
	if err != nil {
		t.Fatalf("Admin = %v", err)
	}
	goldenParts(t, "admin-message", p)
}

// TestAccountRefusals: Account refuses a kind that is not an account
// message's, and a message without a value it names; Admin refuses no
// subject, no site or no text.
func TestAccountRefusals(t *testing.T) {
	for _, k := range []mail.Kind{0, mail.KindSubscribeConfirm, mail.KindNewsletter, mail.KindTest, mail.KindAdminMessage} {
		if _, err := mailview.Account(msg.English, k, accountValues()); !errors.Is(err, mailview.ErrKind) {
			t.Errorf("Account(%v) = %v, want ErrKind", k, err)
		}
	}
	for _, c := range []struct {
		k    mail.Kind
		drop func(*mailview.AccountValues)
	}{
		{mail.KindMethodChanged, func(v *mailview.AccountValues) { v.Site = "" }},
		{mail.KindMethodChanged, func(v *mailview.AccountValues) { v.Base = "" }},
		{mail.KindMethodChanged, func(v *mailview.AccountValues) { v.Username = "" }},
		{mail.KindRecoveryUsed, func(v *mailview.AccountValues) { v.At = time.Time{} }},
		{mail.KindSecondStepFailed, func(v *mailview.AccountValues) { v.Browser = "" }},
		{mail.KindNewBrowser, func(v *mailview.AccountValues) { v.System = "" }},
		{mail.KindAdminReset, func(v *mailview.AccountValues) { v.What = "" }},
		{mail.KindReset, func(v *mailview.AccountValues) { v.Link = "" }},
		{mail.KindAddressConfirm, func(v *mailview.AccountValues) { v.Link = "" }},
		{mail.KindAddressChanging, func(v *mailview.AccountValues) { v.At = time.Time{} }},
		{mail.KindAddressRemoved, func(v *mailview.AccountValues) { v.Link = "" }},
		{mail.KindAddressTaken, func(v *mailview.AccountValues) { v.At = time.Time{} }},
		{mail.KindAddressReported, func(v *mailview.AccountValues) { v.Username = "" }},
		{mail.KindBlogStanding, func(v *mailview.AccountValues) { v.Blog = "" }},
		{mail.KindBlogStanding, func(v *mailview.AccountValues) { v.Standing = 0 }},
		{mail.KindBlogStanding, func(v *mailview.AccountValues) { v.At = time.Time{} }},
		{mail.KindAdminDigest, func(v *mailview.AccountValues) { v.Signups, v.Reports = 0, 0 }},
		{mail.KindTokenMade, func(v *mailview.AccountValues) { v.Token = app.TokenInfo{} }},
	} {
		v := accountValues()
		c.drop(&v)
		if _, err := mailview.Account(msg.English, c.k, v); !errors.Is(err, mailview.ErrMissing) {
			t.Errorf("Account(%s) without a value it names = %v, want ErrMissing", c.k, err)
		}
	}
	for _, c := range []struct{ site, subject, text string }{
		{"", "s", "t"}, {site, " \n ", "t"}, {site, "s", " \n\n "},
	} {
		if _, err := mailview.Admin(msg.English, c.site, c.subject, c.text); !errors.Is(err, mailview.ErrMissing) {
			t.Errorf("Admin(%q, %q, %q) = %v, want ErrMissing", c.site, c.subject, c.text, err)
		}
	}
}

// blogValues is every value a blog confirmation names.
func blogValues(t *testing.T) mailview.BlogValues {
	return mailview.BlogValues{Blog: "Notes", Owner: "Ana", Link: link, Palette: palette(t)}
}

// TestBlogGolden: each blog confirmation in each format, against its
// golden files: text alone, or HTML with the same words in a text part.
func TestBlogGolden(t *testing.T) {
	for _, k := range []mail.Kind{mail.KindSubscribeConfirm, mail.KindReplyToConfirm} {
		for _, f := range []mail.Format{mail.FormatHTML, mail.FormatText} {
			t.Run(k.String()+"-"+f.String(), func(t *testing.T) {
				p, err := mailview.Blog(msg.English, k, f, blogValues(t))
				if err != nil {
					t.Fatalf("Blog(%s, %s) = %v", k, f, err)
				}
				if (p.HTML != "") != (f == mail.FormatHTML) {
					t.Errorf("Blog(%s, %s) has an HTML part: %v", k, f, p.HTML != "")
				}
				goldenParts(t, "blog-"+k.String()+"-"+f.String(), p)
				if strings.Contains(p.HTML, "chroma") {
					t.Error("the confirmation carries the rules of highlighted code")
				}
				if p.HTML != "" {
					checkInlined(t, p.HTML)
					checkAccessible(t, p.HTML)
					checkLinks(t, p.HTML, []string{link})
				}
			})
		}
	}
}

// TestBlogRefusals: Blog refuses a kind that is not a blog
// confirmation's, a format it does not know, and a confirmation without
// a value it names.
func TestBlogRefusals(t *testing.T) {
	for _, k := range []mail.Kind{0, mail.KindReset, mail.KindNewsletter, mail.KindTest} {
		if _, err := mailview.Blog(msg.English, k, mail.FormatText, blogValues(t)); !errors.Is(err, mailview.ErrKind) {
			t.Errorf("Blog(%v) = %v, want ErrKind", k, err)
		}
	}
	if _, err := mailview.Blog(msg.English, mail.KindSubscribeConfirm, 0, blogValues(t)); !errors.Is(err, mailview.ErrFormat) {
		t.Errorf("Blog with no format = %v, want ErrFormat", err)
	}
	for _, c := range []struct {
		k    mail.Kind
		drop func(*mailview.BlogValues)
	}{
		{mail.KindSubscribeConfirm, func(v *mailview.BlogValues) { v.Blog = "" }},
		{mail.KindSubscribeConfirm, func(v *mailview.BlogValues) { v.Link = "" }},
		{mail.KindReplyToConfirm, func(v *mailview.BlogValues) { v.Owner = "" }},
	} {
		v := blogValues(t)
		c.drop(&v)
		if _, err := mailview.Blog(msg.English, c.k, mail.FormatHTML, v); !errors.Is(err, mailview.ErrMissing) {
			t.Errorf("Blog(%s) without a value it names = %v, want ErrMissing", c.k, err)
		}
	}
}

// postBody is the mail form of the post every newsletter test sends: a
// heading, links, highlighted code, a quotation, a list, a table and an
// image, as mail.Content writes them.
const postBody = `<p>The river rose again this week. Read <a href="https://riverside.example/notes/earlier">the earlier note</a> ` +
	`or the gauge at <a href="https://gauge.example/r/12">https://gauge.example/r/12</a>.</p>
<h2>Readings</h2>
<pre class="chroma"><code><span class="line"><span class="cl"><span class="kd">func</span> <span class="nf">level</span><span class="p">()</span> <span class="kt">int</span> <span class="p">{</span>
</span></span><span class="line"><span class="cl">	<span class="k">return</span> <span class="mi">42</span>
</span></span><span class="line"><span class="cl"><span class="p">}</span>
</span></span></code></pre>
<blockquote><p>The water stops at the third step.</p><p>It always has.</p></blockquote>
<ul><li>Monday: <code>3.1 m</code></li><li>Tuesday: 3.4 m</li></ul>
<table><tbody><tr><th>Day</th><th>Level</th></tr><tr><td>Wed</td><td>3.6</td></tr></tbody></table>
<p><img src="https://riverside.example/media/river.jpg" alt="The river at the bridge"/></p>
<h3>Next</h3>
<p>More on Friday.</p>
`

// newsletterValues is a newsletter of postBody, whole.
func newsletterValues(t *testing.T) mailview.NewsletterValues {
	return mailview.NewsletterValues{
		Title: "High water", Blog: "Notes", BlogURL: blogURL, PostURL: postURL, Body: postBody,
		Postal: "1 Quay Street\nRiverside", Palette: palette(t), Lang: "en-GB", Dir: "ltr", Placeholder: placeholder,
	}
}

// TestNewsletterGolden: a newsletter in each format, whole, as an
// excerpt and untitled, each subscriber's copy against its golden files,
// and its HTML accessible.
func TestNewsletterGolden(t *testing.T) {
	for _, f := range []mail.Format{mail.FormatHTML, mail.FormatText} {
		for _, c := range []struct {
			name   string
			change func(*mailview.NewsletterValues)
		}{
			{"whole", func(*mailview.NewsletterValues) {}},
			{"excerpt", func(v *mailview.NewsletterValues) {
				v.Excerpt, v.Body, v.Postal = true, "<p>The river rose again this week.</p>\n", ""
			}},
			{"untitled", func(v *mailview.NewsletterValues) { v.Title, v.Body = "", "<p>Short.</p>" }},
			{"quote-marks", func(v *mailview.NewsletterValues) {
				v.Title, v.Body, v.Postal = quoteMarksTitle, quoteMarksBody, quoteMarksPostal
			}},
		} {
			t.Run(f.String()+"-"+c.name, func(t *testing.T) {
				v := newsletterValues(t)
				c.change(&v)
				s, err := mailview.Newsletter(msg.English, f, v)
				if err != nil {
					t.Fatalf("Newsletter = %v", err)
				}
				if (s.HTML != "") != (f == mail.FormatHTML) {
					t.Errorf("Newsletter(%s) has HTML: %v", f, s.HTML != "")
				}
				p := s.For(unsubURL)
				goldenParts(t, "newsletter-"+f.String()+"-"+c.name, p)
				if p.HTML != "" {
					checkAccessible(t, p.HTML)
				}
			})
		}
	}
}

// TestNewsletterTextImagesAndLists: in a newsletter's text, an image is
// its alt text in brackets, or nothing without one, and each item of an
// ordered list keeps its number, from the list's start.
func TestNewsletterTextImagesAndLists(t *testing.T) {
	v := newsletterValues(t)
	v.Body = `<p><img src="https://e.org/h.png" alt="A heron at dawn"></p><p>Caption.<img src="https://e.org/x.png"></p>` +
		`<ol><li>one</li><li>two</li></ol><ol start="3"><li>three</li></ol><ul><li>dot</li></ul>`
	s, err := mailview.Newsletter(msg.English, mail.FormatText, v)
	if err != nil {
		t.Fatal(err)
	}
	want := "High water\n\n[A heron at dawn]\n\nCaption.\n\n1. one\n2. two\n\n3. three\n\n- dot\n\n"
	if !strings.HasPrefix(s.Text, want) {
		t.Errorf("the text starts\n%q\nwant\n%q", s.Text, want)
	}
}

// quoteMarksTitle, quoteMarksBody and quoteMarksPostal are a newsletter
// whose lines start with ">" outside a blockquote, in its title, in code
// and in a paragraph, then a blockquote, and a postal address line that
// starts with ">" too.
const (
	quoteMarksTitle  = "> Signs"
	quoteMarksBody   = "<pre><code>&gt;&gt;&gt; level = 3\nlevel\n</code></pre>\n<p>&gt; not a quote</p>\n<blockquote><p>A real quote.</p></blockquote>\n"
	quoteMarksPostal = "> Dock 4\nRiverside"
)

// TestTextQuotesOnlyBlockquotes: in the text part, only a blockquote's
// lines are quoted. Every other line that starts with ">", in a post's
// code or paragraphs, its title, a postal address or an admin's text,
// is space-stuffed, so a format=flowed reader shows it as text.
func TestTextQuotesOnlyBlockquotes(t *testing.T) {
	type line struct{ raw, decoded string }
	check := func(t *testing.T, flowed string, want []line, notQuoted []string) {
		t.Helper()
		raw := strings.Split(flowed, "\n")
		decoded := strings.Split(mailkit.DecodeFlowed(flowed), "\n")
		for _, w := range want {
			if !slices.Contains(raw, w.raw) {
				t.Errorf("the flowed text has no line %q:\n%s", w.raw, flowed)
			}
			if !slices.Contains(decoded, w.decoded) {
				t.Errorf("the decoded text has no line %q:\n%s", w.decoded, strings.Join(decoded, "\n"))
			}
		}
		for _, l := range raw {
			if strings.HasPrefix(l, ">") && !slices.Contains(notQuoted, l) {
				t.Errorf("the flowed line %q is quoted, but holds no blockquote's text", l)
			}
		}
	}
	for _, f := range []mail.Format{mail.FormatHTML, mail.FormatText} {
		t.Run("newsletter-"+f.String(), func(t *testing.T) {
			v := newsletterValues(t)
			v.Title, v.Body, v.Postal = quoteMarksTitle, quoteMarksBody, quoteMarksPostal
			s, err := mailview.Newsletter(msg.English, f, v)
			if err != nil {
				t.Fatalf("Newsletter = %v", err)
			}
			check(t, s.For(unsubURL).Flowed, []line{
				{"  > Signs", " > Signs"},
				{"  >>> level = 3", " >>> level = 3"},
				{"level", "level"},
				{"  > not a quote", " > not a quote"},
				{"> A real quote.", "> A real quote."},
				{"  > Dock 4", " > Dock 4"},
			}, []string{"> A real quote."})
		})
	}
	t.Run("admin", func(t *testing.T) {
		p, err := mailview.Admin(msg.English, "Riverside", "News", "> not a quote\n>> nor this")
		if err != nil {
			t.Fatalf("Admin = %v", err)
		}
		check(t, p.Flowed, []line{{"  > not a quote", " > not a quote"}, {"  >> nor this", " >> nor this"}}, nil)
	})
}

// TestNewsletterRefusals: Newsletter refuses a format it does not know,
// a newsletter without a value it names, and a placeholder Placeholder
// did not make.
func TestNewsletterRefusals(t *testing.T) {
	v := newsletterValues(t)
	if _, err := mailview.Newsletter(msg.English, 0, v); !errors.Is(err, mailview.ErrFormat) {
		t.Errorf("Newsletter with no format = %v, want ErrFormat", err)
	}
	for _, drop := range []func(*mailview.NewsletterValues){
		func(v *mailview.NewsletterValues) { v.Blog = "" },
		func(v *mailview.NewsletterValues) { v.BlogURL = "" },
		func(v *mailview.NewsletterValues) { v.PostURL = "" },
	} {
		v := newsletterValues(t)
		drop(&v)
		if _, err := mailview.Newsletter(msg.English, mail.FormatHTML, v); !errors.Is(err, mailview.ErrMissing) {
			t.Errorf("Newsletter without a value it names = %v, want ErrMissing", err)
		}
	}
	for _, p := range []string{
		"", mailview.UnsubscribePlaceholderPrefix, mailview.UnsubscribePlaceholderPrefix + "-0102",
		strings.ToUpper(placeholder), mailview.UnsubscribePlaceholderPrefix + "-" + strings.Repeat("g", 32),
	} {
		v := newsletterValues(t)
		v.Placeholder = p
		if _, err := mailview.Newsletter(msg.English, mail.FormatHTML, v); !errors.Is(err, mailview.ErrPlaceholder) {
			t.Errorf("Newsletter with the placeholder %q = %v, want ErrPlaceholder", p, err)
		}
	}
	v.Body = strings.Repeat("<div>", 600)
	if _, err := mailview.Newsletter(msg.English, mail.FormatHTML, v); !errors.Is(err, mail.ErrTooDeep) {
		t.Errorf("Newsletter of 600 nested divs = %v, want mail.ErrTooDeep", err)
	}
}

// parseDoc parses the HTML message s, failing the test when it does not
// parse.
func parseDoc(t *testing.T, s string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatalf("the message does not parse: %v", err)
	}
	return doc
}

// elements returns every element of n named one of names, in document
// order.
func elements(n *html.Node, names ...string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && slices.Contains(names, n.Data) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

// attr returns n's attribute key, and whether it has one.
func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// text returns the text n holds.
func text(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// checkInlined fails the test unless every p, a, h1 to h3, pre, code and
// blockquote of the HTML message s carries a style; its head holds one
// style element, the prefers-color-scheme block alone, with every
// declaration !important, so it wins over the inlined light colours; and
// no class is left but chroma's, which that block reads.
func checkInlined(t *testing.T, s string) {
	t.Helper()
	doc := parseDoc(t, s)
	for _, n := range elements(doc, "p", "a", "h1", "h2", "h3", "pre", "code", "blockquote") {
		if v, ok := attr(n, "style"); !ok || v == "" {
			t.Errorf("a %s carries no style", n.Data)
		}
	}
	styles := elements(doc, "style")
	if len(styles) != 1 || styles[0].Parent.Data != "head" {
		t.Fatalf("the message has %d style elements, want the head's one", len(styles))
	}
	css := strings.TrimSpace(text(styles[0]))
	if !regexp.MustCompile(`^@media \(prefers-color-scheme: dark\)\s*\{`).MatchString(css) || !strings.HasSuffix(css, "}") ||
		strings.Count(css, "@media") != 1 {
		t.Errorf("the head's style is not one prefers-color-scheme block:\n%s", css)
	}
	for d := range strings.SplitSeq(css, ";") {
		if strings.Contains(d, ":") && strings.Contains(d, "#") && !strings.Contains(d, "!important") {
			t.Errorf("the dark block's declaration %q is not !important", d)
		}
	}
	code := false
	for _, n := range elements(doc, "pre", "span", "p", "a", "code", "div", "td", "th", "li", "h1", "h2", "h3", "main", "footer") {
		v, ok := attr(n, "class")
		switch {
		case !ok:
		case n.Data == "pre" && v == "chroma":
			code = true
		case n.Data == "span" && code:
		default:
			t.Errorf("a %s keeps the class %q", n.Data, v)
		}
	}
}

// checkAccessible fails the test unless the HTML message s has a lang, a
// dir and a title, a level-one heading first, headings that never skip a
// level, and no link without text.
func checkAccessible(t *testing.T, s string) {
	t.Helper()
	doc := parseDoc(t, s)
	root := elements(doc, "html")[0]
	for _, key := range []string{"lang", "dir"} {
		if v, ok := attr(root, key); !ok || v == "" {
			t.Errorf("html has no %s", key)
		}
	}
	if titles := elements(doc, "title"); len(titles) != 1 || strings.TrimSpace(text(titles[0])) == "" {
		t.Error("the message has no title")
	}
	if len(elements(doc, "main")) != 1 {
		t.Error("the message has no main")
	}
	headings := elements(doc, "h1", "h2", "h3", "h4", "h5", "h6")
	if len(headings) == 0 || headings[0].Data != "h1" || strings.TrimSpace(text(headings[0])) == "" {
		t.Error("the message has no level-one heading first")
	}
	level := 0
	for _, h := range headings {
		n := int(h.Data[1] - '0')
		if n > level+1 {
			t.Errorf("an %s follows an h%d", h.Data, level)
		}
		level = n
	}
	for _, a := range elements(doc, "a") {
		if strings.TrimSpace(text(a)) == "" {
			t.Error("a link has no text")
		}
	}
}

// checkLinks fails the test unless the HTML message s links exactly to
// want, in order, each href as given, and shows no image but the post's.
func checkLinks(t *testing.T, s string, want []string) {
	t.Helper()
	doc := parseDoc(t, s)
	var got []string
	for _, a := range elements(doc, "a") {
		href, _ := attr(a, "href")
		got = append(got, href)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the links are\n%q\nwant\n%q", got, want)
	}
	for _, n := range elements(doc, "img", "link", "script", "iframe", "object", "embed", "base") {
		if src, _ := attr(n, "src"); n.Data != "img" || src != "https://riverside.example/media/river.jpg" {
			t.Errorf("the message holds a %s %q", n.Data, src)
		}
	}
	if strings.Contains(s, "url(") || strings.Contains(strings.ToLower(s), "background=") {
		t.Error("the message loads something through its style")
	}
}

// TestNewsletterHTMLIsInlined: every p, a, h1 to h3, pre, code and
// blockquote carries a style; the head holds only the dark block; no
// class is left but chroma's; and a highlighted token has its light
// colour inline and its dark one in the head.
func TestNewsletterHTMLIsInlined(t *testing.T) {
	s, err := mailview.Newsletter(msg.English, mail.FormatHTML, newsletterValues(t))
	if err != nil {
		t.Fatal(err)
	}
	p := s.For(unsubURL)
	checkInlined(t, p.HTML)
	if !strings.Contains(p.HTML, `<span class="kd" style="color: #cf222e;">func</span>`) {
		t.Error("the keyword func does not carry github's colour inline")
	}
	if !regexp.MustCompile(`\.chroma \.kd \{\s*color: #ff7b72 !important;\s*\}`).MatchString(p.HTML) {
		t.Error("the head's block does not give the keyword github-dark's colour")
	}
	pal := palette(t)
	for _, c := range []string{pal.Light.Canvas, pal.Light.Text, pal.Light.Accent, pal.Dark.Canvas, pal.Dark.Text, pal.Dark.Accent} {
		if !strings.Contains(p.HTML, c) {
			t.Errorf("the message never uses the palette's colour %s", c)
		}
	}
}

// TestNewsletterHasNoTracking: the newsletter links only to the post's
// own links, the post, the blog and the unsubscribe address, each href
// as given; it shows no image but the post's, and loads nothing else.
func TestNewsletterHasNoTracking(t *testing.T) {
	v := newsletterValues(t)
	v.Excerpt = true
	s, err := mailview.Newsletter(msg.English, mail.FormatHTML, v)
	if err != nil {
		t.Fatal(err)
	}
	p := s.For(unsubURL)
	checkLinks(t, p.HTML, []string{
		"https://riverside.example/notes/earlier", "https://gauge.example/r/12", postURL, blogURL, unsubURL,
	})
	for _, h := range []string{"https://riverside.example/notes/earlier", "https://gauge.example/r/12", postURL, blogURL, unsubURL} {
		if !strings.Contains(p.Flowed, h) {
			t.Errorf("the text part lacks the link %s", h)
		}
	}
}

// TestSnapshotFor: the placeholder appears once in each part of the
// snapshot, and each subscriber's copy holds their own address there
// alone, its text flowed after; a post that holds the placeholder's bare
// prefix keeps it as written; and a zero Snapshot gives its parts as they
// are.
func TestSnapshotFor(t *testing.T) {
	v := newsletterValues(t)
	v.Body = "<p>The text " + mailview.UnsubscribePlaceholderPrefix + " is the post's own.</p>"
	s, err := mailview.Newsletter(msg.English, mail.FormatHTML, v)
	if err != nil {
		t.Fatal(err)
	}
	if s.Placeholder != placeholder {
		t.Errorf("the snapshot keeps the placeholder %q, want %q", s.Placeholder, placeholder)
	}
	for name, part := range map[string]string{"HTML": s.HTML, "Text": s.Text} {
		if n := strings.Count(part, placeholder); n != 1 {
			t.Errorf("the snapshot's %s holds the placeholder %d times, want once", name, n)
		}
		if n := strings.Count(part, mailview.UnsubscribePlaceholderPrefix); n != 2 {
			t.Errorf("the snapshot's %s holds the prefix %d times, want the post's and the placeholder's", name, n)
		}
	}
	long := "https://riverside.example/_/unsubscribe/" + strings.Repeat("D", 43) + "?a=1&b=2"
	p := s.For(long)
	if strings.Contains(p.HTML+p.Flowed, placeholder) {
		t.Error("a copy still holds the placeholder")
	}
	if !strings.Contains(p.HTML, `href="`+strings.ReplaceAll(long, "&", "&amp;")+`"`) {
		t.Error("the copy's HTML does not link the subscriber's own address, escaped")
	}
	if got := mailkit.DecodeFlowed(p.Flowed); !strings.Contains(got, "\n"+msg.MailUnsubscribeText(msg.English, long)+"\n") {
		t.Errorf("the copy's text does not hold the subscriber's line:\n%s", got)
	}
	if p.Flowed != mailkit.EncodeFlowed(strings.ReplaceAll(s.Text, placeholder, long), mailkit.FlowedWidth) {
		t.Error("the copy's text is not the snapshot's, its placeholder replaced, then flowed")
	}
	if strings.Count(p.HTML+p.Flowed, mailview.UnsubscribePlaceholderPrefix) != 2 {
		t.Error("the post's own text lost the prefix it holds")
	}
	zero := mailview.Snapshot{Subject: "s", Text: "a b", HTML: "<p>x</p>"}
	if got := zero.For(long); got.HTML != "<p>x</p>" || got.Flowed != "a b" {
		t.Errorf("a Snapshot with no placeholder gives %+v, want its parts as they are", got)
	}
}

// TestHTMLAccessible: every HTML message has a lang, a dir and a title,
// a level-one heading, headings in order, and no link without text; a
// newsletter's main is in the post's language.
func TestHTMLAccessible(t *testing.T) {
	s, err := mailview.Newsletter(msg.English, mail.FormatHTML, newsletterValues(t))
	if err != nil {
		t.Fatal(err)
	}
	p := s.For(unsubURL)
	checkAccessible(t, p.HTML)
	main := elements(parseDoc(t, p.HTML), "main")[0]
	if lang, _ := attr(main, "lang"); lang != "en-GB" {
		t.Errorf("main's lang is %q, want the post's", lang)
	}
	if title := elements(parseDoc(t, p.HTML), "title")[0]; text(title) != "High water" {
		t.Errorf("the title is %q, want the post's", text(title))
	}
	b, err := mailview.Blog(msg.English, mail.KindSubscribeConfirm, mail.FormatHTML, blogValues(t))
	if err != nil {
		t.Fatal(err)
	}
	checkAccessible(t, b.HTML)
}
