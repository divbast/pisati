// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package site_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

func TestParseMode(t *testing.T) {
	for _, c := range []struct {
		in   string
		want site.Mode
		ok   bool
	}{
		{in: "multi", want: site.ModeMulti, ok: true},
		{in: "single", want: site.ModeSingle, ok: true},
		{in: ""},
		{in: "Single"},
		{in: "both"},
		{in: " multi"},
	} {
		got, ok := site.ParseMode(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseMode(%q) = %v, %t; want %v, %t", c.in, got, ok, c.want, c.ok)
		}
	}
	var zero site.Mode
	if zero != site.ModeMulti || zero.String() != "multi" || site.ModeSingle.String() != "single" || site.Mode(9).String() != "" {
		t.Errorf("the spellings are %q, %q and %q", zero, site.ModeSingle, site.Mode(9))
	}
}

func TestParseSwitch(t *testing.T) {
	for _, c := range []struct {
		in   string
		want site.Switch
		ok   bool
	}{
		{in: "on", want: site.On, ok: true},
		{in: "off", want: site.Off, ok: true},
		{in: ""},
		{in: "On"},
		{in: "true"},
	} {
		got, ok := site.ParseSwitch(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseSwitch(%q) = %v, %t; want %v, %t", c.in, got, ok, c.want, c.ok)
		}
	}
	var zero site.Switch
	if zero != site.Off || zero.String() != "off" || site.On.String() != "on" || site.Switch(9).String() != "" {
		t.Errorf("the spellings are %q, %q and %q", zero, site.On, site.Switch(9))
	}
}

