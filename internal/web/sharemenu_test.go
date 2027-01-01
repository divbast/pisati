// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// TestShareOfAClosedBlogLeavesOutTheMenu: the share page of a post in a
// private or password blog leaves out the blog's menu, which names pages
// its readers alone may see, and keeps its description and signature; the
// writer's preview, and the share page of an unlisted blog's post, show
// the menu.
func TestShareOfAClosedBlogLeavesOutTheMenu(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, tc := range []struct {
		name, visibility, password string
		menu                       bool
	}{
		{"an unlisted blog", "unlisted", "", true},
		{"a private blog", "private", "", false},
		{"a password blog", "password", "a long enough blog password", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bw := p.writer("w"+tc.visibility, account.RoleUser)
			if err := p.blogs.SaveSettings(t.Context(), p.session(bw.cookie), bw.blog.PublicID, app.SettingsForm{
				Title: "A blog", Description: "About *it*.", Visibility: tc.visibility, Password: tc.password,
				Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC",
				Signature: "Signed.", Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
			}); err != nil {
				t.Fatalf("SaveSettings: %v", err)
			}
			page := edit("A page.")
			page.Kind, page.Menu = post.KindPage, "1"
			pid := p.newPost(bw, page, app.HowSave)
			if _, err := p.posts.Save(t.Context(), p.session(bw.cookie), pid, 1, page, app.HowPublish); err != nil {
				t.Fatalf("publish the page: %v", err)
			}
			id := p.newPost(bw, edit("A post."), app.HowSave)
			shown := func(target string, cookies ...*http.Cookie) (bool, bool, bool) {
				_, doc := p.page(target, http.StatusOK, cookies...)
				return len(byAttr(doc, "nav", "class", "blog-menu")) == 1,
					len(byAttr(doc, "p", "class", "blog-description")) == 1,
					len(byAttr(doc, "div", "class", "post-signature")) == 1
			}
			if menu, _, _ := shown(previewPath(id), bw.cookie); !menu {
				t.Error("the writer's preview shows no menu")
			}
			menu, desc, sig := shown(p.share(bw, id))
			if menu != tc.menu || !desc || !sig {
				t.Errorf("the share page shows the menu %v, the description %v, the signature %v; want %v, true, true",
					menu, desc, sig, tc.menu)
			}
		})
	}
}
