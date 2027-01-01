// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger_test

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

var update = flag.Bool("update", false, "rewrite the golden files from what Encode gives now")

// read returns a file under testdata.
func read(t testing.TB, name string) []byte {
	t.Helper()
	root, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	b, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestJRDGolden decodes the real servers' answers, and checks what Self
// and FollowTemplate find in each.
func TestJRDGolden(t *testing.T) {
	for _, c := range []struct {
		file     string
		subject  string
		aliases  int
		links    int
		self     string
		template string
		hasTmpl  bool
	}{
		{
			"mastodon/alice.json", "acct:alice@mastodon.example", 2, 6, "https://mastodon.example/users/alice",
			"https://mastodon.example/authorize_interaction?uri={uri}", true,
		},
		{"gotosocial/bob.json", "acct:bob@gts.example", 2, 2, "https://gts.example/users/bob", "", false},
	} {
		d, err := webfinger.Decode(read(t, c.file))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if d.Subject != c.subject || len(d.Aliases) != c.aliases || len(d.Links) != c.links {
			t.Errorf("%s: subject %q, %d aliases, %d links", c.file, d.Subject, len(d.Aliases), len(d.Links))
		}
		if self, ok := d.Self(); !ok || self != c.self {
			t.Errorf("%s: Self() = %q, %v; want %q", c.file, self, ok, c.self)
		}
		if tmpl, ok := d.FollowTemplate(); ok != c.hasTmpl || tmpl != c.template {
			t.Errorf("%s: FollowTemplate() = %q, %v; want %q, %v", c.file, tmpl, ok, c.template, c.hasTmpl)
		}
	}
}

// TestJRDRefusals checks that each malformed descriptor is refused, and
// with which error.
func TestJRDRefusals(t *testing.T) {
	for file, want := range map[string]error{
		"duplicate-links.raw":   activitypub.ErrDuplicate,
		"duplicate-in-link.raw": activitypub.ErrDuplicate,
		"trailing.raw":          activitypub.ErrNotJSON,
		"bad-utf8.raw":          activitypub.ErrNotJSON,
		"subject-number.raw":    webfinger.ErrJRD,
		"links-object.raw":      webfinger.ErrJRD,
		"href-array.raw":        webfinger.ErrJRD,
		"alias-number.raw":      webfinger.ErrJRD,
		"array.raw":             webfinger.ErrJRD,
	} {
		d, err := webfinger.Decode(read(t, "shapes/"+file))
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", file, err, want)
		}
		if !reflect.DeepEqual(d, webfinger.JRD{}) {
			t.Errorf("%s: decoded %+v beside an error", file, d)
		}
	}
}

// TestJRDLimits checks the size, depth and item limits the decoder holds.
func TestJRDLimits(t *testing.T) {
	pad := func(n int) []byte {
		return []byte(`{"subject":"` + strings.Repeat("a", n) + `"}`)
	}
	if _, err := webfinger.Decode(pad(64<<10 - 14)); err != nil {
		t.Errorf("a body of exactly 64 KiB: %v", err)
	}
	if _, err := webfinger.Decode(pad(64<<10 - 13)); !errors.Is(err, activitypub.ErrTooLarge) {
		t.Errorf("a body of 64 KiB and a byte: %v, want ErrTooLarge", err)
	}
	deep := func(n int) []byte {
		return []byte(`{"x":` + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + `}`)
	}
	if _, err := webfinger.Decode(deep(32)); err != nil {
		t.Errorf("32 levels: %v", err)
	}
	if _, err := webfinger.Decode(deep(33)); !errors.Is(err, activitypub.ErrTooDeep) {
		t.Errorf("33 levels: %v, want ErrTooDeep", err)
	}
	items := func(n int) []byte {
		return []byte(`{"x":[` + strings.TrimSuffix(strings.Repeat("0,", n), ",") + `]}`)
	}
	if _, err := webfinger.Decode(items(1000)); err != nil {
		t.Errorf("1,000 items: %v", err)
	}
	if _, err := webfinger.Decode(items(1001)); !errors.Is(err, activitypub.ErrTooMany) {
		t.Errorf("1,001 items: %v, want ErrTooMany", err)
	}
}

