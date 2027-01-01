// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// TestMathsSwitchRewritesWriterDocuments: turning a blog's maths on or
// off queues the job that writes the writer's search document of each of
// its posts, drafts and pages too, as each document's text is read with
// the switch; a save that leaves the switch as it was queues none.
func TestMathsSwitchRewritesWriterDocuments(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	other := w.writer(t, "bob", account.RoleUser)
	draft := w.create(t, alice, text("$x$ draft"), app.HowSave)
	published := w.create(t, alice, titled("Sums", "$y$"), app.HowPublish)
	page := text("About $z$")
	page.Kind, page.Menu = post.KindPage, "1"
	about := w.create(t, alice, page, app.HowPublish)
	w.create(t, other, text("$w$"), app.HowSave)
	want := []post.ID{
		post.ID(w.row(t, draft).id), post.ID(w.row(t, published).id), post.ID(w.row(t, about).id),
	}
	queued := func() []post.ID {
		var out []post.ID
		for _, a := range indexJobs(w.jobs) {
			out = append(out, a.Post)
		}
		return out
	}
	f := validForm()
	for _, m := range []render.MathsSwitch{render.MathsOn, render.MathsOn, render.MathsOff} {
		before := len(queued())
		f.Maths = m
		if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f); err != nil {
			t.Fatalf("SaveSettings(maths %v): %v", m, err)
		}
		got := queued()[before:]
		slices.Sort(got)
		switch {
		case m == render.MathsOn && before == 0, m == render.MathsOff:
			if !slices.Equal(got, want) {
				t.Errorf("maths turned %v queued the documents of %v, want %v", m, got, want)
			}
		default:
			if len(got) != 0 {
				t.Errorf("a save that leaves maths %v queued the documents of %v, want none", m, got)
			}
		}
	}
}
