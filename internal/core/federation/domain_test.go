// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/federation"
)

func TestParseDomainTable(t *testing.T) {
	t.Parallel()

	label63 := strings.Repeat("a", 63)
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"example.social", "example.social", true},
		{"Example.Social", "example.social", true},
		{"xn--bcher-kva.example", "xn--bcher-kva.example", true},
		{"a.b.c.example", "a.b.c.example", true},
		{label63 + ".example", label63 + ".example", true},
		{"example", "", false},
		{"", "", false},
		{".example.social", "", false},
		{"example.social.", "", false},
		{"https://example.social", "", false},
		{"example.social:443", "", false},
		{"example.social/", "", false},
		{"a..b", "", false},
		{"ex ample.social", "", false},
		{"-a.example", "", false},
		{"a-.example", "", false},
		{"a_b.example", "", false},
		{"bücher.example", "", false},
		{label63 + "a.example", "", false},
		{strings.Repeat("a.", 127) + "aa", "", false},
	} {
		d, err := federation.ParseDomain(tc.in)
		if tc.ok != (err == nil) || d.String() != tc.want {
			t.Errorf("ParseDomain(%q) = %q, %v; want %q, ok %t", tc.in, d, err, tc.want, tc.ok)
		}
		if err != nil && !errors.Is(err, federation.ErrDomain) {
			t.Errorf("ParseDomain(%q) error %v is not ErrDomain", tc.in, err)
		}
		if err != nil && tc.in != "" && strings.Contains(err.Error(), tc.in) {
			t.Errorf("ParseDomain(%q) error %q holds the input", tc.in, err)
		}
	}
	// 253 bytes is the most; 254 is refused.
	at253 := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("a", 61)
	if _, err := federation.ParseDomain(at253); err != nil {
		t.Errorf("ParseDomain(253 bytes) = %v", err)
	}
	if _, err := federation.ParseDomain(at253 + "a"); err == nil {
		t.Error("ParseDomain(254 bytes) was accepted")
	}
}

func TestCoversSubdomains(t *testing.T) {
	t.Parallel()

	d, err := federation.ParseDomain("b.example")
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"b.example": true, "a.b.example": true, "x.y.b.example": true, "B.Example": true,
		"b.example.": true, "ab.example": false, "xb.example": false, "example": false, "b.example.evil": false,
		"": false,
		// not well-formed names are never covered
		".b.example": false, "a..b.example": false, "evil.example:80#.b.example": false,
		"x.com/.b.example": false, "a b.b.example": false, "-a.b.example": false, "a.b.example..": false,
		"1.2.3.4": false, "[::1]": false,
	} {
		if got := d.Covers(host); got != want {
			t.Errorf("Covers(%q) = %t, want %t", host, got, want)
		}
	}
	if !mustDomain(t, "example.com").Covers("1.2.3.example.com") {
		t.Error("a numeric label under a domain is not covered")
	}
	var zero federation.Domain
	if zero.Covers("") || zero.Covers("example") {
		t.Error("the zero Domain covers something")
	}
}

