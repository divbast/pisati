// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

func pid(t *testing.T, seed byte) account.PublicID {
	t.Helper()
	var b [16]byte
	for i := range b {
		b[i] = seed + byte(i)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func addrs(t *testing.T) federation.Addresses {
	t.Helper()
	a, err := federation.NewAddresses("https://example.social")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func number(t *testing.T, n int64) federation.ObjectNumber {
	t.Helper()
	o, ok := federation.ParseObjectNumber(n)
	if !ok {
		t.Fatalf("ParseObjectNumber(%d) refused", n)
	}
	return o
}

func TestNewAddressesTable(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"https://example.social", "https://a.b.example", "https://192.0.2.1"} {
		if _, err := federation.NewAddresses(s); err != nil {
			t.Errorf("NewAddresses(%q) = %v", s, err)
		}
	}
	for _, s := range []string{
		"", "http://example.social", "https://example.social/", "https://example.social:8443",
		"https://example.social/x", "https://u@example.social", "https://example.social?a=1", "https://example.social#f",
		"example.social", "https://", "::",
	} {
		_, err := federation.NewAddresses(s)
		if !errors.Is(err, federation.ErrOrigin) {
			t.Errorf("NewAddresses(%q) = %v, want ErrOrigin", s, err)
		} else if s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("NewAddresses(%q) error holds the input", s)
		}
	}
}

func TestBuilders(t *testing.T) {
	t.Parallel()

	a := addrs(t)
	b, p := pid(t, 1), pid(t, 50)
	o := a.Object(b, p, number(t, 7))
	actor := a.Actor(b)
	at := time.UnixMilli(1700000000123).UTC()
	for _, tc := range []struct{ name, got, want string }{
		{"SiteActor", a.SiteActor(), "https://example.social/actor"},
		{"SiteKey", a.SiteKey(), "https://example.social/actor#main-key"},
		{"SharedInbox", a.SharedInbox(), "https://example.social/inbox"},
		{"Actor", actor, "https://example.social/users/" + b.String()},
		{"Key", a.Key(b), actor + "#main-key"},
		{"Inbox", a.Inbox(b), actor + "/inbox"},
		{"Outbox", a.Outbox(b), actor + "/outbox"},
		{"Followers", a.Followers(b), actor + "/followers"},
		{"Following", a.Following(b), actor + "/following"},
		{"Object", o, actor + "/posts/" + p.String() + "/7"},
		{"CreateID", a.CreateID(o), o + "#create"},
		{"UpdateID", a.UpdateID(o, at), o + "#update-1700000000123"},
		{"DeleteID", a.DeleteID(o), o + "#delete"},
		{"ActorUpdateID", a.ActorUpdateID(actor, at), actor + "#update-1700000000123"},
		{"ActorDeleteID", a.ActorDeleteID(actor), actor + "#delete"},
		// the first 16 bytes of sha256("x"), in hex
		{"AcceptID", a.AcceptID(actor, "x"), actor + "#accept-2d711642b726b04401627ca9fbac32f5"},
		{"RejectID", a.RejectID(actor, "x"), actor + "#reject-2d711642b726b04401627ca9fbac32f5"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	if a.AcceptID(actor, "x") == a.AcceptID(actor, "y") {
		t.Error("two follows share an Accept ID")
	}
}

func TestPatternsMatchTheBuilders(t *testing.T) {
	t.Parallel()

	for name, got := range map[string]string{
		federation.PatternActor: "/users/{blog}", federation.PatternInbox: "/users/{blog}/inbox",
		federation.PatternOutbox: "/users/{blog}/outbox", federation.PatternFollowers: "/users/{blog}/followers",
		federation.PatternFollowing: "/users/{blog}/following",
		federation.PatternObject:    "/users/{blog}/posts/{post}/{n}",
		federation.PathSiteActor:    "/actor", federation.PathSharedInbox: "/inbox",
		federation.PathWebFinger: "/.well-known/webfinger", federation.PathNodeInfoWellKnown: "/.well-known/nodeinfo",
		federation.PathNodeInfo: "/nodeinfo/2.1",
	} {
		if name != got {
			t.Errorf("pattern %q, want %q", name, got)
		}
	}
}

func TestAddressesRoundTrip(t *testing.T) {
	t.Parallel()

	a := addrs(t)
	other, err := federation.NewAddresses("https://other.example")
	if err != nil {
		t.Fatal(err)
	}
	b, p := pid(t, 1), pid(t, 50)
	n := number(t, 12345)
	o := a.Object(b, p, n)
	ref, ok := a.ParseObject(o)
	if !ok || ref != (federation.ObjectRef{Blog: b, Post: p, Number: n}) {
		t.Fatalf("ParseObject(Object) = %+v, %t", ref, ok)
	}
	if got, ok := a.ParseActor(a.Actor(b)); !ok || got != b {
		t.Fatalf("ParseActor(Actor) = %v, %t", got, ok)
	}
	if !a.IsSiteActor(a.SiteActor()) || a.IsSiteActor(a.SiteActor()+"/") || a.IsSiteActor(other.SiteActor()) ||
		a.IsSiteActor(a.SiteKey()) || a.IsSiteActor("") {
		t.Error("IsSiteActor is wrong")
	}
	actor := a.Actor(b)
	for name, in := range map[string]string{
		"another origin":   other.Actor(b),
		"a fragment":       actor + "#main-key",
		"a trailing slash": actor + "/",
		"an empty":         "",
		"an inbox":         a.Inbox(b),
		"a bad id":         a.Actor(b)[:len(actor)-1],
		"upper case":       strings.ToUpper(actor),
		"a query":          actor + "?a=1",
		"the site's actor": a.SiteActor(),
		"http":             "http://example.social/users/" + b.String(),
		"a port":           "https://example.social:443/users/" + b.String(),
		"the bare users":   "https://example.social/users/",
		"the zero id":      "https://example.social/users/aaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		if got, ok := a.ParseActor(in); ok {
			t.Errorf("ParseActor(%s) = %v, want false", name, got)
		}
	}
	for name, in := range map[string]string{
		"another origin":   other.Object(b, p, n),
		"a fragment":       o + "#create",
		"a trailing slash": o + "/",
		"number 0":         actor + "/posts/" + p.String() + "/0",
		"a leading zero":   actor + "/posts/" + p.String() + "/07",
		"a plus":           actor + "/posts/" + p.String() + "/+7",
		"a negative":       actor + "/posts/" + p.String() + "/-7",
		"too big":          actor + "/posts/" + p.String() + "/9223372036854775808",
		"not a number":     actor + "/posts/" + p.String() + "/x",
		"no number":        actor + "/posts/" + p.String(),
		"a bad post":       actor + "/posts/short/7",
		"a bad blog":       "https://example.social/users/short/posts/" + p.String() + "/7",
		"an actor":         actor,
		"another word":     actor + "/notes/" + p.String() + "/7",
		"an extra part":    o + "/1",
		"a query":          o + "?a=1",
	} {
		if got, ok := a.ParseObject(in); ok {
			t.Errorf("ParseObject(%s) = %+v, want false", name, got)
		}
	}
	if _, ok := a.ParseObject(actor + "/posts/" + p.String() + "/9223372036854775807"); !ok {
		t.Error("the largest number was refused")
	}
}

func TestObjectNumbers(t *testing.T) {
	t.Parallel()

	for _, n := range []int64{-1, 0} {
		if got, ok := federation.ParseObjectNumber(n); ok || got != (federation.ObjectNumber{}) {
			t.Errorf("ParseObjectNumber(%d) = %v, %t", n, got, ok)
		}
	}
	one := number(t, 1)
	if one.Next() != number(t, 2) || one.Int64() != 1 {
		t.Errorf("Next of 1 = %v", one.Next())
	}
	largest := number(t, 1<<63-1)
	if largest.Next() != largest {
		t.Error("Next past the largest number moved")
	}
}

func TestActivityIDsAreStable(t *testing.T) {
	t.Parallel()

	a, b := addrs(t), addrs(t)
	o := a.Object(pid(t, 1), pid(t, 50), number(t, 3))
	at := time.UnixMilli(5).UTC()
	if a.CreateID(o) != b.CreateID(o) || a.UpdateID(o, at) != b.UpdateID(o, at.In(time.FixedZone("x", 3600))) ||
		a.AcceptID("act", "f") != b.AcceptID("act", "f") || a.RejectID("act", "f") != b.RejectID("act", "f") {
		t.Error("a second delivery carries another ID")
	}
	if a.UpdateID(o, at) == a.UpdateID(o, at.Add(time.Millisecond)) {
		t.Error("two revisions share an Update ID")
	}
	if a.AcceptID("act", "f") == a.RejectID("act", "f") {
		t.Error("Accept and Reject share an ID")
	}
}

func FuzzParseObject(f *testing.F) {
	a, err := federation.NewAddresses("https://example.social")
	if err != nil {
		f.Fatal(err)
	}
	var seed [16]byte
	seed[0] = 1
	id, err := account.NewPublicID(seed)
	if err != nil {
		f.Fatal(err)
	}
	n, _ := federation.ParseObjectNumber(9)
	f.Add(a.Object(id, id, n))
	f.Add(a.Actor(id))
	f.Add("https://example.social/users/x/posts/y/0")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		if ref, ok := a.ParseObject(s); ok {
			if got := a.Object(ref.Blog, ref.Post, ref.Number); got != s {
				t.Fatalf("ParseObject(%q) builds back as %q", s, got)
			}
		}
		if blog, ok := a.ParseActor(s); ok {
			if got := a.Actor(blog); got != s {
				t.Fatalf("ParseActor(%q) builds back as %q", s, got)
			}
		}
	})
}
