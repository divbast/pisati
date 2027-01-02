// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"encoding/hex"
	"fmt"
	"html"
	"strings"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// UnsubscribePlaceholderPrefix starts the placeholder a newsletter's
// snapshot holds where each subscriber's unsubscribe address goes.
const UnsubscribePlaceholderPrefix = "PISATI-UNSUBSCRIBE-URL"

// placeholderBytes is how many random bytes follow the prefix.
const placeholderBytes = 16

// Placeholder returns the unsubscribe placeholder of one mailing, from
// random, 16 bytes the caller reads from crypto/rand for it alone: the
// prefix, a hyphen, and the bytes in lower-case hex. A post's own text
// cannot know it, so it never takes a subscriber's address.
func Placeholder(random [placeholderBytes]byte) string {
	return UnsubscribePlaceholderPrefix + "-" + hex.EncodeToString(random[:])
}

// validPlaceholder reports whether p is one Placeholder makes.
func validPlaceholder(p string) bool {
	suffix, ok := strings.CutPrefix(p, UnsubscribePlaceholderPrefix+"-")
	if !ok || len(suffix) != 2*placeholderBytes || strings.ToLower(suffix) != suffix {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}

// NewsletterValues are the values a newsletter shows.
type NewsletterValues struct {
	// Title is the post's title, or "" for a post with none.
	Title string
	// Blog is the blog's title, and BlogURL its address.
	Blog, BlogURL string
	// PostURL is the post's address.
	PostURL string
	// Body is the post's mail form (mail.Content), or its excerpt
	// (mail.Excerpt).
	Body string
	// Excerpt: Body is an excerpt, which a link to the post follows.
	Excerpt bool
	// Postal is the blog's postal address, on lines of its own, or "".
	Postal string
	// Palette is the blog's colours, for HTML.
	Palette mail.Palette
	// Lang and Dir are the post's language and direction, or "".
	Lang, Dir string
	// Placeholder is the mailing's unsubscribe placeholder, as
	// Placeholder makes it.
	Placeholder string
}

// Snapshot is a newsletter written once for every subscriber, which a
// mailing keeps: its subject, its HTML ("" for a blog that sends text
// alone) and its text before it is flowed, each holding Placeholder once
// where a subscriber's unsubscribe address goes.
type Snapshot struct {
	Subject, HTML, Text, Placeholder string
}

// For returns the copy of s for the subscriber whose unsubscribe address
// is unsubscribeURL: the placeholder replaced with it, escaped in the
// HTML, then the text flowed. A Snapshot with no placeholder gives its
// parts with nothing replaced.
func (s Snapshot) For(unsubscribeURL string) Parts {
	text, doc := s.Text, s.HTML
	if s.Placeholder != "" {
		text = strings.ReplaceAll(text, s.Placeholder, unsubscribeURL)
		doc = strings.ReplaceAll(doc, s.Placeholder, html.EscapeString(unsubscribeURL))
	}
	return Parts{Subject: s.Subject, Flowed: flowed(text), HTML: doc}
}

// Newsletter returns the snapshot of the newsletter of a post, in l and
// in the blog's format f, from v. Its subject is the post's title, or
// msg.MailNewsletterUntitled for a post with none. It holds the title,
// the post, the link to the rest after an excerpt, and the footer: why
// the reader gets it, the line that unsubscribes and the postal address.
// The text part holds the same: the post written from its HTML by
// k3a/html2text, each link kept as its text and its address, and the
// catalogue's lines in their text form; only the post's blockquotes are
// quoted, and every other line that starts with ">" is space-stuffed
// (mail.Unquoted). It
// adds no image, no link but the post's, the blog's and the unsubscribe
// address, and changes none of the post's. It returns ErrFormat for a
// format that is not one of mail's, ErrMissing for v without a blog,
// its address or the post's, ErrPlaceholder for a placeholder
// Placeholder did not make, and mail.ErrTooDeep for a body nested deeper
// than the parser allows.
func Newsletter(l msg.Lang, f mail.Format, v NewsletterValues) (Snapshot, error) {
	if f != mail.FormatHTML && f != mail.FormatText {
		return Snapshot{}, fmt.Errorf("%w: %d", ErrFormat, f)
	}
	if err := need(mail.KindNewsletter, v.Blog != "", v.BlogURL != "", v.PostURL != ""); err != nil {
		return Snapshot{}, err
	}
	if !validPlaceholder(v.Placeholder) {
		return Snapshot{}, ErrPlaceholder
	}
	title := strings.Join(strings.Fields(v.Title), " ")
	subject := mail.CleanSubject(title)
	if subject == "" {
		subject = mail.CleanSubject(msg.MailNewsletterUntitled(l, v.Blog))
	}
	body, err := plainText(v.Body)
	if err != nil {
		return Snapshot{}, err
	}
	postal := cleanText(v.Postal)
	text := newsletterText(l, v, title, body, postal)
	s := Snapshot{Subject: subject, Text: text, Placeholder: v.Placeholder}
	if f == mail.FormatText {
		return s, nil
	}
	s.HTML, err = newsletterHTML(l, v, title, subject, postal)
	if err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// newsletterText returns the text part of the newsletter of v: the
// title and the body, the link to the rest of an excerpt, and the footer
// with the cleaned postal address, as paragraphs.
func newsletterText(l msg.Lang, v NewsletterValues, title, body, postal string) string {
	var text []string
	for _, part := range []string{mail.Unquoted(title), body} {
		if part != "" {
			text = append(text, part)
		}
	}
	if v.Excerpt {
		text = append(text, mail.Unquoted(msg.MailReadFullPostText(l, v.PostURL)))
	}
	text = append(text, mail.Unquoted(msg.MailNewsletterFooter(l, v.Blog, v.BlogURL, v.Placeholder, postal)))
	return strings.Join(text, "\n\n")
}

// newsletterHTML returns the HTML part of the newsletter of v, with the
// post's title, the mail's subject and the cleaned postal address.
func newsletterHTML(l msg.Lang, v NewsletterValues, title, subject, postal string) (string, error) {
	n := newsletter{heading: title, body: v.Body, postURL: v.PostURL}
	attrs := templ.Attributes{}
	if v.Lang != "" {
		attrs["lang"] = v.Lang
	}
	if v.Dir != "" {
		attrs["dir"] = v.Dir
	}
	if n.heading == "" {
		n.heading = subject
		if len(attrs) > 0 {
			n.headingAttrs = templ.Attributes{"lang": l.Code(), "dir": l.Dir()}
		}
	}
	if v.Excerpt {
		n.readMore = msg.MailReadFullPost(l)
	}
	ft := footer{
		why:         msg.MailNewsletterWhy(l, v.Blog, v.BlogURL),
		unsubscribe: msg.MailUnsubscribe(l), unsubscribeURL: v.Placeholder,
	}
	if postal != "" {
		ft.postal = strings.Split(postal, "\n")
	}
	return render(page{
		lang: l.Code(), dir: l.Dir(), title: subject, style: stylesheet(v.Palette, codeLight, codeDark),
		mainAttrs: attrs, footer: newsletterFooter(ft),
	}, newsletterMain(n))
}
