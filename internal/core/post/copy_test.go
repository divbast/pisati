// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestParseTextTitle(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
		err            error
	}{
		{"CR LF", "a\r\nb\r\n", "a\nb\n", nil},
		{"CR alone", "a\rb", "a\nb", nil},
		{"empty", "", "", nil},
		{"at the limit", strings.Repeat("a", post.MaxTextBytes), strings.Repeat("a", post.MaxTextBytes), nil},
		{"at the limit once CR LF is read", strings.Repeat("a\r\n", post.MaxTextBytes/2), strings.Repeat("a\n", post.MaxTextBytes/2), nil},
		{"one byte over", strings.Repeat("a", post.MaxTextBytes+1), "", post.ErrTextLength},
		{"far over", strings.Repeat("a\r\n", post.MaxTextBytes), "", post.ErrTextLength},
		{"not UTF-8", "a\xffb", "", post.ErrTextForm},
	} {
		t.Run("text "+tc.name, func(t *testing.T) {
			got, err := post.ParseText(tc.in)
			if !errors.Is(err, tc.err) || got.String() != tc.want {
				t.Fatalf("ParseText = %d bytes, %v; want %d bytes, %v", len(got.String()), err, len(tc.want), tc.err)
			}
		})
	}

	for _, tc := range []struct {
		name, in, want string
		err            error
	}{
		{"trimmed", "  A title \t", "A title", nil},
		{"none", "", "", nil},
		{"spaces only", " \n ", "", nil},
		{"Persian with a non-joiner", "می\u200Cخواهم", "می\u200Cخواهم", nil},
		{"direction marks", "a\u200Eb\u200F", "a\u200Eb\u200F", nil},
		{"at the limit", strings.Repeat("ش", post.MaxTitleChars), strings.Repeat("ش", post.MaxTitleChars), nil},
		{"one over", strings.Repeat("a", post.MaxTitleChars+1), "", post.ErrTitleLength},
		{"a line break", "a\nb", "", post.ErrTitleForm},
		{"a line separator", "a\u2028b", "", post.ErrTitleForm},
		{"a tab inside", "a\tb", "", post.ErrTitleForm},
		{"a bidi override", "a\u202Eb", "", post.ErrTitleForm},
		{"a bidi isolate", "a\u2067b\u2069", "", post.ErrTitleForm},
		{"not UTF-8", "a\xffb", "", post.ErrTitleForm},
	} {
		t.Run("title "+tc.name, func(t *testing.T) {
			got, err := post.ParseTitle(tc.in)
			if !errors.Is(err, tc.err) || got.String() != tc.want {
				t.Fatalf("ParseTitle(%q) = %q, %v; want %q, %v", tc.in, got, err, tc.want, tc.err)
			}
		})
	}
}

func TestCopySame(t *testing.T) {
	text, err := post.ParseText("Some text")
	if err != nil {
		t.Fatal(err)
	}
	fa, err := render.ParseLang("fa")
	if err != nil {
		t.Fatal(err)
	}
	a := post.Copy{Title: mustTitle(t, "A"), Text: text}
	if !a.Same(a) {
		t.Fatal("a Copy is not the same as itself")
	}
	for name, b := range map[string]post.Copy{
		"title": {Title: mustTitle(t, "B"), Text: text},
		"text":  {Title: a.Title},
		"font":  {Title: a.Title, Text: text, Font: render.FontMono},
		"lang":  {Title: a.Title, Text: text, Lang: fa},
		"dir":   {Title: a.Title, Text: text, Dir: render.DirRTL},
	} {
		if a.Same(b) || b.Same(a) {
			t.Errorf("Copies that differ in their %s are the same", name)
		}
	}
}

func TestParseMenuPlace(t *testing.T) {
	for _, s := range []string{"1", "7", "50"} {
		p, err := post.ParseMenuPlace(s)
		if err != nil || p.String() != s {
			t.Errorf("ParseMenuPlace(%q) = %q, %v", s, p, err)
		}
		if n, ok := p.Number(); !ok || strconv.Itoa(n) != s {
			t.Errorf("ParseMenuPlace(%q).Number() = %d, %t", s, n, ok)
		}
	}
	for _, s := range []string{"0", "51", "-1", "", " 1", "x", "1.5", "99999999999999999999"} {
		if p, err := post.ParseMenuPlace(s); !errors.Is(err, post.ErrMenuPlaceRange) || p != (post.MenuPlace{}) {
			t.Errorf("ParseMenuPlace(%q) = %q, %v; want ErrMenuPlaceRange", s, p, err)
		}
	}
	if n, ok := (post.MenuPlace{}).Number(); ok || n != 0 {
		t.Errorf("no menu place has the number %d", n)
	}
	if p, err := post.NewMenuPlace(post.MaxMenuPlace); err != nil || p.String() != "50" {
		t.Errorf("NewMenuPlace(50) = %q, %v", p, err)
	}
}

func TestSpellings(t *testing.T) {
	for _, tc := range []struct {
		k    post.Kind
		want string
	}{{post.KindPost, "post"}, {post.KindPage, "page"}, {post.KindPage + 1, ""}} {
		if got := tc.k.String(); got != tc.want {
			t.Errorf("Kind(%d).String() = %q, want %q", tc.k, got, tc.want)
		}
		if k, ok := post.ParseKind(tc.want); ok != (tc.want != "") || (ok && k != tc.k) {
			t.Errorf("ParseKind(%q) = %v, %t", tc.want, k, ok)
		}
	}
	if post.Kind(0) != post.KindPost {
		t.Error("the zero Kind is not KindPost")
	}
	for _, tc := range []struct {
		r    post.RevisionRole
		want string
	}{{post.RoleSaved, "saved"}, {post.RoleScheduled, "scheduled"}, {post.RolePublic, "public"}, {post.RolePublic + 1, ""}} {
		if got := tc.r.String(); got != tc.want {
			t.Errorf("RevisionRole(%d).String() = %q, want %q", tc.r, got, tc.want)
		}
		if r, ok := post.ParseRevisionRole(tc.want); ok != (tc.want != "") || (ok && r != tc.r) {
			t.Errorf("ParseRevisionRole(%q) = %v, %t", tc.want, r, ok)
		}
	}
	if post.RevisionRole(0) != post.RoleSaved {
		t.Error("the zero RevisionRole is not RoleSaved")
	}
}