func mustDomain(t *testing.T, s string) federation.Domain {
	t.Helper()
	d, err := federation.ParseDomain(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAdmitTable(t *testing.T) {
	t.Parallel()

	blocked := []federation.Domain{mustDomain(t, "bad.example")}
	allowed := []federation.Domain{mustDomain(t, "good.example"), mustDomain(t, "bad.example")}
	both := federation.NewLists(blocked, allowed)
	for _, tc := range []struct {
		name string
		l    federation.Lists
		host string
		m    federation.Mode
		want federation.Admission
	}{
		{"open, unlisted", both, "other.example", federation.ModeOpen, federation.Admitted},
		{"open, allowed", both, "good.example", federation.ModeOpen, federation.Admitted},
		{"open, blocked", both, "bad.example", federation.ModeOpen, federation.Blocked},
		{"open, under a block", both, "x.bad.example", federation.ModeOpen, federation.Blocked},
		{"allow-list, unlisted", both, "other.example", federation.ModeAllowList, federation.NotListed},
		{"allow-list, allowed", both, "good.example", federation.ModeAllowList, federation.Admitted},
		{"allow-list, under an allowed", both, "a.good.example", federation.ModeAllowList, federation.Admitted},
		{"allow-list, a block under an allowed domain wins", both, "bad.example", federation.ModeAllowList, federation.Blocked},
		{
			"allow-list, blocked under allowed", federation.NewLists(
				[]federation.Domain{mustDomain(t, "x.good.example")}, []federation.Domain{mustDomain(t, "good.example")}),
			"y.x.good.example", federation.ModeAllowList, federation.Blocked,
		},
		{"empty label, open", both, ".good.example", federation.ModeOpen, federation.Malformed},
		{"empty label, allow-list", both, ".good.example", federation.ModeAllowList, federation.Malformed},
		{"double dot, open", both, "a..good.example", federation.ModeOpen, federation.Malformed},
		{"double dot, allow-list", both, "a..good.example", federation.ModeAllowList, federation.Malformed},
		{"port and fragment, open", both, "evil.example:80#.good.example", federation.ModeOpen, federation.Malformed},
		{"port and fragment, allow-list", both, "evil.example:80#.good.example", federation.ModeAllowList, federation.Malformed},
		{"path, open", both, "x.com/.good.example", federation.ModeOpen, federation.Malformed},
		{"path, allow-list", both, "x.com/.good.example", federation.ModeAllowList, federation.Malformed},
		{"empty, open", both, "", federation.ModeOpen, federation.Malformed},
		{"one label, open", both, "localhost", federation.ModeOpen, federation.Admitted},
		{"empty lists, open", federation.Lists{}, "a.example", federation.ModeOpen, federation.Admitted},
		{"empty lists, allow-list", federation.Lists{}, "a.example", federation.ModeAllowList, federation.NotListed},
	} {
		if got := tc.l.Admit(tc.host, tc.m); got != tc.want {
			t.Errorf("%s: Admit(%q, %v) = %v, want %v", tc.name, tc.host, tc.m, got, tc.want)
		}
	}
	if federation.MaxListed != 10000 {
		t.Errorf("MaxListed = %d", federation.MaxListed)
	}
}

func TestNewListsCopies(t *testing.T) {
	t.Parallel()

	blocked := []federation.Domain{mustDomain(t, "bad.example")}
	l := federation.NewLists(blocked, nil)
	blocked[0] = mustDomain(t, "other.example")
	if got := l.Admit("bad.example", federation.ModeOpen); got != federation.Blocked {
		t.Errorf("Admit = %v after the caller changed its slice, want Blocked", got)
	}
}

func TestAdmissionSpellings(t *testing.T) {
	t.Parallel()

	for a, want := range map[federation.Admission]string{
		federation.Admitted: "admitted", federation.Blocked: "blocked", federation.NotListed: "not listed", federation.Malformed: "malformed", 9: "",
	} {
		if a.String() != want {
			t.Errorf("Admission(%d).String() = %q, want %q", a, a.String(), want)
		}
	}
}

func FuzzParseDomain(f *testing.F) {
	for _, s := range []string{"example.social", "Example.Social", "xn--bcher-kva.example", "a..b", "example.", "", "a.b:1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := federation.ParseDomain(s)
		if err != nil {
			if !errors.Is(err, federation.ErrDomain) {
				t.Fatalf("ParseDomain(%q) = %v, not ErrDomain", s, err)
			}
			return
		}
		again, err := federation.ParseDomain(d.String())
		if err != nil || again != d {
			t.Fatalf("ParseDomain(%q) = %q, which parses as %q, %v", s, d, again, err)
		}
		if !d.Covers(d.String()) {
			t.Fatalf("%q does not cover its own string", d)
		}
	})
}

func TestHostKeys(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		host, key string
		ok        bool
	}{
		{"a.b.example", "example.b.a.", true},
		{"A.B.Example.", "example.b.a.", true},
		{"example", "example.", true},
		{"b.example", "example.b.", true},
		{"", "", false},
		{"a..example", "", false},
		{"-a.example", "", false},
		{"bücher.example", "", false},
	} {
		key, ok := federation.HostKey(tc.host)
		if key != tc.key || ok != tc.ok {
			t.Errorf("HostKey(%q) = %q, %t; want %q, %t", tc.host, key, ok, tc.key, tc.ok)
		}
	}
	if k := strings.Repeat("a", 63) + ".example"; len(k) > 253 {
		t.Fatal("test host too long")
	}
	long := strings.Repeat(strings.Repeat("a", 63)+".", 4) + "example"
	if key, ok := federation.HostKey(long); ok || key != "" {
		t.Errorf("HostKey of a name over 253 bytes = %q, %t; want none", key, ok)
	}
}

// TestKeyRangeHoldsTheDomainAndItsSubdomains: the range of a domain's keys
// holds exactly the hosts Covers says it covers.
func TestKeyRangeHoldsTheDomainAndItsSubdomains(t *testing.T) {
	t.Parallel()

	d, err := federation.ParseDomain("b.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Key(); got != "example.b." {
		t.Errorf("Key = %q, want example.b.", got)
	}
	from, to := d.KeyRange()
	if from != "example.b." || to != "example.b/" {
		t.Errorf("KeyRange = %q, %q; want example.b., example.b/", from, to)
	}
	for _, host := range []string{"b.example", "a.b.example", "x.y.b.example", "ab.example", "example", "c.example", "b.example.org", "xb.example"} {
		key, ok := federation.HostKey(host)
		if !ok {
			t.Fatalf("HostKey(%q) refused", host)
		}
		if in := key >= from && key < to; in != d.Covers(host) {
			t.Errorf("%s: in the range %t, Covers %t", host, in, d.Covers(host))
		}
	}
	var zero federation.Domain
	if zero.Key() != "" {
		t.Error("the zero Domain has a key")
	}
	if f, to := zero.KeyRange(); f != "" || to != "" {
		t.Errorf("the zero Domain's KeyRange = %q, %q; want none", f, to)
	}
}
