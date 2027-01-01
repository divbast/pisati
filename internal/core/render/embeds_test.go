// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// approvedStarterHosts is the starter list of embed hosts exactly as it
// was approved, in its own order.
const approvedStarterHosts = `www.youtube-nocookie.com player.vimeo.com w.soundcloud.com open.spotify.com`

func TestStarterEmbedHostsAreTheList(t *testing.T) {
	got := []string{}
	for _, h := range render.StarterEmbedHosts() {
		got = append(got, h.String())
	}
	if want := strings.Fields(approvedStarterHosts); !slices.Equal(got, want) {
		t.Errorf("StarterEmbedHosts() = %q, want %q", got, want)
	}
	// A caller that changes its slice changes no other caller's.
	hs := render.StarterEmbedHosts()
	hs[0] = mustHost(t, "example.org")
	if again := render.StarterEmbedHosts(); again[0].String() != "www.youtube-nocookie.com" {
		t.Errorf("StarterEmbedHosts() after a caller changed its slice starts with %q", again[0])
	}
}

func TestParseEmbedHost(t *testing.T) {
	for s := range strings.FieldsSeq(approvedStarterHosts) {
		if got, err := render.ParseEmbedHost(s); err != nil || got.String() != s {
			t.Errorf("ParseEmbedHost(%q) = %q, %v; want it as it is", s, got, err)
		}
	}
	for _, c := range []struct{ in, want string }{
		{in: "YouTube.com", want: "youtube.com"},
		{in: "a.b", want: "a.b"},
		{in: "x-1.example", want: "x-1.example"},
		{in: "xn--bcher-kva.example", want: "xn--bcher-kva.example"},
		{in: strings.Repeat("a", 63) + ".org", want: strings.Repeat("a", 63) + ".org"},
		{in: longHost(253), want: longHost(253)},
	} {
		if got, err := render.ParseEmbedHost(c.in); err != nil || got.String() != c.want {
			t.Errorf("ParseEmbedHost(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{
		"", "https://x.org", "x.org:443", "x.org/", "x.org.", ".x.org", "x..org", "localhost",
		"xn--" + strings.Repeat("a", 60) + ".org", // a label of 64 bytes
		"\u1E9E.org", "-x.org", "x-.org", "x_y.org", "x.org ", " x.org", "user@x.org",
		"192.168.0.1", "x.123", "[::1]", longHost(254), "\xff.org",
	} {
		got, err := render.ParseEmbedHost(in)
		if !errors.Is(err, render.ErrEmbedHostForm) || got != (render.EmbedHost{}) {
			t.Errorf("ParseEmbedHost(%q) = %q, %v; want no host and ErrEmbedHostForm", in, got, err)
		}
	}
}

// longHost returns a host name of n bytes ending in .org, of labels of
// 63 bytes, and a shorter last before .org, for n of 253 or 254.
func longHost(n int) string {
	b := []byte(strings.Repeat("a", n-len(".org")))
	for i := 63; i < len(b); i += 64 {
		b[i] = '.'
	}
	return string(b) + ".org"
}

func mustHost(t *testing.T, s string) render.EmbedHost {
	t.Helper()
	h, err := render.ParseEmbedHost(s)
	if err != nil {
		t.Fatalf("ParseEmbedHost(%q): %v", s, err)
	}
	return h
}

func hosts(t *testing.T, names ...string) []render.EmbedHost {
	t.Helper()
	hs := []render.EmbedHost{}
	for _, n := range names {
		hs = append(hs, mustHost(t, n))
	}
	return hs
}

func TestNewEmbedHosts(t *testing.T) {
	list, err := render.NewEmbedHosts(hosts(t, "b.example", "a.example", "b.example"))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, h := range list.All() {
		got = append(got, h.String())
	}
	if want := []string{"a.example", "b.example"}; !slices.Equal(got, want) {
		t.Errorf("All() = %q, want %q: sorted, each once", got, want)
	}
	// All returns a copy.
	all := list.All()
	all[0] = mustHost(t, "z.example")
	if list.All()[0].String() != "a.example" {
		t.Error("changing the slice All returned changed the list")
	}
	// The caller's slice is copied too.
	in := hosts(t, "a.example")
	list, err = render.NewEmbedHosts(in)
	if err != nil {
		t.Fatal(err)
	}
	in[0] = mustHost(t, "z.example")
	if !list.Has("a.example") || list.Has("z.example") {
		t.Error("changing the caller's slice changed the list")
	}

	if _, err := render.NewEmbedHosts([]render.EmbedHost{{}}); !errors.Is(err, render.ErrEmbedHostForm) {
		t.Errorf("NewEmbedHosts(the zero host) = %v, want ErrEmbedHostForm", err)
	}

	names := make([]string, 0, 51)
	for i := range 51 {
		names = append(names, fmt.Sprintf("h%d.example", i))
	}
	if list, err := render.NewEmbedHosts(hosts(t, names[:50]...)); err != nil || len(list.All()) != 50 {
		t.Errorf("NewEmbedHosts(50 hosts) = %d hosts, %v; want 50 and no error", len(list.All()), err)
	}
	list, err = render.NewEmbedHosts(hosts(t, names...))
	if !errors.Is(err, render.ErrTooManyEmbedHosts) || len(list.All()) != 0 {
		t.Errorf("NewEmbedHosts(51 hosts) = %d hosts, %v; want none and ErrTooManyEmbedHosts", len(list.All()), err)
	}
	// 51 entries that are 50 hosts are 50.
	if _, err := render.NewEmbedHosts(hosts(t, append(names[:50:50], names[0])...)); err != nil {
		t.Errorf("NewEmbedHosts(50 hosts, one twice) = %v, want no error", err)
	}
	if render.MaxEmbedHosts != 50 {
		t.Errorf("MaxEmbedHosts = %d, want 50", render.MaxEmbedHosts)
	}
}

func TestEmbedHostsHas(t *testing.T) {
	list, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		host string
		want bool
	}{
		{host: "player.vimeo.com", want: true},
		{host: "Player.Vimeo.com", want: true},
		{host: "vimeo.com", want: false},
		{host: "evil.player.vimeo.com", want: false},
		{host: "player.vimeo.com.", want: false},
		{host: "player.vimeo.com:443", want: false},
		{host: "", want: false},
	} {
		if got := list.Has(c.host); got != c.want {
			t.Errorf("Has(%q) = %t, want %t", c.host, got, c.want)
		}
	}
	var none render.EmbedHosts
	if none.Has("player.vimeo.com") || len(none.All()) != 0 {
		t.Error("the zero EmbedHosts holds a host")
	}
}

var hexSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestEmbedHostsVersion(t *testing.T) {
	one, err := render.NewEmbedHosts(hosts(t, "a.example", "b.example", "c.example"))
	if err != nil {
		t.Fatal(err)
	}
	two, err := render.NewEmbedHosts(hosts(t, "c.example", "a.example", "b.example"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := render.NewEmbedHosts(hosts(t, "a.example", "b.example"))
	if err != nil {
		t.Fatal(err)
	}
	// Joined without a separator, these two would be the same bytes.
	joinedA, err := render.NewEmbedHosts(hosts(t, "ab.example", "c.example"))
	if err != nil {
		t.Fatal(err)
	}
	joinedB, err := render.NewEmbedHosts(hosts(t, "ab.examplec.example"))
	if err != nil {
		t.Fatal(err)
	}
	var none render.EmbedHosts
	if !hexSHA256.MatchString(one.Version()) || !hexSHA256.MatchString(none.Version()) {
		t.Errorf("Version() = %q and %q, want hex SHA-256", one.Version(), none.Version())
	}
	if one.Version() != two.Version() {
		t.Errorf("one set in two orders has versions %q and %q", one.Version(), two.Version())
	}
	if one.Version() == other.Version() || other.Version() == none.Version() || joinedA.Version() == joinedB.Version() {
		t.Error("two different sets share a version")
	}
}

// hostForm is a host name's form, written out again here rather than
// taken from the package, so that the two must agree.
var hostForm = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// FuzzParseEmbedHost checks that a host ParseEmbedHost accepts is a
// lower-case DNS name of two labels or more, 253 bytes at most, differs
// from its input only in case, and parses again to itself.
func FuzzParseEmbedHost(f *testing.F) {
	for _, s := range []string{"player.vimeo.com", "YouTube.com", "localhost", "x.org.", "x.org:443", "\u1E9E.org", "1.2.3.4"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		h, err := render.ParseEmbedHost(s)
		if err != nil {
			if !errors.Is(err, render.ErrEmbedHostForm) || h != (render.EmbedHost{}) {
				t.Fatalf("ParseEmbedHost(%q) = %q, %v; want no host and ErrEmbedHostForm", s, h, err)
			}
			return
		}
		got := h.String()
		if !hostForm.MatchString(got) || len(got) > 253 || len(got) != len(s) || !strings.EqualFold(got, s) {
			t.Fatalf("ParseEmbedHost(%q) = %q, which breaks a rule", s, got)
		}
		if again, err := render.ParseEmbedHost(got); err != nil || again != h {
			t.Fatalf("ParseEmbedHost(%q) = %q, %v; want it to parse to itself", got, again, err)
		}
	})
}
