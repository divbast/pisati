// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// sharePagePath is the address of the share page of the post id.
func sharePagePath(id account.PublicID) string { return "/posts/" + id.String() + "/share" }

func TestDeletePostPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Old notes", Text: "x", Lang: "en"}, app.HowSave)
	p.share(uma, id)
	target := "/posts/" + id.String() + "/delete"

	w, doc := p.page(target, http.StatusOK, uma.cookie)
	wantCache(t, w, noStore, "the post's delete page")
	if h := heading(t, doc); h != msg.DeletePostTitle(l, "Old notes") {
		t.Errorf("the delete page is headed %q", h)
	}
	if !strings.Contains(text(doc), msg.DeletePostIntro(l)) {
		t.Errorf("the delete page does not say %q", msg.DeletePostIntro(l))
	}
	form := one(t, byAttr(doc, "form", "action", target), "the delete form")
	if got := text(one(t, all(form, "button"), "the delete button")); got != msg.DeletePostButton(l) {
		t.Errorf("the delete button reads %q", got)
	}

	sent := formValues(t, form)
	if sent.Get("blog") != uma.blog.PublicID.String() {
		t.Errorf("the delete form sends the blog %q, want the post's, %s", sent.Get("blog"), uma.blog.PublicID)
	}
	w = p.post(target, sent, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("deleting the post = %d, want 200 with the blog's posts", w.Code)
	}
	// The form sent again, as a second click sends it, answers as the
	// first did; a form that names no blog of the account's still 404s.
	again := p.post(target, sent, uma.cookie)
	if again.Code != http.StatusOK || text(one(t, byAttr(parse(t, again), "p", "role", "status"), "the status")) !=
		msg.PostDeleted(l) {
		t.Errorf("the deletion sent again = %d, want 200 with the blog's posts, saying it is deleted", again.Code)
	}
	if w := p.post(target, url.Values{}, uma.cookie); w.Code != http.StatusNotFound {
		t.Errorf("a deletion of a post gone, naming no blog = %d, want 404", w.Code)
	}
	wantWriterPage(t, w, plainPage, "the blog's posts a deletion answers with")
	doc = parse(t, w)
	if h := heading(t, doc); h != uma.blog.Settings.Title.String() {
		t.Errorf("the deletion answers with the page headed %q, want the blog's posts", h)
	}
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "the status")); got != msg.PostDeleted(l) {
		t.Errorf("the deletion says %q, want %q", got, msg.PostDeleted(l))
	}
	if _, err := p.posts.Get(t.Context(), p.session(uma.cookie), id); err == nil {
		t.Error("the post is still there")
	}
	if n := p.revisionCount(id); n != 0 {
		t.Errorf("%d revisions of the deleted post are left", n)
	}
	p.page(padPath(id), http.StatusNotFound, uma.cookie)
}

func TestSharePage(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("A draft to show."), app.HowSave)
	target := sharePagePath(id)

	w, doc := p.page(target, http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "the share page")
	page := text(doc)
	if h := heading(t, doc); h != msg.ShareTitle(l) {
		t.Errorf("the share page is headed %q", h)
	}
	for _, want := range []string{msg.ShareIntro(l, 7), msg.ShareNone(l)} {
		if !strings.Contains(page, want) {
			t.Errorf("the share page does not say %q", want)
		}
	}
	maker := one(t, byAttr(doc, "form", "action", target), "the form that makes a link")
	if got := text(one(t, all(maker, "button"), "its button")); got != msg.MakeShareButton(l) {
		t.Errorf("the make button reads %q", got)
	}

	w = p.post(target, url.Values{}, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("making a link = %d, want 200 with the link", w.Code)
	}
	wantCache(t, w, noStore, "the answer that shows the link")
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the answer that shows the link has Referrer-Policy %q, want no-referrer", got)
	}
	doc = parse(t, w)
	shown := one(t, byAttr(doc, "input", "id", "share-link"), "the link's field")
	link, _ := attr(shown, "value")
	if !strings.HasPrefix(link, origin+"/share/") {
		t.Fatalf("the link shown is %q, want one under %s/share/", link, origin)
	}
	if got := text(one(t, byAttr(doc, "label", "for", "share-link"), "the link's label")); got != msg.InviteLinkShownOnce(l) {
		t.Errorf("the link is labelled %q", got)
	}
	expires := blogsAt.Add(post.ShareLifetime)
	if !strings.Contains(text(doc), msg.ShareActive(l, msg.DateTime(l, expires))) {
		t.Errorf("the answer does not say %q", msg.ShareActive(l, msg.DateTime(l, expires)))
	}
	token := strings.TrimPrefix(link, origin+"/share/")
	if w := p.do(request{target: "/share/" + token}); w.Code != http.StatusOK {
		t.Errorf("the link shown answers %d, want the draft", w.Code)
	}
	if strings.Contains(p.logs.String(), token) {
		t.Error("the link's token is in the log")
	}

	// Seen again, the page never shows the link, only that one works.
	w, doc = p.page(target, http.StatusOK, uma.cookie)
	if strings.Contains(w.Body.String(), token) {
		t.Error("the share page shows the link again")
	}
	page = text(doc)
	for _, want := range []string{msg.ShareActive(l, msg.DateTime(l, expires)), msg.ShareReplaces(l)} {
		if !strings.Contains(page, want) {
			t.Errorf("the share page with a link does not say %q", want)
		}
	}
	withdraw := target + "/withdraw"
	form := one(t, byAttr(doc, "form", "action", withdraw), "the form that withdraws the link")
	if got := text(one(t, all(form, "button"), "its button")); got != msg.WithdrawButton(l) {
		t.Errorf("the withdraw button reads %q", got)
	}
	wantRedirect(t, p.post(withdraw, url.Values{}, uma.cookie), target, "withdrawing the link")
	if w := p.do(request{target: "/share/" + token}); w.Code != http.StatusNotFound {
		t.Errorf("the withdrawn link answers %d, want 404", w.Code)
	}
	if _, doc = p.page(target, http.StatusOK, uma.cookie); !strings.Contains(text(doc), msg.ShareNone(l)) {
		t.Errorf("after the withdrawal the page does not say %q", msg.ShareNone(l))
	}

	// A post that is not a draft has no link to make.
	published := p.newPost(uma, edit("Out."), app.HowPublish)
	_, doc = p.page(sharePagePath(published), http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), msg.ShareOnlyDrafts(l)) ||
		len(byAttr(doc, "form", "action", sharePagePath(published))) != 0 {
		t.Errorf("a published post's share page offers a link, or does not say %q", msg.ShareOnlyDrafts(l))
	}
	w = p.post(sharePagePath(published), url.Values{}, uma.cookie)
	if w.Code != http.StatusConflict || !strings.Contains(text(parse(t, w)), msg.ShareOnlyDrafts(l)) {
		t.Errorf("making a published post's link = %d, want 409 saying %q", w.Code, msg.ShareOnlyDrafts(l))
	}
}
