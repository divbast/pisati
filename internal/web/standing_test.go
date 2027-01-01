// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// setStanding gives bw's blog the standing to, by the operator,
// with the reason why.
func (p *pisati) setStanding(bw blogWriter, to blog.Standing, why string) {
	p.t.Helper()
	r, err := admin.NewReason(why)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.moderation.SetStanding(p.t.Context(), app.ByOperator{}, bw.blog.Name, to, r); err != nil {
		p.t.Fatalf("SetStanding(%s): %v", bw.blog.Name, err)
	}
}

// TestBlogsPageStandingNote: a writer's blogs page tells them what an
// admin did to a blog: hidden or suspended, with the reason when there is
// one; made normal again, for 30 days, with no reason; and nothing for a
// blog no admin acted on or one made normal long ago. A new blog is
// refused with its line while one of the writer's blogs is suspended.
func TestBlogsPageStandingNote(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	p.allowBlogs("3")
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page("/blogs", http.StatusOK, uma.cookie)
	if strings.Contains(text(doc), "An admin of the site") {
		t.Errorf("a blog no admin acted on has a note:\n%s", text(doc))
	}

	p.setStanding(uma, blog.StandingHidden, "Spam links")
	_, doc = p.page("/blogs", http.StatusOK, uma.cookie)
	for _, want := range []string{msg.BlogHiddenNote(l), msg.StandingReason(l, "Spam links")} {
		if !strings.Contains(text(doc), want) {
			t.Errorf("a hidden blog's page does not say %q:\n%s", want, text(doc))
		}
	}

	p.setStanding(uma, blog.StandingSuspended, "")
	_, doc = p.page("/blogs", http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), msg.BlogSuspendedNote(l)) || strings.Contains(text(doc), "Reason:") {
		t.Errorf("a suspended blog with no reason is not said so, plainly:\n%s", text(doc))
	}
	w := p.post("/blogs", url.Values{"blog-name": {"second"}}, uma.cookie)
	if !strings.Contains(text(parse(t, w)), msg.NewBlogRefused(l)) {
		t.Errorf("a new blog while one is suspended = %d, want the page saying %q", w.Code, msg.NewBlogRefused(l))
	}

	p.setStanding(uma, blog.StandingSuspended, "Spam again")
	p.setStanding(uma, blog.StandingNormal, "Sorted out")
	lifted := msg.BlogLiftedNote(l, clock.now())
	_, doc = p.page("/blogs", http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), lifted) || strings.Contains(text(doc), "Sorted out") {
		t.Errorf("a lifted blog's page does not say %q, with no reason:\n%s", lifted, text(doc))
	}
	clock.set(clock.now().Add(admin.LiftShown - time.Hour))
	uma.cookie = p.signIn(uma.acct, auth.MethodPasskey, firefoxOnMac)
	if _, doc = p.page("/blogs", http.StatusOK, uma.cookie); !strings.Contains(text(doc), lifted) {
		t.Errorf("within 30 days the lift is not said:\n%s", text(doc))
	}
	clock.set(clock.now().Add(2 * time.Hour))
	uma.cookie = p.signIn(uma.acct, auth.MethodPasskey, firefoxOnMac)
	if _, doc = p.page("/blogs", http.StatusOK, uma.cookie); strings.Contains(text(doc), lifted) {
		t.Errorf("after 30 days the lift is still said:\n%s", text(doc))
	}
}

