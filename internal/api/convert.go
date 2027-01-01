// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// errNotOurs is a value the generated server let through that the API's
// own types refuse: the document and the core disagree, which is a bug.
var errNotOurs = errors.New("the document and the core disagree on a value")

// idOf returns the public ID a path names, or the zero PublicID for one
// that is none: no blog or post has it, so the use case answers it as no
// such thing, after it has checked the token's scope as for any other.
func idOf(id apigen.ID) account.PublicID {
	p, ok := account.ParsePublicID(string(id))
	if !ok {
		return account.PublicID{}
	}
	return p
}

// fields are the fields of a post a create and a save both send.
type fields struct {
	kind        apigen.Kind
	title, text string
	slug, lang  apigen.OptString
	date        apigen.OptNilDateTime
	dir         apigen.OptDir
	font        apigen.OptFont
	menu        apigen.OptInt
}

// edit returns f as the Edit of a use case: no date for a null or absent
// one, the instant to the second for one given; the blog's language for
// none, which the use case finds; the default font and direction for
// none; no place in the menu for none or 0.
func (f fields) edit() (app.Edit, error) {
	e := app.Edit{Title: f.title, Text: f.text, Slug: f.slug.Or(""), Lang: f.lang.Or(""), Date: post.NoDate{}}
	if at, ok := f.date.Get(); ok {
		e.Date = post.NewAt(at)
	}
	if m := f.menu.Or(0); m != 0 {
		e.Menu = strconv.Itoa(m)
	}
	var ok [3]bool
	e.Kind, ok[0] = post.ParseKind(string(f.kind))
	e.Font, ok[1] = render.ParseFont(string(f.font.Or(apigen.FontSerif)))
	e.Dir, ok[2] = render.ParseDir(string(f.dir.Or(apigen.DirAuto)))
	if ok != [3]bool{true, true, true} {
		return app.Edit{}, errNotOurs
	}
	return e, nil
}

// createFields returns the fields of a create's body.
func createFields(b *apigen.PostCreate) fields {
	return fields{
		kind: b.Kind, title: b.Title, text: b.Text, slug: b.Slug, lang: b.Lang, date: b.Date, dir: b.Dir,
		font: b.Font, menu: b.Menu,
	}
}

// saveFields returns the fields of a save's body.
func saveFields(b *apigen.PostSave) fields {
	return fields{
		kind: b.Kind, title: b.Title, text: b.Text, slug: b.Slug, lang: b.Lang, date: b.Date, dir: b.Dir,
		font: b.Font, menu: b.Menu,
	}
}

// createHow returns how a create's action saves the post.
func createHow(a apigen.PostCreateAction) (app.How, error) {
	switch a {
	case apigen.PostCreateActionSave:
		return app.HowSave, nil
	case apigen.PostCreateActionPublish:
		return app.HowPublish, nil
	}
	return 0, errNotOurs
}

// saveHow returns how a save's action saves the post.
func saveHow(a apigen.PostSaveAction) (app.How, error) {
	switch a {
	case apigen.PostSaveActionSave:
		return app.HowSave, nil
	case apigen.PostSaveActionPublish:
		return app.HowPublish, nil
	case apigen.PostSaveActionUnpublish:
		return app.HowUnpublish, nil
	}
	return 0, errNotOurs
}

// filterOf returns what a list of posts is narrowed to: the kind and the
// state given, and every kind or every state for none.
func filterOf(k apigen.OptKind, s apigen.OptState) (app.PostFilter, error) {
	var f app.PostFilter
	if v, ok := k.Get(); ok {
		kind, ok := post.ParseKind(string(v))
		if !ok {
			return app.PostFilter{}, errNotOurs
		}
		f.Kind = app.OnlyKind(kind)
	}
	if v, ok := s.Get(); ok {
		switch v {
		case apigen.StateDraft:
			f.State = post.Draft{}
		case apigen.StateScheduled:
			f.State = post.Scheduled{}
		case apigen.StatePublished:
			f.State = post.Published{}
		default:
			return app.PostFilter{}, errNotOurs
		}
	}
	return f, nil
}

