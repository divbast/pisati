// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// postJobsFor returns the rerender jobs w's posts queued for the post
// whose internal ID is id.
func (w *postWorld) postJobsFor(id int64) []app.RerenderArgs {
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	var out []app.RerenderArgs
	for _, a := range w.postJobs.args {
		if r, ok := a.(app.RerenderArgs); ok && r.Scope == app.RerenderPost && r.ID == id {
			out = append(out, r)
		}
	}
	return out
}

// noCallTimeEngineOptions are engine options whose time for one span has
// passed as soon as it starts: a span fails with maths.ErrTimeout, as a
// span does on a machine too loaded to draw it within the time a span is
// given. The interrupt lands from a timer of its own, so only a span that
// takes the engine some time, as longSpan does, is sure to meet it. They
// hold only outside a synctest bubble.
func noCallTimeEngineOptions() maths.Options {
	o := testEngineOptions()
	o.CallTimeout = time.Nanosecond
	return o
}

// longSpan is a text whose one span of maths, 1,501 terms long, takes
// the engine milliseconds to draw, however loaded the machine: long
// enough for an interrupt to land while it draws.
var longSpan = "Maths: $" + strings.Repeat("x+", 1500) + "x$"

// TestTransientMathsFailureQueuesARerender: a save whose maths the engine
// could not draw for a reason that passes (its time, or one span's, ran
// out) keeps the revision with the TeX shown, and queues the job that
// draws the post again; one whose maths failed for its TeX queues none.
func TestTransientMathsFailureQueuesARerender(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		options    func() maths.Options
		want       int
	}{
		{name: "the time ran out", text: "Maths: $x$", options: noTimeEngineOptions, want: 1},
		{name: "one span's time ran out", text: longSpan, options: noCallTimeEngineOptions, want: 1},
		{name: "TeX Temml refuses", text: `Maths: $\notamacro$`, options: testEngineOptions, want: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newPostWorld(t)
			w.renderer, _ = newRendererOf(t, w.s, testFingerprint(), c.options())
			w.posts = w.newPosts(t, w.postJobs)
			ann := w.writer(t, "ann", account.RoleUser)
			exec(t, w.s, `UPDATE blogs SET maths = 1 WHERE public_id = ?`, ann.blog.PublicID.String())
			id := w.create(t, ann, text(c.text), app.HowSave)
			revs := w.revisions(t, id)
			if len(revs) != 1 || !strings.Contains(revs[0].html, `class="math-failed"`) {
				t.Fatalf("revisions %+v, want one, its maths shown as TeX", revs)
			}
			if got := w.postJobsFor(w.row(t, id).id); len(got) != c.want {
				t.Errorf("%d rerender jobs for the post, want %d", len(got), c.want)
			}
		})
	}
}

// TestTransientMathsFailureRetriesTheRerender: a rerender try whose maths
// the engine could not draw for a reason that passes is tried again, as a
// try whose rows changed is; one whose maths failed for its TeX ends.
// It runs outside a synctest bubble, so that the engine's budget passes;
// it waits only for the first try.
func TestTransientMathsFailureRetriesTheRerender(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		transient  bool
	}{
		{"the time ran out", "Maths: $x$", true},
		{"TeX Temml refuses", `Maths: $\notamacro$`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, _ := newStore(t)
			lee := addWriter(t, s, "lee", account.RoleUser, render.MathsOn)
			post := addPost(t, s, lee)
			addRevisions(t, s, post, 1, c.text, 0, account.RoleUser)
			o := testEngineOptions()
			if c.transient {
				o = noTimeEngineOptions()
			}
			r, logs := newRendererOf(t, s, testFingerprint(), o)
			jc := newRerenderJobs(t, s, r)
			queue(t, s, jc, app.RerenderArgs{Scope: app.RerenderPost, ID: post})
			runJobs(t, jc, 2*time.Second)
			if tries := logRecords(t, logs, "posts were drawn again"); len(tries) != 1 {
				t.Fatalf("logged %d tries in 2 s, want the first alone", len(tries))
			}
			// Tried again later: the job waits, not completed.
			all := storedJobs[app.RerenderArgs](t, s, "rerender")
			if len(all) != 1 || (all[0].state == "completed") == c.transient {
				t.Errorf("jobs %+v, want the one, completed only when its maths failed for its TeX", all)
			}
		})
	}
}

// TestTransientMathsFailureInAWideScopeQueuesThePost: a try of any scope
// but a post's whose maths the engine could not draw for a reason that
// passes queues the job that draws that post again, as a save does, and
// ends, rather than drawing its whole batch again. It runs outside a
// synctest bubble, so that the engine's budget passes.
func TestTransientMathsFailureInAWideScopeQueuesThePost(t *testing.T) {
	t.Parallel()
	for _, scope := range []app.RerenderScope{app.RerenderStale, app.RerenderUser, app.RerenderBlog, app.RerenderEmbeds} {
		t.Run(string(scope), func(t *testing.T) {
			t.Parallel()
			s, _ := newStore(t)
			lee := addWriter(t, s, "lee", account.RoleUser, render.MathsOn)
			post := addPost(t, s, lee)
			addRevisions(t, s, post, 2, "Maths: $x$", 0, account.RoleUser)
			r, _ := newRendererOf(t, s, testFingerprint(), noTimeEngineOptions())
			jc := newRerenderJobs(t, s, r)
			args := app.RerenderArgs{Scope: scope}
			switch scope {
			case app.RerenderUser:
				args.ID = lee.user
			case app.RerenderBlog:
				args.ID = lee.blog
			case app.RerenderStale, app.RerenderEmbeds, app.RerenderPost:
			}
			queue(t, s, jc, args)
			runJobs(t, jc, 2*time.Second)
			var wide, posts []storedJob[app.RerenderArgs]
			for _, j := range storedJobs[app.RerenderArgs](t, s, "rerender") {
				switch {
				case j.args.Scope == scope:
					wide = append(wide, j)
				case j.args == app.RerenderArgs{Scope: app.RerenderPost, ID: post}:
					posts = append(posts, j)
				default:
					t.Errorf("the job %+v, want only the %s job and the post's", j, scope)
				}
			}
			if len(wide) != 1 || wide[0].state != "completed" {
				t.Errorf("%s jobs %+v, want the one, completed, not tried again", scope, wide)
			}
			if len(posts) != 1 {
				t.Errorf("the post's jobs %+v, want one", posts)
			}
		})
	}
}

// TestTransientMathsFailureInAPreviewIsNotKept: a preview whose maths the
// engine could not draw for a reason that passes is served, its TeX
// shown, and not kept, so the next preview draws it again.
func TestTransientMathsFailureInAPreviewIsNotKept(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.renderer, _ = newRendererOf(t, w.s, testFingerprint(), noTimeEngineOptions())
	w.posts = w.newPosts(t, w.postJobs)
	ann := w.writer(t, "ann", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET maths = 1 WHERE public_id = ?`, ann.blog.PublicID.String())
	id := w.create(t, ann, text("Maths: $x$"), app.HowSave)
	p := w.preview(t, ann, id)
	if !strings.Contains(p.Render.Body.String(), `class="math-failed"`) {
		t.Errorf("the preview shows %q, want its maths as TeX", p.Render.Body)
	}
	if n := w.count(t, `SELECT count(*) FROM working_renders`); n != 0 {
		t.Errorf("%d working renders kept, want none", n)
	}
}
