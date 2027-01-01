// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
)

// TestDrawFailureWithNoReaderLeftIsLogged: a draw of a stale render that
// fails after every reader waiting for it has had its answer is logged,
// naming the revision and keeping where it failed; one that fails while
// a reader still waits is that reader's error, and is not logged.
func TestDrawFailureWithNoReaderLeftIsLogged(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	w.hold = func(context.Context) { panic("the draw broke") }
	if _, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug); err == nil ||
		!strings.Contains(err.Error(), "the draw broke") {
		t.Errorf("a reader waiting on a draw that broke = %v, want its error", err)
	}
	if logs := w.rendererLogs.String(); strings.Contains(logs, "the draw broke") {
		t.Errorf("a failure a reader was given was logged as well: %s", logs)
	}
	w.hold = func(context.Context) {
		time.Sleep(app.StaleRenderLimit + time.Second)
		panic("the late draw broke")
	}
	synctest.Test(t, func(t *testing.T) {
		if _, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug); !errors.Is(err, app.ErrRenderBusy) {
			t.Errorf("the drawer answered %v, want ErrRenderBusy", err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
	})
	logs := w.rendererLogs.String()
	var line string
	for l := range strings.Lines(logs) {
		if strings.Contains(l, "the late draw broke") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("the late draw's failure is not logged: %s", logs)
	}
	if !strings.Contains(line, `"revision":`) {
		t.Errorf("the failure's record names no revision: %s", line)
	}
	if !strings.Contains(line, "goroutine") {
		t.Errorf("the failure's record keeps no stack: %s", line)
	}
	if strings.Contains(line, "The real text") || strings.Contains(line, "alice") {
		t.Errorf("the failure's record holds the post's text or its writer: %s", line)
	}
}
