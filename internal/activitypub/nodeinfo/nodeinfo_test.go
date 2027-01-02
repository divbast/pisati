// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package nodeinfo_test

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/nodeinfo"
)

var update = flag.Bool("update", false, "rewrite the golden files from what the writers give now")

// planted is text put into inputs to see whether an error repeats it.
const planted = "plantedzq"

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil { //nolint:gosec // a golden file is meant to be read
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	want, err := root.ReadFile("golden/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: wrote\n%s\nwant\n%s", name, got, want)
	}
}

func full() nodeinfo.Document {
	return nodeinfo.Document{
		Software: nodeinfo.Software{
			Name:       "pisati",
			Version:    "1.2.3",
			Repository: "https://github.com/pisati-platform/pisati",
			Homepage:   "https://pisati.example/",
		},
		Protocols:         []string{"activitypub"},
		Services:          nodeinfo.Services{Inbound: []string{}, Outbound: []string{"rss2.0"}},
		OpenRegistrations: true,
		Usage: nodeinfo.Usage{
			Users:      nodeinfo.Users{Total: 12, ActiveMonth: 5, ActiveHalfyear: 9},
			LocalPosts: 340,
		},
		NodeName: "A blog host",
	}
}

func minimal() nodeinfo.Document {
	return nodeinfo.Document{
		Software:  nodeinfo.Software{Name: "pisati", Version: "1.2.3"},
		Protocols: []string{"activitypub"},
	}
}

// TestNodeInfoGolden compares what Encode and Discovery write with the
// golden files.
func TestNodeInfoGolden(t *testing.T) {
	for name, d := range map[string]nodeinfo.Document{"full.json.golden": full(), "minimal.json.golden": minimal()} {
		b, err := nodeinfo.Encode(d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		golden(t, name, b)
	}
	b, err := nodeinfo.Discovery("https://pisati.example/nodeinfo/2.1")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "discovery.json.golden", b)
}

// TestEncodeFollowsSchema reads what Encode writes back as plain JSON and
// checks the members the 2.1 schema requires, and their kinds.
func TestEncodeFollowsSchema(t *testing.T) {
	for _, d := range []nodeinfo.Document{full(), minimal()} {
		b, err := nodeinfo.Encode(d)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"version", "software", "protocols", "services", "openRegistrations", "usage", "metadata"} {
			if _, ok := m[k]; !ok {
				t.Errorf("no %q in %s", k, b)
			}
		}
		if m["version"] != "2.1" {
			t.Errorf("version %v, want 2.1", m["version"])
		}
		svc, ok := m["services"].(map[string]any)
		if !ok {
			t.Fatalf("services is %v, want an object", m["services"])
		}
		for _, k := range []string{"inbound", "outbound"} {
			if _, ok := svc[k].([]any); !ok {
				t.Errorf("services.%s is %v, want an array", k, svc[k])
			}
		}
		usage, ok := m["usage"].(map[string]any)
		if !ok {
			t.Fatalf("usage is %v, want an object", m["usage"])
		}
		if _, ok := usage["users"].(map[string]any); !ok {
			t.Errorf("usage.users is %v, want an object", usage["users"])
		}
		if _, ok := m["metadata"].(map[string]any); !ok {
			t.Errorf("metadata is %v, want an object", m["metadata"])
		}
	}
}

// TestEncodeRefusals checks each Document that Encode says it refuses.
func TestEncodeRefusals(t *testing.T) {
	mut := func(f func(*nodeinfo.Document)) nodeinfo.Document {
		d := full()
		f(&d)
		return d
	}
	for name, d := range map[string]nodeinfo.Document{
		"zero":              {},
		"no name":           mut(func(d *nodeinfo.Document) { d.Software.Name = "" }),
		"upper-case name":   mut(func(d *nodeinfo.Document) { d.Software.Name = "Pisati" }),
		"name with a space": mut(func(d *nodeinfo.Document) { d.Software.Name = "pi sati" }),
		"no version":        mut(func(d *nodeinfo.Document) { d.Software.Version = "" }),
		"no protocol":       mut(func(d *nodeinfo.Document) { d.Protocols = nil }),
		"negative total":    mut(func(d *nodeinfo.Document) { d.Usage.Users.Total = -1 }),
		"negative month":    mut(func(d *nodeinfo.Document) { d.Usage.Users.ActiveMonth = -1 }),
		"negative halfyear": mut(func(d *nodeinfo.Document) { d.Usage.Users.ActiveHalfyear = -1 }),
		"negative posts":    mut(func(d *nodeinfo.Document) { d.Usage.LocalPosts = -1 }),
		"text not UTF-8":    mut(func(d *nodeinfo.Document) { d.NodeName = planted + "\xff" }),
	} {
		b, err := nodeinfo.Encode(d)
		if !errors.Is(err, nodeinfo.ErrDocument) || b != nil {
			t.Errorf("%s: %q, %v; want ErrDocument", name, b, err)
			continue
		}
		if strings.Contains(err.Error(), planted) {
			t.Errorf("%s: error text %q repeats the input", name, err)
		}
	}
	if _, err := nodeinfo.Encode(mut(func(d *nodeinfo.Document) { d.Software.Name = "a-1" })); err != nil {
		t.Errorf("a name of letters, digits and a hyphen: %v", err)
	}
}

// TestDiscoveryAddresses checks which addresses Discovery accepts.
func TestDiscoveryAddresses(t *testing.T) {
	for _, h := range []string{"https://a.example/nodeinfo/2.1", "http://localhost:8080/nodeinfo/2.1"} {
		if _, err := nodeinfo.Discovery(h); err != nil {
			t.Errorf("Discovery(%q): %v", h, err)
		}
	}
	for _, h := range []string{"", "/nodeinfo/2.1", "ftp://a.example/x", "https:///x", "https://u@a.example/x", "https://" + planted + "\x7f.example/", "https://a.example/%zz", "mailto:a@b.c"} {
		b, err := nodeinfo.Discovery(h)
		if !errors.Is(err, nodeinfo.ErrDocument) || b != nil {
			t.Errorf("Discovery(%q) = %q, %v; want ErrDocument", h, b, err)
		} else if strings.Contains(err.Error(), planted) {
			t.Errorf("Discovery(%q): error text %q repeats the input", h, err)
		}
	}
}

// TestConstants pins the values a peer matches on.
func TestConstants(t *testing.T) {
	if nodeinfo.Schema21 != "http://nodeinfo.diaspora.software/ns/schema/2.1" || nodeinfo.ContentType != `application/json; profile="http://nodeinfo.diaspora.software/ns/schema/2.1#"` || nodeinfo.DiscoveryContentType != "application/json" {
		t.Errorf("Schema21 %q, ContentType %q, DiscoveryContentType %q", nodeinfo.Schema21, nodeinfo.ContentType, nodeinfo.DiscoveryContentType)
	}
}
