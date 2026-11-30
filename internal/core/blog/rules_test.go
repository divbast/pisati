// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"strconv"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
)

func mustPerAccount(t *testing.T, s string) blog.PerAccount {
	t.Helper()
	p, err := blog.ParsePerAccount(s)
	if err != nil {
		t.Fatalf("ParsePerAccount(%q): %v", s, err)
	}
	return p
}

func TestParsePerAccount(t *testing.T) {
	for n := 1; n <= 10; n++ {
		p, err := blog.ParsePerAccount(strconv.Itoa(n))
		if err != nil || p.Count() != n || p.String() != strconv.Itoa(n) {
			t.Errorf("ParsePerAccount(%d) = %d, %v; want %d", n, p.Count(), err, n)
		}
	}
	for _, in := range []string{"0", "11", "-1", "", "one", "01", "+2", " 2", "1.0"} {
		p, err := blog.ParsePerAccount(in)
		if !errors.Is(err, blog.ErrPerAccountRange) || p != (blog.PerAccount{}) {
			t.Errorf("ParsePerAccount(%q) = %d, %v; want the default and ErrPerAccountRange", in, p.Count(), err)
		}
	}
	var zero blog.PerAccount
	if zero.Count() != 1 || zero != mustPerAccount(t, "1") {
		t.Errorf("the zero PerAccount counts %d, want 1, and to be ParsePerAccount(\"1\")", zero.Count())
	}
	if blog.MaxPerAccount != 10 {
		t.Errorf("MaxPerAccount = %d, want 10", blog.MaxPerAccount)
	}
}

func TestSiteSettings(t *testing.T) {
	var zero blog.SiteSettings
	if zero.PerAccount.Count() != 1 || zero.StartVisibility() != blog.VisibilityUnlisted {
		t.Errorf("the zero SiteSettings = %d a account, starting %q; want 1, unlisted",
			zero.PerAccount.Count(), zero.StartVisibility())
	}
	for _, v := range []blog.Visibility{blog.VisibilityPublic, blog.VisibilityPrivate, blog.VisibilityPassword} {
		if got := (blog.SiteSettings{DefaultVisibility: v}).StartVisibility(); got != v {
			t.Errorf("StartVisibility() with %q set = %q", v, got)
		}
	}
	if got := (blog.SiteSettings{DefaultVisibility: blog.Visibility(9)}).StartVisibility(); got != blog.VisibilityUnlisted {
		t.Errorf("StartVisibility() with a value past the last = %q, want unlisted", got)
	}
}

func TestCanMake(t *testing.T) {
	ten := blog.SiteSettings{PerAccount: mustPerAccount(t, "10")}
	for _, c := range []struct {
		have int
		s    blog.SiteSettings
		err  error
	}{
		{have: 0, s: blog.SiteSettings{}},
		{have: 1, s: blog.SiteSettings{}, err: blog.ErrBlogLimit},
		{have: 2, s: blog.SiteSettings{}, err: blog.ErrBlogLimit},
		{have: 9, s: ten},
		{have: 10, s: ten, err: blog.ErrBlogLimit},
	} {
		if err := blog.CanMake(c.have, c.s); !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("CanMake(%d, a limit of %d) = %v, want %v", c.have, c.s.PerAccount.Count(), err, c.err)
		}
	}
}

func TestCanDelete(t *testing.T) {
	alice, err := account.ParseUsername("alice")
	if err != nil {
		t.Fatal(err)
	}
	other, err := blog.ParseName("alice-notes")
	if err != nil {
		t.Fatal(err)
	}
	if err := blog.CanDelete(blog.Blog{Name: blog.NameOf(alice)}, alice); !errors.Is(err, blog.ErrAccountBlog) {
		t.Errorf("CanDelete(the blog named after its owner) = %v, want ErrAccountBlog", err)
	}
	if err := blog.CanDelete(blog.Blog{Name: other}, alice); err != nil {
		t.Errorf("CanDelete(another blog) = %v, want nil", err)
	}
}