// next returns the cursor of a list's next page: null on the last one.
func next(cursor string) apigen.NilString {
	if cursor == "" {
		return apigen.NilString{Null: true}
	}
	return apigen.NewNilString(cursor)
}

// stateOf returns s as the document spells it.
func stateOf(s post.State) apigen.State {
	return apigen.State(post.StateName(s))
}

// postOf returns v as the document has a post: its working copy, and its
// public address while it is published.
func (s *service) postOf(v app.PostView) (*apigen.Post, error) {
	p := v.Post
	out := &apigen.Post{
		ID: apigen.ID(p.PublicID.String()), Blog: apigen.ID(v.Copy.Blog.String()), Kind: apigen.Kind(p.Kind.String()),
		State: stateOf(p.State), Title: v.Copy.Title, Text: v.Copy.Text, Slug: p.Slug.String(),
		Date: apigen.NilDateTime{Null: true}, Published: apigen.NilDateTime{Null: true}, Saved: v.Copy.Saved.UTC(),
		Lang: v.Copy.Lang, Dir: apigen.Dir(v.Copy.Dir.String()), Font: apigen.Font(v.Copy.Font.String()),
		Changed: v.Changed, URL: apigen.NilURI{Null: true},
	}
	if at, ok := p.Date.Time(); ok {
		out.Date = apigen.NewNilDateTime(at.UTC())
	}
	if first, ok := p.FirstPublic.Time(); ok {
		out.Published = apigen.NewNilDateTime(first.UTC())
	}
	if n, ok := p.Menu.Number(); ok {
		out.Menu = n
	}
	if p.Version > post.Version(1<<31-1) {
		return nil, errNotOurs
	}
	out.Version = int(p.Version)
	if _, live := p.State.(post.Published); live {
		u, err := s.address(address.Post{Blog: v.BlogName, Slug: p.Slug})
		if err != nil {
			return nil, err
		}
		out.URL = apigen.NewNilURI(u)
	}
	return out, nil
}

// blogOf returns v as the document has a blog.
func (s *service) blogOf(v app.BlogView) (apigen.Blog, error) {
	b := v.Blog
	u, err := s.address(address.BlogHome{Blog: b.Name})
	if err != nil {
		return apigen.Blog{}, err
	}
	return apigen.Blog{
		ID: apigen.ID(b.PublicID.String()), Name: b.Name.String(), Title: b.Settings.Title.String(),
		Description: b.Settings.Description.String(), Visibility: apigen.BlogVisibility(b.Settings.Visibility.String()),
		URL: u, Standing: apigen.BlogStanding(v.Standing.String()),
	}, nil
}

// address returns the site's full URL of a.
func (s *service) address(a address.Address) (url.URL, error) {
	u, err := url.Parse(s.d.Base.String() + address.Path(s.d.Mode, a))
	if err != nil {
		return url.URL{}, fmt.Errorf("a public address is not a URL: %w", err)
	}
	return *u, nil
}

// tokenOf returns i as the document has a token.
func tokenOf(i app.TokenInfo) *apigen.TokenInfo {
	out := &apigen.TokenInfo{
		Name: i.Name.String(), AllBlogs: i.AllBlogs, Made: i.Made.UTC(), Expires: i.Ends.UTC(),
		Scopes: []apigen.Scope{}, Blogs: []apigen.ID{},
	}
	for _, sc := range i.Scopes.List() {
		out.Scopes = append(out.Scopes, scopeOf(sc))
	}
	for _, b := range i.Blogs {
		out.Blogs = append(out.Blogs, apigen.ID(b.PublicID.String()))
	}
	return out
}

// scopeOf returns sc as the document spells it.
func scopeOf(sc apitoken.Scope) apigen.Scope {
	return apigen.Scope(sc.String())
}