// TestSuspendedEditorHasNoSave: the editor of a suspended blog, new post
// and old, and its settings say that it can't be changed and have no
// button that saves; a save sent by hand, an autosave included, is refused
// with the same line and changes nothing; a normal blog's pages are as
// before.
func TestSuspendedEditorHasNoSave(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{mail: true})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "First words.", Lang: "en"}, app.HowSave)
	write, edit, settings := blogPath(uma.blog.PublicID, "/write"), postPath(id)+"/edit", blogPath(uma.blog.PublicID, "/settings")

	_, doc := p.page(edit, http.StatusOK, uma.cookie)
	if len(all(doc, "button")) < 4 {
		t.Fatalf("a normal blog's pad has %d buttons, want its save, preview and publish ones", len(all(doc, "button")))
	}
	p.setStanding(uma, blog.StandingSuspended, "")
	for _, target := range []string{write, edit, settings, blogPath(uma.blog.PublicID, "/newsletter")} {
		_, doc = p.page(target, http.StatusOK, uma.cookie)
		if !strings.Contains(text(doc), msg.EditingRefused(l)) {
			t.Errorf("%s does not say %q", target, msg.EditingRefused(l))
		}
		for _, f := range byAttr(doc, "main", "id", "main") {
			for _, b := range all(f, "button") {
				if typ, _ := attr(b, "type"); typ == "submit" {
					t.Errorf("%s has the submit button %q", target, text(b))
				}
			}
		}
	}

	form := saveForm()
	form.Set("text", "Changed.")
	for what, tc := range map[string]struct {
		target string
		form   url.Values
		status int
	}{
		"a save":       {postPath(id), form, http.StatusConflict},
		"an autosave":  {autosavePath(id), autosaveForm(saveForm()), http.StatusConflict},
		"the settings": {settings, url.Values{"blog-title": {"New"}}, http.StatusConflict},
	} {
		w := p.post(tc.target, tc.form, uma.cookie)
		said := strings.ReplaceAll(w.Body.String(), `\u0027`, "'")
		if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			said = text(parse(t, w))
		}
		if w.Code != tc.status || !strings.Contains(said, msg.EditingRefused(l)) {
			t.Errorf("%s of a suspended blog = %d, want %d saying %q", what, w.Code, tc.status, msg.EditingRefused(l))
		}
	}
	if got := p.view(uma, id).Copy.Text; got != "First words." {
		t.Errorf("a refused save changed the text to %q", got)
	}
}

// TestVisibilityLabels: the settings page's unlisted and password choices
// say that the site's admins can read the blog too.
func TestVisibilityLabels(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page(blogPath(uma.blog.PublicID, "/settings"), http.StatusOK, uma.cookie)
	for id, want := range map[string]string{
		"visibility-unlisted": msg.VisibilityUnlisted(l),
		"visibility-password": msg.VisibilityPassword(l),
	} {
		if got := text(one(t, labelsFor(doc, id), "the label of "+id)); got != want {
			t.Errorf("%s is labelled %q, want %q", id, got, want)
		}
	}
	// The approved fragment, in the case it has inside the sentence.
	const admins = ", and the site's admins, can read it."
	for _, id := range []string{"visibility-unlisted", "visibility-password"} {
		if got := text(one(t, labelsFor(doc, id), "the label of "+id)); !strings.Contains(got, admins) {
			t.Errorf("%s is labelled %q, which lacks %q", id, got, admins)
		}
	}
}

// TestDigestSwitch: the email page of an owner and an admin has the switch
// of the daily email, on at first; an unchecked box turns it off, a
// checked one on, and the page says it is saved; a writer's page has no
// switch, and a switch sent by hand is not found.
func TestDigestSwitch(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{mail: true})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	uma := p.writer("uma", account.RoleUser)

	_, doc := p.page("/account/email", http.StatusOK, olive)
	box := one(t, byAttr(doc, "input", "name", "digest"), "the digest switch")
	if _, on := attr(box, "checked"); !on {
		t.Error("the switch is off at first, want on")
	}
	if !strings.Contains(text(doc), msg.EmailDigestSwitch(l)) {
		t.Errorf("the page does not say %q", msg.EmailDigestSwitch(l))
	}
	wantRedirect(t, p.post("/account/email/digest", url.Values{}, olive), "/account/email?digest", "turning it off")
	_, doc = p.page("/account/email?digest", http.StatusOK, olive)
	if _, on := attr(one(t, byAttr(doc, "input", "name", "digest"), "the digest switch"), "checked"); on {
		t.Error("the switch is on after it was turned off")
	}
	if !strings.Contains(text(doc), msg.EmailDigestSaved(l)) {
		t.Errorf("the page does not say %q", msg.EmailDigestSaved(l))
	}
	wantRedirect(t, p.post("/account/email/digest", url.Values{"digest": {"on"}}, olive), "/account/email?digest", "turning it on")
	_, doc = p.page("/account/email", http.StatusOK, olive)
	if _, on := attr(one(t, byAttr(doc, "input", "name", "digest"), "the digest switch"), "checked"); !on {
		t.Error("the switch is off after it was turned on")
	}

	_, doc = p.page("/account/email", http.StatusOK, uma.cookie)
	if len(byAttr(doc, "input", "name", "digest")) != 0 {
		t.Error("a writer's email page has the digest switch")
	}
	if w := p.post("/account/email/digest", url.Values{"digest": {"on"}}, uma.cookie); w.Code != http.StatusNotFound {
		t.Errorf("a writer's switch = %d, want 404", w.Code)
	}
}
