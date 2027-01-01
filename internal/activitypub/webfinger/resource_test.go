// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// TestParseResourceTable checks what a lookup's resource may name.
func TestParseResourceTable(t *testing.T) {
	for _, c := range []struct {
		in      string
		account string // the handle, for an Account
		address string // the address, for an Address
	}{
		{in: "acct:a@b.c", account: "a@b.c"},
		{in: "acct:Alice@Blog.Example", account: "alice@blog.example"},
		{in: "ACCT:a@b.c", account: "a@b.c"},
		{in: "https://blog.example/", address: "https://blog.example/"},
		{in: "https://Blog.example/b1/", address: "https://Blog.example/b1/"},
		{in: "https://blog.example:443/b1", address: "https://blog.example:443/b1"},
		{in: "https://blog.example/a?x=1", address: "https://blog.example/a?x=1"},
		{in: "acct:@a@b.c"},
		{in: "acct:a@b"},
		{in: "acct:a"},
		{in: "acct:"},
		{in: "a@b.c"},
		{in: "@a@b.c"},
		{in: "http://blog.example/"},
		{in: "https://blog.example:8443/"},
		{in: "https://u@blog.example/"},
		{in: "https:///x"},
		{in: "https://blog.example/a b"},
		{in: "mailto:a@b.c"},
		{in: "//blog.example/"},
		{in: ""},
	} {
		r, err := webfinger.ParseResource(c.in)
		if c.account == "" && c.address == "" {
			if !errors.Is(err, webfinger.ErrResource) || r != nil {
				t.Errorf("ParseResource(%q) = %v, %v; want ErrResource", c.in, r, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseResource(%q): %v", c.in, err)
			continue
		}
		switch v := r.(type) {
		case webfinger.Account:
			if v.Handle.String() != c.account {
				t.Errorf("ParseResource(%q) is the account %q, want account %q, address %q", c.in, v.Handle, c.account, c.address)
			}
		case webfinger.Address:
			if v.URL.String() != c.address {
				t.Errorf("ParseResource(%q) is the address %q, want account %q, address %q", c.in, v.URL, c.account, c.address)
			}
		}
	}
}
