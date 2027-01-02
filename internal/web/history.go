// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// A post's history, the comparison of one of its versions with the
// current text, and where the form that restores that version posts.
const (
	historyPattern = "/posts/{post}/history"
	comparePattern = "/posts/{post}/history/{rev}"
	restorePattern = "/posts/{post}/history/{rev}/restore"
	// revValue is the path value that names a version by its number.
	revValue = "rev"
)

// historyHref returns the address of the history of the post id, and
// compareHref and restoreHref those of its version rev's comparison and
// restore.
func historyHref(id account.PublicID) string { return "/posts/" + id.String() + "/history" }

func compareHref(id account.PublicID, rev app.RevisionNumber) string {
	return historyHref(id) + "/" + strconv.FormatInt(int64(rev), 10)
}

func restoreHref(id account.PublicID, rev app.RevisionNumber) string {
	return compareHref(id, rev) + "/restore"
}

// revisionOf returns the version the path of r names by its number, or
// false once it has answered with the 404 page, for a path that names
// none: anything but a number from 1 up, written as a number is, with no
// sign and no leading zero. The page is the one a version the post does
// not have gets, and a post of another account.
func (s *Site) revisionOf(w http.ResponseWriter, r *http.Request) (app.RevisionNumber, bool) {
	v := r.PathValue(revValue)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != v {
		s.notFound(w, r)
		return 0, false
	}
	return app.RevisionNumber(n), true
}

// historyItem is a version as the history lists it: its label, which
// names its role and when it was kept, the id the label has, and the
// address of its comparison.
type historyItem struct {
	label, id, compare string
}

// historyView is what a post's history shows: its heading, how many
// saved versions are kept, its versions, the newest first, and the
// address of the post's pad.
type historyView struct {
	heading, kept string
	items         []historyItem
	pad           string
}

// revisionLabel returns how the history names the version r: by its
// role, and when it was kept.
func revisionLabel(l msg.Lang, r app.RevisionItem) string {
	date := msg.DateTime(l, r.Saved)
	switch r.Role {
	case post.RolePublic:
		return msg.RevisionPublished(l, date)
	case post.RoleScheduled:
		return msg.RevisionScheduled(l, date)
	case post.RoleSaved:
	}
	return msg.RevisionSaved(l, date)
}

// historyPage serves the history of the post the path names, the
// account's own: its versions, each with a link to its comparison with
// the current text.
func (s *Site) historyPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	h, err := s.posts.History(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	title := h.Title
	if title == "" {
		title = msg.Untitled(l)
	}
	v := historyView{
		heading: msg.HistoryTitle(l, title), kept: msg.HistoryKept(l, post.RevisionsKept), pad: padPath(id),
		items: make([]historyItem, 0, len(h.Revisions)),
	}
	for _, rev := range h.Revisions {
		v.items = append(v.items, historyItem{
			label: revisionLabel(l, rev), id: "version-" + strconv.FormatInt(int64(rev.Number), 10),
			compare: compareHref(id, rev.Number),
		})
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.heading, historyContent(l, v))
}

// compareView is what a version's comparison shows: its heading; the
// language and direction of the post's text, dir "auto" leaving it to the
// browser; the comparison, and whether it found no change, or only one of
// spacing; where the form that restores the version posts, on the post's
// version; and the address of the post's history.
type compareView struct {
	heading    string
	lang, dir  string
	comparison app.Comparison
	same       bool
	spacing    bool
	restore    string
	version    string
	history    string
}

// comparePage serves the comparison of the version the path names of the
// post it names, the account's own, with the post's current text, and
// the form that restores it.
func (s *Site) comparePage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	rev, ok := s.revisionOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	c, err := s.posts.Compare(r.Context(), sess, id, rev)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := compareView{
		heading: msg.CompareTitle(l, msg.DateTime(l, c.Revision.Saved)), lang: c.Lang.String(), dir: c.Dir.String(),
		comparison: c.Comparison, same: c.Comparison.Same(), spacing: c.Comparison.SpacingOnly(),
		restore: restoreHref(id, rev),
		version: strconv.FormatUint(uint64(c.Version), 10), history: historyHref(id),
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.heading, compareContent(l, v))
}

// restoreRevision answers the form that restores a version: the
// version's copy goes to app.Posts.Restore, on the version the form was
// based on. Restored, the browser goes to the pad, which holds it; based
// on a version that is no longer the post's, it gets the page of two
// versions, 409, with the version's copy, as the restore read it, as the
// writer's own, which Keep mine saves.
func (s *Site) restoreRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	rev, ok := s.revisionOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, versionField)
	if !ok {
		return
	}
	base, err := strconv.ParseUint(form.Get(string(versionField)), 10, 64)
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: versionField, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	res, kept, err := s.posts.Restore(r.Context(), sess, id, rev, post.Version(base))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	switch res := res.(type) {
	case *app.Saved:
		redirectTo(w, padPath(id))
	case *app.Stale:
		s.showConflict(w, r, id, padForm{act: actSave, values: restoredValues(res.Theirs, kept)}, res.Theirs)
	default:
		s.serverError(w, r, fmt.Errorf("a restore of a post came to %T, which web does not know, which is a bug in Pisati",
			res))
	}
}

// restoredValues returns the pad's fields as a restore of the copy c
// would leave them over theirs, the working copy: c's title, text, font,
// language and direction, and theirs's settings, which a restore leaves.
func restoredValues(theirs app.WorkingCopy, c post.Copy) padValues {
	v := padValuesOf(theirs)
	v.title, v.text, v.font, v.lang, v.dir = c.Title.String(), c.Text.String(), c.Font.String(), c.Lang.String(),
		c.Dir.String()
	return v
}
