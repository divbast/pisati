// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// Texts writes, in Lang, the messages app's dispatcher sends: it is the
// app.MailText Pisati gives it, as app sits below this package and cannot
// import it. The zero Texts writes in the zero Lang, English.
type Texts struct {
	Lang msg.Lang
}

// Account returns the account message of kind k from v, as Account
// writes it, naming v's browser and system, and what an admin reset, in
// t's Lang.
func (t Texts) Account(k mail.Kind, v app.AccountMail) (app.MailParts, error) {
	values := AccountValues{
		Site: v.Site, Base: v.Base, Username: v.Username, Link: v.Link, At: v.At, CodesLeft: v.CodesLeft,
		Blog: v.Blog, Standing: v.Standing, Reason: v.Reason, Signups: v.Signups, Reports: v.Reports,
		Token: v.Token,
	}
	if v.Agent != (auth.Agent{}) {
		values.Browser, values.System = msg.BrowserName(t.Lang, v.Agent.Browser), msg.SystemName(t.Lang, v.Agent.System)
	}
	if k == mail.KindAdminReset {
		values.What = msg.MailAdminResetWhat(t.Lang, v.Reset)
	}
	p, err := Account(t.Lang, k, values)
	return app.MailParts(p), err
}

// Blog returns the blog confirmation of kind k, in format f, from v, as
// Blog writes it, in t's Lang.
func (t Texts) Blog(k mail.Kind, f mail.Format, v app.BlogMail) (app.MailParts, error) {
	p, err := Blog(t.Lang, k, f, BlogValues{Blog: v.Blog, Owner: v.Owner, Link: v.Link, Palette: v.Palette})
	return app.MailParts(p), err
}

// Newsletter returns the newsletter of a post, in the blog's format f,
// from v, as Newsletter writes it in t's Lang, with the placeholder
// Placeholder makes from v's Unique.
func (t Texts) Newsletter(f mail.Format, v app.NewsletterMail) (app.Snapshot, error) {
	s, err := Newsletter(t.Lang, f, NewsletterValues{
		Title: v.Title, Blog: v.Blog, BlogURL: v.BlogURL, PostURL: v.PostURL, Body: v.Body, Excerpt: v.Excerpt,
		Postal: v.Postal, Palette: v.Palette, Lang: v.Lang, Dir: v.Dir, Placeholder: Placeholder(v.Unique),
	})
	return app.Snapshot(s), err
}

// Admin returns the message the site's admins send to its accounts, from
// the site's name, the admin's subject and text, as Admin writes it in
// t's Lang.
func (t Texts) Admin(site, subject, text string) (app.MailParts, error) {
	p, err := Admin(t.Lang, site, subject, text)
	return app.MailParts(p), err
}
