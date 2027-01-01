// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// post answers ask for the post or page at a: its text, plain or as
// Gopher+ in the view its attributes list; or its attributes, for "!"
// and "$" alike, which lay the text out to state its size. A post's old
// address answers as moved.
func (h *Handler) post(ctx context.Context, ask gopher.Ask, a address.Post) (gopher.Answer, error) {
	page, err := h.reading.Post(ctx, stranger(), a.Blog, a.Slug)
	if m, ok := errors.AsType[*app.MovedError](err); ok {
		return h.moved(ctx, ask, m.To)
	}
	if err != nil {
		return nil, err
	}
	at := gophersite.Web{Address: a}
	menu := gophersite.Menu{At: at, Changed: page.Changed, Untitled: msg.Untitled(h.lang)}
	entry := postEntry(page.Frame, page.Post, at)
	switch ask := ask.(type) {
	case gopher.Plain:
		return h.text(page)
	case gopher.Fetch:
		one, err := h.entryAttributes(menu, entry)
		if err != nil {
			return nil, err
		}
		if !viewServed(ask, one.Views) {
			return nil, errUnknownView
		}
		return h.text(page)
	case gopher.ItemAttributes, gopher.AllAttributes:
		text, err := h.layout(page)
		if err != nil {
			return nil, err
		}
		entry.Size = sentSize(text)
		one, err := h.entryAttributes(menu, entry)
		if err != nil {
			return nil, err
		}
		return gopher.AttributeList{Of: []gopher.Attributes{one}}, nil
	}
	return nil, fmt.Errorf("a request asks for %T, which gopherview does not know, %s", ask, bug)
}

// text returns page's post as a text file.
func (h *Handler) text(page app.PostPage) (gopher.Answer, error) {
	text, err := h.layout(page)
	if err != nil {
		return nil, err
	}
	return gopher.Text{Body: text}, nil
}

// sentSize is the size of text as a Gopher+ answer sends it: each of its
// line breaks, which Layout writes as LF, sent as CRLF.
func sentSize(text string) int {
	return len(text) + strings.Count(text, "\n")
}

// layout returns page's post laid out as plain text: its title, its
// date as a blog's list shows one, its body, as the web shows it
// without the subscribe form, and the blog's signature, where its own
// page on the web shows one.
func (h *Handler) layout(page app.PostPage) (string, error) {
	if h.onLayout != nil {
		h.onLayout()
	}
	p, b := page.Post, page.Blog.Blog
	postURL, err := h.webURL(address.Post{Blog: b.Name, Slug: p.Slug})
	if err != nil {
		return "", err
	}
	d := plaintext.Document{
		Title: p.Title,
		Body:  plaintext.Part{HTML: p.Render.Body.WithoutSubscribe().String(), Page: postURL},
	}
	if day := dateOf(page.Frame, p); !day.IsZero() {
		d.Date = msg.GopherDate(h.lang, day)
	}
	if p.Kind == post.KindPost && !p.Render.SignatureHidden {
		d.Signature = plaintext.Part{HTML: page.Blog.Signature.String(), Page: postURL}
	}
	return plaintext.Layout(d, plaintext.Labels{
		Image: msg.GopherImage(h.lang), ImageOf: msg.GopherImageOf(h.lang, "%s"), Video: msg.GopherVideo(h.lang),
		Audio: msg.GopherAudio(h.lang), Embed: msg.GopherEmbed(h.lang),
	})
}

// postEntry returns p, a post or page of the blog of f, as a menu line
// leading to at: its title, its date where the blog's lists show one,
// and its summary as its abstract.
func postEntry(f app.Frame, p app.PublicPost, at gophersite.Place) gophersite.Entry {
	return gophersite.Entry{
		Type: gopher.TypeText, Text: titleOf(p.Title, p.Render.DisplayTitle), Date: dateOf(f, p), To: at,
		Changed: p.Changed, Lang: p.Lang, Abstract: p.Summary,
	}
}

// titleOf returns title, or display when title is "".
func titleOf(title, display string) string {
	if title == "" {
		return display
	}
	return title
}

// dateOf returns p's date, in its blog's zone, where the web shows one:
// for a post, not a page, of a blog, not a novel or a notebook; and the
// zero time elsewhere.
func dateOf(f app.Frame, p app.PublicPost) time.Time {
	if p.Kind != post.KindPost || f.Blog.Blog.Settings.Format != blog.FormatBlog {
		return time.Time{}
	}
	return p.Date
}

// moved answers ask for a post's old address, now at to, which the read
// rule lets a stranger read: a plain request gets a text giving its new
// gopher:// address, and any Gopher+ request error 3 with its item.
func (h *Handler) moved(ctx context.Context, ask gopher.Ask, to address.Address) (gopher.Answer, error) {
	a, ok := to.(address.Post)
	if !ok {
		return nil, fmt.Errorf("a post moved to %T, which is no post's address, %s", to, bug)
	}
	page, err := h.reading.Post(ctx, stranger(), a.Blog, a.Slug)
	if _, again := errors.AsType[*app.MovedError](err); again {
		// Renamed again since the first read: not found, rather than a
		// fault, and never followed further.
		return nil, &app.NotFoundError{}
	}
	if err != nil {
		return nil, err
	}
	at := gophersite.Web{Address: a}
	one, err := h.entryAttributes(gophersite.Menu{At: at, Changed: page.Changed, Untitled: msg.Untitled(h.lang)},
		postEntry(page.Frame, page.Post, at))
	if err != nil {
		return nil, err
	}
	switch ask.(type) {
	case gopher.Plain:
		where := h.origin.URL(gopher.TypeText, gophersite.Selector(h.mode, at))
		return gopher.Text{Body: msg.GopherMovedPlain(h.lang) + "\n" + where + "\n"}, nil
	case gopher.Fetch, gopher.ItemAttributes, gopher.AllAttributes:
		return gopher.Failure{
			Code: gopher.CodeMoved, Contact: h.origin.Contact, Message: msg.GopherMoved(h.lang), MovedTo: one.Item,
		}, nil
	}
	return nil, fmt.Errorf("a request asks for %T, which gopherview does not know, %s", ask, bug)
}
