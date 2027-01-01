// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
)

// TestReaderDrawsAreBounded: a draw a reader's request starts, of a stale
// render or of a blog's stale texts, goes on after the request's own
// limit but is cancelled once RerenderTryLimit has passed, as a rerender
// job's try is, rather than run for as long as it takes.
func TestReaderDrawsAreBounded(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.settle(t, bw, func(f *app.SettingsForm) { f.Description = "A *short* line" })
	_, slug := w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	// hold waits for the draw's context to end, or for longer than the
	// bound, and records which came first.
	hold := func(ctx context.Context, bounded *atomic.Bool) {
		select {
		case <-ctx.Done():
			bounded.Store(true)
		case <-time.After(app.RerenderTryLimit + time.Minute):
		}
	}
	var render atomic.Bool
	w.hold = func(ctx context.Context) { hold(ctx, &render) }
	synctest.Test(t, func(t *testing.T) {
		if _, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug); !errors.Is(err, app.ErrRenderBusy) {
			t.Errorf("the drawer answered %v, want ErrRenderBusy", err)
		}
		time.Sleep(app.RerenderTryLimit + 2*time.Minute)
		synctest.Wait()
	})
	if !render.Load() {
		t.Errorf("a render's draw ran past RerenderTryLimit")
	}
	w.hold = nil
	exec(t, w.s, `UPDATE blogs SET render_stamp = 'stale', description_html = 'stale'`)
	// A Reading's draws run in one group, which may not span two bubbles.
	r := w.newReading(t, readingStart)
	var texts atomic.Bool
	app.SetOnBlogDraw(r, func(ctx context.Context) { hold(ctx, &texts) })
	synctest.Test(t, func(t *testing.T) {
		if _, err := r.Home(t.Context(), stranger(), bw.blog.Name, address.PageNumber{}); !errors.Is(err,
			app.ErrRenderBusy) {
			t.Errorf("the drawer answered %v, want ErrRenderBusy", err)
		}
		time.Sleep(app.RerenderTryLimit + 2*time.Minute)
		synctest.Wait()
	})
	if !texts.Load() {
		t.Errorf("a blog's texts' draw ran past RerenderTryLimit")
	}
}
