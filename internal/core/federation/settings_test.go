// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/federation"
	"github.com/divbast/pisati/internal/core/site"
)

func TestModeSpellings(t *testing.T) {
	t.Parallel()

	for _, m := range []federation.Mode{federation.ModeOpen, federation.ModeAllowList} {
		if got, ok := federation.ParseMode(m.String()); !ok || got != m {
			t.Errorf("ParseMode(%q) = %v, %t; want %v", m.String(), got, ok, m)
		}
	}
	if federation.ModeOpen.String() != "open" || federation.ModeAllowList.String() != "allow-list" {
		t.Errorf("spellings %q, %q", federation.ModeOpen, federation.ModeAllowList)
	}
	if federation.Mode(9).String() != "" {
		t.Error("an unknown mode has a spelling")
	}
	for _, s := range []string{"", "Open", "allow", "allowlist"} {
		if got, ok := federation.ParseMode(s); ok || got != federation.ModeOpen {
			t.Errorf("ParseMode(%q) = %v, %t; want none", s, got, ok)
		}
	}
	var zero federation.Mode
	if zero != federation.ModeOpen {
		t.Error("the zero Mode is not open")
	}
}

func TestDefaultSettings(t *testing.T) {
	t.Parallel()

	d := federation.DefaultSettings()
	if d.Federation != site.Off || d.Usage != site.Off || d.Mode != federation.ModeOpen {
		t.Errorf("DefaultSettings() = %+v, want off, open, off", d)
	}
}

func TestCanTurnOnTable(t *testing.T) {
	t.Parallel()

	members := site.Settings{MembersOnly: site.On}
	for _, tc := range []struct {
		name   string
		origin string
		s      site.Settings
		want   []error
	}{
		{"fine", "https://example.social", site.Settings{}, nil},
		{"http on localhost", "http://localhost", site.Settings{}, []error{federation.ErrNeedsHTTPS}},
		{"https with a port", "https://example.social:8443", site.Settings{}, []error{federation.ErrNeedsNoPort}},
		{"an address", "https://192.0.2.1", site.Settings{}, []error{federation.ErrNeedsName}},
		{"an IPv6 address", "https://[2001:db8::1]", site.Settings{}, []error{federation.ErrNeedsName}},
		{"members-only", "https://example.social", members, []error{federation.ErrMembersOnly}},
		{"not an origin", "::", site.Settings{}, []error{federation.ErrNeedsHTTPS}},
		{"all at once", "http://192.0.2.1:8080", members, []error{
			federation.ErrNeedsHTTPS, federation.ErrNeedsName, federation.ErrNeedsNoPort, federation.ErrMembersOnly,
		}},
	} {
		err := federation.CanTurnOn(tc.origin, tc.s)
		if tc.want == nil {
			if err != nil {
				t.Errorf("%s: CanTurnOn = %v, want nil", tc.name, err)
			}
			continue
		}
		for _, w := range tc.want {
			if !errors.Is(err, w) {
				t.Errorf("%s: CanTurnOn = %v, want %v", tc.name, err, w)
			}
		}
		if len(tc.want) == 1 {
			for _, other := range []error{federation.ErrNeedsHTTPS, federation.ErrNeedsName, federation.ErrNeedsNoPort, federation.ErrMembersOnly} {
				if !errors.Is(tc.want[0], other) && errors.Is(err, other) {
					t.Errorf("%s: CanTurnOn = %v, which also holds %v", tc.name, err, other)
				}
			}
		}
	}
}

func TestCanTurnOnErrorsHoldNoInput(t *testing.T) {
	t.Parallel()

	err := federation.CanTurnOn("http://secret.example:81", site.Settings{})
	if err == nil || contains(err.Error(), "secret") {
		t.Errorf("CanTurnOn = %v, which holds the input", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestFederatesTable(t *testing.T) {
	t.Parallel()

	visibilities := []blog.Visibility{
		blog.Visibility(0), blog.VisibilityPublic, blog.VisibilityUnlisted,
		blog.VisibilityPrivate, blog.VisibilityPassword,
	}
	states := []account.State{account.State(0), account.StatePending, account.StateActive, account.StateDisabled}
	for _, fed := range []site.Switch{site.Off, site.On} {
		for _, members := range []site.Switch{site.Off, site.On} {
			for _, v := range visibilities {
				for _, st := range states {
					got := federation.Federates(federation.Settings{Federation: fed}, site.Settings{MembersOnly: members}, v, st)
					want := fed == site.On && members == site.Off && v == blog.VisibilityPublic && st == account.StateActive
					if got != want {
						t.Errorf("Federates(fed %v, members %v, %v, %v) = %t, want %t", fed, members, v, st, got, want)
					}
				}
			}
		}
	}
}
