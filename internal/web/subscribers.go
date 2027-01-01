// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The addresses of a blog's subscribers page, of each subscriber's
// Remove form, and of the export of them all.
const (
	subscribersPattern      = "/blogs/{blog}/subscribers"
	subscriberRemovePattern = "/blogs/{blog}/subscribers/{" + subscriberValue + "}/remove"
	subscribersExportPath   = "/blogs/{blog}/subscribers/export"
	// subscriberValue is the subscriber's public ID in its pattern.
	subscriberValue = "subscriber"
	// subscribersBeforeField is the query string's field, and the Remove
	// forms' hidden one, that names the subscriber a page starts before.
	subscribersBeforeField = "before"
)

// subscribersHref returns the address of the subscribers page of the blog
// id that starts before the subscriber before; the first page for the
// zero PublicID.
func subscribersHref(id, before account.PublicID) string {
	href := blogHref(id, "/subscribers")
	if before != (account.PublicID{}) {
		return href + "?" + subscribersBeforeField + "=" + before.String()
	}
	return href
}

// subscriberRow is a subscriber as the subscribers page shows it: its
// address, or a member's username; when it was confirmed, as the page
// says it and as a machine reads it; the label of its Remove button; and
// where the button posts.
type subscriberRow struct {
	name, since, datetime, label, remove string
}

// subscribersView is what the subscribers page shows: its title; what
// the owner just did, "" for nothing; how many confirmed subscribers the
// blog has; its page of them; the links to the newer and older pages and
// to the export, "" for none; and the page the forms send back to, its
// subscriber's public ID, "" for the first.
type subscribersView struct {
	title, notice, count string
	rows                 []subscriberRow
	newer, older, export string
	before               string
}

// subscribersPage serves a blog's subscribers page, for its owner alone:
// the page the query's before names, the first for none or for one that
// is no public ID.
func (s *Site) subscribersPage(w http.ResponseWriter, r *http.Request) {
	before, _ := account.ParsePublicID(r.URL.Query().Get(subscribersBeforeField))
	s.showSubscribers(w, r, before, "")
}

// showSubscribers answers 200 with the subscribers page of the blog the
// path names that starts before the subscriber before, saying notice
// first when it is not "": the site's 404 page for a blog of another
// account, for none, and for a site that sends no mail.
func (s *Site) showSubscribers(w http.ResponseWriter, r *http.Request, before account.PublicID, notice string) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	page, err := s.subscribers.List(r.Context(), sess, id, before)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := subscribersView{
		title: msg.SubscribersTitle(l, page.Title), notice: notice, count: msg.SubscribersCount(l, page.Count),
		export: blogHref(id, "/subscribers/export"), before: before.String(),
	}
	for _, sub := range page.Subscribers {
		name := sub.Address
		if name == "" {
			name = sub.Member
		}
		v.rows = append(v.rows, subscriberRow{
			name: name, since: msg.DateTime(l, sub.Since), datetime: sub.Since.UTC().Format(time.RFC3339),
			label: msg.SubscriberRemoveLabel(l, name), remove: blogHref(id, "/subscribers/"+sub.ID.String()+"/remove"),
		})
	}
	if page.Older != (account.PublicID{}) {
		v.older = subscribersHref(id, page.Older)
	}
	if page.HasNewer {
		v.newer = subscribersHref(id, page.Newer)
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.title, subscribersContent(l, page.Count, v))
}

// removeSubscriber answers a subscriber's Remove form: the subscriber goes,
// as app.Subscribers.Remove says, and the page the form was posted from
// is shown again, saying so. A subscriber ID that is none, as one the
// blog does not have, is the same answer: the blog has no such subscriber.
func (s *Site) removeSubscriber(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, subscribersBeforeField)
	if !ok {
		return
	}
	sub, ok := account.ParsePublicID(r.PathValue(subscriberValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.subscribers.Remove(r.Context(), sess, id, sub); err != nil {
		s.WriteError(w, r, err)
		return
	}
	before, _ := account.ParsePublicID(form.Get(subscribersBeforeField))
	s.showSubscribers(w, r, before, msg.SubscriberRemoved(msg.English))
}

// exportSubscribers serves every confirmed subscriber of the blog the path
// names as a CSV file to download, named for the blog, for its owner
// alone: the site's 404 page for a blog of another account, for none, and
// for a site that sends no mail. The file is built whole before it is
// sent, at most 50,000 rows, so that a failure halfway is the error page
// and never half a file.
func (s *Site) exportSubscribers(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	var file bytes.Buffer
	name, err := s.subscribers.Export(r.Context(), sess, id, &file)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// A blog's name is lower-case letters, digits and hyphens, so it needs
	// no quoting inside the file name.
	w.Header().Set("Content-Disposition", `attachment; filename="subscribers-`+name.String()+`.csv"`)
	w.WriteHeader(http.StatusOK)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	file.WriteTo(w)
}