func TestParseName(t *testing.T) {
	cjk := strings.Repeat("\u3042", 60)
	for _, c := range []struct {
		in   string
		want string
		err  error
	}{
		{in: "Pisati", want: "Pisati"},
		{in: "  Pisati \n", want: "Pisati"},
		{in: "x", want: "x"},
		{in: cjk, want: cjk},
		{in: "", err: site.ErrNameLength},
		{in: " \t ", err: site.ErrNameLength},
		{in: strings.Repeat("a", 61), err: site.ErrNameLength},
		{in: strings.Repeat("\u3042", 61), err: site.ErrNameLength},
		{in: "a\nb", err: site.ErrNameForm},
		{in: "a\tb", err: site.ErrNameForm},
		{in: "a\u202Eb", err: site.ErrNameForm},
		{in: "a\u2028b", err: site.ErrNameForm},
		{in: "a\xffb", err: site.ErrNameForm},
		{in: "\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645", want: "\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645"},
	} {
		got, err := site.ParseName(c.in)
		if !errors.Is(err, c.err) || got.String() != c.want {
			t.Errorf("ParseName(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
		}
	}
	if got := site.DefaultName().String(); got != "Pisati" {
		t.Errorf("DefaultName = %q, want Pisati", got)
	}
	if got := (site.Name{}).String(); got != "" {
		t.Errorf("the zero Name is %q, want none", got)
	}
}

func TestParseDescription(t *testing.T) {
	cjk := strings.Repeat("\u3042", 200)
	for _, c := range []struct {
		in   string
		want string
		err  error
	}{
		{in: "", want: ""},
		{in: "   ", want: ""},
		{in: " A blog about things. ", want: "A blog about things."},
		{in: cjk, want: cjk},
		{in: strings.Repeat("a", 201), err: site.ErrDescriptionLength},
		{in: strings.Repeat("\u3042", 201), err: site.ErrDescriptionLength},
		{in: "a\nb", err: site.ErrDescriptionForm},
		{in: "a\r\nb", err: site.ErrDescriptionForm},
		{in: "a\u202Eb", err: site.ErrDescriptionForm},
		{in: "a\xffb", err: site.ErrDescriptionForm},
	} {
		got, err := site.ParseDescription(c.in)
		if !errors.Is(err, c.err) || got.String() != c.want {
			t.Errorf("ParseDescription(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
		}
	}
}

// FuzzParseName holds a name or a description that is accepted to be
// one trimmed line within its bounds, which parses again to itself.
func FuzzParseName(f *testing.F) {
	for _, s := range []string{"Pisati", "", "  x ", "a\nb", "a\u202Eb", "\u0645\u06CC\u200C", "a\xffb", strings.Repeat("\u3042", 61)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if n, err := site.ParseName(s); err == nil {
			again, err := site.ParseName(n.String())
			if err != nil || again != n {
				t.Errorf("ParseName(%q) = %q, which parses again as %q, %v", s, n, again, err)
			}
			checkLine(t, "name", n.String(), site.MinNameChars, site.MaxNameChars)
		}
		if d, err := site.ParseDescription(s); err == nil {
			again, err := site.ParseDescription(d.String())
			if err != nil || again != d {
				t.Errorf("ParseDescription(%q) = %q, which parses again as %q, %v", s, d, again, err)
			}
			checkLine(t, "description", d.String(), 0, site.MaxDescriptionChars)
		}
	})
}

func checkLine(t *testing.T, what, got string, minChars, maxChars int) {
	t.Helper()
	if n := utf8.RuneCountInString(got); n < minChars || n > maxChars || !utf8.ValidString(got) {
		t.Errorf("the %s %q has %d characters or is not UTF-8", what, got, n)
	}
	if strings.ContainsFunc(got, render.BreaksLine) || got != strings.TrimSpace(got) {
		t.Errorf("the %s %q holds a control character or a space at an end", what, got)
	}
}

func TestDefaultSettings(t *testing.T) {
	got := site.DefaultSettings()
	if got.Name != site.DefaultName() || got.Description.String() != "" ||
		got.Reader != site.Off || got.Chorus != site.Off || got.MembersOnly != site.Off || got.Subscriptions != site.On {
		t.Errorf("DefaultSettings = %+v", got)
	}
	for _, m := range []site.Mode{site.ModeMulti, site.ModeSingle} {
		if err := got.Check(m); err != nil {
			t.Errorf("the defaults break the rules of %v: %v", m, err)
		}
	}
}

// TestAPISettingDefaultsOn: a new site has the API on.
func TestAPISettingDefaultsOn(t *testing.T) {
	if got := site.DefaultSettings().API; got != site.On {
		t.Errorf("DefaultSettings().API = %v, want on", got)
	}
}

func TestSettingsCheck(t *testing.T) {
	for _, m := range []site.Mode{site.ModeMulti, site.ModeSingle} {
		for _, reader := range []site.Switch{site.Off, site.On} {
			for _, chorus := range []site.Switch{site.Off, site.On} {
				for _, members := range []site.Switch{site.Off, site.On} {
					s := site.Settings{Reader: reader, Chorus: chorus, MembersOnly: members}
					want := map[error]bool{
						site.ErrChorusNeedsReader: m == site.ModeMulti && chorus == site.On && reader == site.Off,
						site.ErrSingleHasNoReader: m == site.ModeSingle && reader == site.On,
						site.ErrSingleHasNoChorus: m == site.ModeSingle && chorus == site.On,
					}
					err := s.Check(m)
					for sentinel, wanted := range want {
						if got := errors.Is(err, sentinel); got != wanted {
							t.Errorf("%v, reader %v, chorus %v, members-only %v: Is(%q) = %t, want %t",
								m, reader, chorus, members, sentinel, got, wanted)
						}
					}
					if none := !want[site.ErrChorusNeedsReader] && !want[site.ErrSingleHasNoReader] && !want[site.ErrSingleHasNoChorus]; none != (err == nil) {
						t.Errorf("%v, reader %v, chorus %v, members-only %v: error %v", m, reader, chorus, members, err)
					}
				}
			}
		}
	}
}

func TestStartCheck(t *testing.T) {
	for _, c := range []struct {
		m               site.Mode
		accounts, blogs int
		refused         bool
	}{
		{m: site.ModeMulti, accounts: 5, blogs: 9},
		{m: site.ModeSingle, accounts: 1, blogs: 1},
		{m: site.ModeSingle, accounts: 0, blogs: 0},
		{m: site.ModeSingle, accounts: 2, blogs: 1, refused: true},
		{m: site.ModeSingle, accounts: 1, blogs: 2, refused: true},
	} {
		err := site.StartCheck(c.m, c.accounts, c.blogs)
		if errors.Is(err, site.ErrSingleHoldsMany) != c.refused || (err != nil) != c.refused {
			t.Errorf("StartCheck(%v, %d, %d) = %v, want refused %t", c.m, c.accounts, c.blogs, err, c.refused)
		}
	}
}

func TestSignUpOpenInSingleMode(t *testing.T) {
	for _, mode := range []account.SignupMode{account.SignupClosed, account.SignupApproval, account.SignupOpen} {
		if got := site.SignUpOpen(site.ModeMulti, mode); got != mode {
			t.Errorf("SignUpOpen(multi, %v) = %v, want it unchanged", mode, got)
		}
		if got := site.SignUpOpen(site.ModeSingle, mode); got != account.SignupClosed {
			t.Errorf("SignUpOpen(single, %v) = %v, want closed", mode, got)
		}
	}
}

func TestAppsSettingDefaultsOff(t *testing.T) {
	if got := site.DefaultSettings().Apps; got != site.Off {
		t.Errorf("DefaultSettings().Apps = %v, want off", got)
	}
}
