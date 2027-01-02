// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// What the panel's search looks in, as its form posts it in searchKindField.
const (
	kindAccounts = "accounts"
	kindBlogs    = "blogs"
	kindPosts    = "posts"
)

// searchKindField is the search form's field that says what to search.
const searchKindField app.Field = "kind"

// adminSearchView is what the panel's search page shows: the form, with
// the kind chosen and the text typed, which the box shows again; then what
// the search found, as outcome says, of the kind asked; for the accounts
// and the blogs, the most a search shows when it found that many, else 0;
// and, for the posts, the pages next to the one shown, by number, 0 for
// none.
type adminSearchView struct {
	kind                string
	kinds               []string
	typed               string
	outcome             searchOutcome
	accounts            []app.AccountRow
	blogs               []app.AdminBlogRow
	cut                 int
	posts               []searchResultView
	before, after, here int
}

// adminSearchPage serves the panel's search form. The form posts, so that
// what is searched for is never in an address; an address that holds a
// query is the form with no search made.
func (s *Site) adminSearchPage(w http.ResponseWriter, r *http.Request) {
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showSearch(w, r, http.StatusOK, adminSearchView{})
}

// showSearch answers with status and the search page v describes.
func (s *Site) showSearch(w http.ResponseWriter, r *http.Request, status int, v adminSearchView) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	v.kinds = []string{kindPosts}
	if s.mode == site.ModeMulti {
		v.kinds = []string{kindAccounts, kindBlogs, kindPosts}
	}
	if v.kind == "" {
		v.kind = v.kinds[0]
	}
	l := msg.English
	pg := s.page(r, msg.AdminSearchNav(l))
	s.renderAdminWith(w, r, status, pg, adminSearchPath, o, adminSearchContent(l, v))
}

// adminSearchResults answers the search form: it searches the kind it
// names for the text typed, and answers with the page and what was found,
// in the answer to the post, never at an address. A kind that is none, and
// a page that is none, are 400; text of no word shows the form alone; text
// too long, and a search that took too long, are said so on the page.
func (s *Site) adminSearchResults(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, searchKindField, app.Field(queryField), app.Field(pageField))
	if !ok {
		return
	}
	v := adminSearchView{kind: form.Get(string(searchKindField)), typed: form.Get(queryField)}
	if strings.TrimSpace(v.typed) == "" {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showSearch(w, r, http.StatusOK, adminSearchView{kind: v.kind})
		return
	}
	page, pageOK := address.ParsePageNumber(form.Get(pageField))
	if !pageOK && form.Has(pageField) {
		s.WriteError(w, r, &app.InvalidError{Field: app.Field(pageField), Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	var err error
	switch v.kind {
	case kindAccounts:
		v.accounts, err = s.adminSearch.Accounts(r.Context(), sess, v.typed)
		v.outcome, v.cut = foundOf(len(v.accounts)), cutAt(len(v.accounts), app.AccountsFound)
	case kindBlogs:
		v.blogs, err = s.adminSearch.Blogs(r.Context(), sess, v.typed)
		v.outcome, v.cut = foundOf(len(v.blogs)), cutAt(len(v.blogs), app.BlogsFound)
	case kindPosts:
		err = s.searchPosts(r, &v, page)
	default:
		s.WriteError(w, r, &app.InvalidError{Field: searchKindField, Reason: app.Malformed})
		return
	}
	status := http.StatusOK
	switch {
	case errors.Is(err, search.ErrQueryTooLong):
		v.outcome = searchTooLong
	case errors.Is(err, app.ErrSearchSlow):
		v.outcome, status = searchTooSlow, http.StatusServiceUnavailable
	case err != nil:
		s.adminFailed(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showSearch(w, r, status, v)
}

// foundOf returns searchFound for n results, and searchNone for none.
func foundOf(n int) searchOutcome {
	if n == 0 {
		return searchNone
	}
	return searchFound
}

// cutAt returns most when a search that returns at most most found n of
// them, so that there may be more it did not show, else 0.
func cutAt(n, most int) int {
	if n == most {
		return most
	}
	return 0
}

// searchPosts searches the published posts for the text v holds, the page
// page of the results, and sets v's results and its pages. Text of no word
// finds nothing, as the public search finds nothing.
func (s *Site) searchPosts(r *http.Request, v *adminSearchView, page address.PageNumber) error {
	q, err := search.ParseQuery(v.typed)
	if errors.Is(err, search.ErrQueryEmpty) {
		return nil
	}
	if err != nil {
		return err
	}
	sess, _ := SessionFrom(r.Context())
	res, err := s.adminSearch.Posts(r.Context(), sess, q, page)
	if err != nil {
		return err
	}
	v.outcome = foundOf(len(res.Hits))
	for _, h := range res.Hits {
		date, datetime := hitDate(h)
		v.posts = append(v.posts, searchResultView{
			title: shownTitle(h.Title), href: adminPostPath(h.Blog, h.Post), blogTitle: h.BlogTitle,
			date: date, datetime: datetime, snippet: h.Snippet, lang: h.Lang, dir: h.Dir.String(), titled: h.Title != "",
		})
	}
	v.here = res.Page.Number()
	if v.here > 1 {
		v.before = v.here - 1
	}
	if res.Older == app.HasMore {
		v.after = v.here + 1
	}
	return nil
}