// TestJRDDecodeShape checks what Decode keeps and ignores.
func TestJRDDecodeShape(t *testing.T) {
	d, err := webfinger.Decode([]byte(`{"subject":"acct:a@b.c","properties":{"x":null},"aliases":[],"links":[` +
		`{"rel":"self","type":"application/activity+json","href":"https://b.c/a","titles":{"en":"x"}},` +
		`{"rel":"r","href":null}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := webfinger.JRD{Subject: "acct:a@b.c", Links: []webfinger.Link{
		{Rel: "self", Type: "application/activity+json", Href: "https://b.c/a"},
		{Rel: "r"},
	}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("Decode = %+v, want %+v", d, want)
	}
	cased, err := webfinger.Decode([]byte(`{"Subject":"x"}`))
	if err != nil || cased.Subject != "" {
		t.Errorf("a member name is case sensitive; Subject read as %q, %v", cased.Subject, err)
	}
}

// TestSelfAndFollowTemplate checks which link each of them picks.
func TestSelfAndFollowTemplate(t *testing.T) {
	const ap = "application/activity+json"
	ld := `application/ld+json; profile="https://www.w3.org/ns/activitystreams"`
	d := webfinger.JRD{Links: []webfinger.Link{
		{Rel: webfinger.RelProfile, Type: "text/html", Href: "https://h/profile"},
		{Rel: webfinger.RelSelf, Type: "text/html", Href: "https://h/html"},
		{Rel: webfinger.RelSelf, Type: ap},
		{Rel: webfinger.RelSelf, Type: ld, Href: "https://h/ld"},
		{Rel: webfinger.RelSelf, Type: ap, Href: "https://h/second"},
		{Rel: webfinger.RelSubscribe, Template: "https://h/sub?uri={uri}"},
		{Rel: webfinger.RelFollowIntent},
		{Rel: webfinger.RelFollowIntent, Template: "https://h/follow?object={object}"},
	}}
	if got, ok := d.Self(); !ok || got != "https://h/ld" {
		t.Errorf("Self() = %q, %v; want the first self link with an ActivityPub type and an href", got, ok)
	}
	if got, ok := d.FollowTemplate(); !ok || got != "https://h/follow?object={object}" {
		t.Errorf("FollowTemplate() = %q, %v; want the Follow intent", got, ok)
	}
	d.Links = d.Links[:6]
	if got, ok := d.FollowTemplate(); !ok || got != "https://h/sub?uri={uri}" {
		t.Errorf("FollowTemplate() without an intent = %q, %v; want the subscribe template", got, ok)
	}
	d.Links = d.Links[:2]
	if got, ok := d.Self(); ok || got != "" {
		t.Errorf("Self() with no ActivityPub link = %q, %v", got, ok)
	}
	if got, ok := d.FollowTemplate(); ok || got != "" {
		t.Errorf("FollowTemplate() with no template = %q, %v", got, ok)
	}
	if _, ok := (webfinger.JRD{}).Self(); ok {
		t.Error("the zero JRD has a self link")
	}
}

func goldenJRDs() []struct {
	name string
	doc  webfinger.JRD
} {
	return []struct {
		name string
		doc  webfinger.JRD
	}{
		{"blog", webfinger.JRD{
			Subject: "acct:b1@blog.example",
			Aliases: []string{"https://blog.example/b1/", "https://blog.example/users/b1"},
			Links: []webfinger.Link{
				{Rel: webfinger.RelProfile, Type: "text/html", Href: "https://blog.example/b1/"},
				{Rel: webfinger.RelSelf, Type: "application/activity+json", Href: "https://blog.example/users/b1"},
			},
		}},
		{"subject-only", webfinger.JRD{Subject: "https://blog.example/b1/"}},
		{"empty", webfinger.JRD{}},
	}
}

// TestEncodeGolden compares what Encode writes with the golden files, and
// checks that each decodes back to its value.
func TestEncodeGolden(t *testing.T) {
	for _, g := range goldenJRDs() {
		got, err := webfinger.Encode(g.doc)
		if err != nil {
			t.Errorf("%s: %v", g.name, err)
			continue
		}
		path := filepath.Join("testdata", "golden", g.name+".json.golden")
		if *update {
			if err := os.WriteFile(path, got, 0o644); err != nil { //nolint:gosec // a golden file is meant to be read
				t.Fatal(err)
			}
		}
		if want := read(t, "golden/"+g.name+".json.golden"); !bytes.Equal(got, want) {
			t.Errorf("%s: Encode wrote\n%s\nwant\n%s", g.name, got, want)
		}
		back, err := webfinger.Decode(got)
		if err != nil || !reflect.DeepEqual(back, g.doc) {
			t.Errorf("%s: decoded %+v, %v; want %+v", g.name, back, err, g.doc)
		}
	}
	if _, err := webfinger.Encode(webfinger.JRD{Subject: "acct:\xff@b.c"}); !errors.Is(err, webfinger.ErrJRD) {
		t.Errorf("Encode of text that is not UTF-8: %v, want ErrJRD", err)
	}
}
