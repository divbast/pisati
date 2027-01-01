// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestFaultSaysNothing: a search the store fails gives the reader the
// fault text, error 2, and the log one record of the error, which holds
// neither the search words nor the selector.
func TestFaultSaysNothing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	mia := w.writer("mia", "Mia's Notes", "blog")
	w.publish(mia, dated("Keeper", "The keeper.", "2026-12-14"))
	w.exec(`DROP TABLE search_words`)
	p, err := gophertest.ReadPlus(w.ask("/mia/search\tquietword\t+"))
	if err != nil || !p.Failed || p.Failure.Code != 2 || strings.Join(p.Failure.Message, "\n") != "Something went wrong. Try again later." {
		t.Errorf("a failing search = %+v (%v), want error 2, the fault text", p, err)
	}
	log := w.faults.String()
	if n := strings.Count(log, "\n"); n != 1 || !strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("the log holds %d records, want one error:\n%s", n, log)
	}
	for _, secret := range []string{"quietword", "/mia/search"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log holds %q:\n%s", secret, log)
		}
	}
}

// TestKind: each request is of the kind its selector and ask name, read
// from them alone, in either mode.
func TestKind(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode site.Mode
		line string
		want gopherview.RequestKind
	}{
		{site.ModeMulti, "", gopherview.KindMenu},
		{site.ModeMulti, "/blogs/page/2", gopherview.KindMenu},
		{site.ModeMulti, "/mia/", gopherview.KindMenu},
		{site.ModeMulti, "/mia/tags\t$", gopherview.KindAttributes},
		{site.ModeMulti, "/mia/keeper\t+", gopherview.KindPost},
		{site.ModeMulti, "/mia/search\tsecret", gopherview.KindSearch},
		{site.ModeMulti, "/read/search", gopherview.KindSearch},
		{site.ModeMulti, "caps.txt", gopherview.KindFixed},
		{site.ModeMulti, "URL:https://example.org/", gopherview.KindFixed},
		{site.ModeMulti, "/mia/feed/", gopherview.KindUnknown},
		{site.ModeMulti, "not a selector", gopherview.KindUnknown},
		{site.ModeSingle, "", gopherview.KindMenu},
		{site.ModeSingle, "/keeper", gopherview.KindPost},
		{site.ModeSingle, "/tags/page/2", gopherview.KindMenu},
		{site.ModeSingle, "/search\tsecret", gopherview.KindSearch},
	} {
		r, err := gopher.ParseRequest(c.line)
		if err != nil {
			t.Fatal(err)
		}
		if got := gopherview.Kind(c.mode, r); got != c.want {
			t.Errorf("Kind(%v, %q) = %v, want %v", c.mode, c.line, got, c.want)
		}
	}
}
