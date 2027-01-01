// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

// update rewrites the golden menus from what the handler answers now:
// go test ./internal/gopherview -run TestMenusGolden -update.
var update = flag.Bool("update", false, "rewrite the golden menus from what the handler answers now")

// coast makes mia's blog, as the design draws it: titled Mia's Notes,
// described as Letters from the coast, with eleven dated posts, all
// tagged harbour, the newest The Lighthouse Keeper, and a page, About.
func coast(w *world) writer {
	w.t.Helper()
	mia := w.writer("mia", "Mia's Notes", "blog")
	w.settle(mia, mia.blog, func(f *app.SettingsForm) {
		f.Title, f.Description = "Mia's Notes", "Letters from the coast"
	})
	for i := 1; i <= 9; i++ {
		w.publish(mia, dated(fmt.Sprintf("Note %d", i), "A note on the #harbour", fmt.Sprintf("2026-11-%02d", i)))
	}
	w.publish(mia, dated("Storm season", "Wind over the #harbour", "2026-12-02"))
	keeper := dated("The Lighthouse Keeper", "She wrote to the #harbour every night.", "2026-12-14")
	keeper.Text += "\n\nThe lighthouse keeper wrote back."
	w.publish(mia, keeper)
	w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "About", Text: "About me.", Kind: post.KindPage, Menu: "1"})
	return mia
}

// golden compares b, a plain menu, with the golden file name, after
// checking it as the strict reader does; with -update it writes b there.
func golden(t *testing.T, name string, b []byte) {
	t.Helper()
	if _, err := gophertest.ReadMenu(b); err != nil {
		t.Errorf("%s: the strict reader refuses the menu: %v\n%s", name, err, b)
	}
	dir, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	}()
	path := name + ".gopher"
	if *update {
		if err := dir.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := dir.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with -update to write it)", name, err)
	}
	if !bytes.Equal(b, want) {
		t.Errorf("%s: the menu differs from %s:\n%s\nwant:\n%s", name, path, b, want)
	}
}

// wantSameLines fails the test unless the $ answer to sel holds an
// attribute set for each line of its plain menu, each naming the same
// item, as the strict reader reads both.
func wantSameLines(t *testing.T, w *world, sel string) {
	t.Helper()
	plain, err := gophertest.ReadMenu(w.ask(sel))
	if err != nil {
		t.Fatalf("%s: %v", sel, err)
	}
	all, err := gophertest.ReadAttributes(w.ask(selector(sel, "$")))
	if err != nil {
		t.Fatalf("%s $: %v", sel, err)
	}
	if len(all) != len(plain) {
		t.Fatalf("%s $ has %d sets, want one for each of the menu's %d lines", sel, len(all), len(plain))
	}
	for i := range plain {
		if all[i].Info != plain[i] {
			t.Errorf("%s $ set %d names %+v, want %+v", sel, i, all[i].Info, plain[i])
		}
	}
}

// TestMenusGolden: each menu, in multi and single mode, is the golden
// one, byte for byte, which the strict reader reads; and its $ answer
// describes the same lines.
func TestMenusGolden(t *testing.T) {
	t.Parallel()
	t.Run("multi", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		coast(w)
		nov := w.writer("nov", "A Novel", "novel")
		w.publish(nov, dated("Chapter one", "It began.", "2026-10-01"))
		w.publish(nov, dated("Chapter two", "It went on.", "2026-10-02"))
		note := w.writer("note", "Notebook", "notebook")
		w.publish(note, dated("First thought", "Hm.", "2026-10-01"))
		w.publish(note, dated("Second thought", "Hm hm.", "2026-10-02"))
		w.writer("emp", "Empty", "blog")
		golden(t, "top-reader-off", w.ask(""))
		if got, want := w.ask("/blogs/page/2"), w.ask("/nobody/"); !bytes.Equal(got, want) {
			t.Errorf("a later top page with the reader off = %q, want not found, %q", got, want)
		}
		w.readerOn()
		for name, sel := range map[string]string{
			"top-reader-on": "",
			"blog":          "/mia/",
			"blog-page-2":   "/mia/page/2",
			"tags":          "/mia/tags",
			"tag":           "/mia/tag/harbour",
			"tag-page-2":    "/mia/tag/harbour/page/2",
			"archive":       "/mia/archive",
			"novel":         "/nov/",
			"notebook":      "/note/",
			"empty-blog":    "/emp/",
			"empty-tags":    "/emp/tags",
			"empty-archive": "/emp/archive",
		} {
			golden(t, name, w.ask(sel))
			wantSameLines(t, w, sel)
		}
	})
	t.Run("no blogs", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		w.readerOn()
		golden(t, "top-no-blogs", w.ask(""))
		wantSameLines(t, w, "")
	})
	t.Run("single", func(t *testing.T) {
		t.Parallel()
		w := newWorldWith(t, worldOptions{mode: site.ModeSingle})
		golden(t, "single-no-blog", w.ask(""))
		wantSameLines(t, w, "")
		mia := coast(w)
		// Older than the blog menu's first page; its tag is too long for a
		// menu line with its count.
		w.publish(mia, dated("Old note", "#"+strings.Repeat("longtag", 10), "2026-10-01"))
		for name, sel := range map[string]string{"single": "", "single-tags": "/tags"} {
			golden(t, name, w.ask(sel))
			wantSameLines(t, w, sel)
		}
	})
}
