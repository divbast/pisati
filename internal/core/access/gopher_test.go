// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package access_test

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// gopherSwitches are the writer's Gopher switch, by the table's words.
var gopherSwitches = map[string]blog.GopherSwitch{"on": blog.GopherOn, "off": blog.GopherOff}

// gopherRow is one line of testdata/gopherrule.txt.
type gopherRow struct {
	name     string
	settings site.Settings
	blog     access.Blog
	read     access.Decision
}

// readGopherTable returns the rows of testdata/gopherrule.txt, and fails
// the test unless they hold every site and blog state exactly once.
func readGopherTable(t *testing.T) []gopherRow {
	t.Helper()
	f, err := os.Open("testdata/gopherrule.txt")
	if err != nil {
		t.Fatalf("open the table: %v", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close the table: %v", err)
		}
	}()
	var rows []gopherRow
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 7 {
			t.Fatalf("line %d has %d fields, want 7: %q", n, len(fields), line)
		}
		key := strings.Join(fields[:6], "-")
		if first, ok := seen[key]; ok {
			t.Fatalf("line %d repeats line %d's case %s", n, first, key)
		}
		seen[key] = n
		rows = append(rows, gopherRow{
			name: key,
			settings: site.Settings{
				MembersOnly: field(t, n, switches, fields[0]),
				Reader:      field(t, n, switches, fields[1]),
			},
			blog: access.Blog{
				Owner:      owner,
				Visibility: field(t, n, visibilities, fields[2]),
				Writer:     field(t, n, writers, fields[3]),
				Standing:   field(t, n, standings, fields[4]),
				Gopher:     field(t, n, gopherSwitches, fields[5]),
			},
			read: field(t, n, decisions, fields[6]),
		})
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read the table: %v", err)
	}
	want := len(switches) * len(switches) * len(visibilities) * len(writers) * len(standings) * len(gopherSwitches)
	if len(rows) != want {
		t.Fatalf("the table has %d cases, want every one of the %d", len(rows), want)
	}
	return rows
}

// TestReadGopherTable: ReadGopher answers each row of the table, whatever
// lock the blog's facts hold; a post that is not published is missing
// wherever its blog is allowed, and a published one answers as its blog.
func TestReadGopherTable(t *testing.T) {
	t.Parallel()
	for _, r := range readGopherTable(t) {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			for _, l := range locks {
				b := r.blog
				b.Lock = l
				if got := access.ReadGopher(r.settings, b); got != r.read {
					t.Errorf("ReadGopher(lock %d) = %#v, want %#v", l, got, r.read)
				}
			}
			if got := access.ReadGopherPost(r.settings, r.blog, published); got != r.read {
				t.Errorf("ReadGopherPost(published) = %#v, want %#v", got, r.read)
			}
			want := r.read
			if _, ok := want.(access.Allowed); ok {
				want = access.Missing{}
			}
			for name, st := range unread {
				if got := access.ReadGopherPost(r.settings, r.blog, st); got != want {
					t.Errorf("ReadGopherPost(%s) = %#v, want %#v", name, got, want)
				}
			}
		})
	}
}

// TestGopherNeverWiderThanTheWeb: whatever ReadGopher allows, ReadBlog
// allows a Stranger with the same answer, so Gopher never shows what the
// web hides from a visitor with no session.
func TestGopherNeverWiderThanTheWeb(t *testing.T) {
	t.Parallel()
	everyCase(func(s site.Settings, b access.Blog, _ access.Asker) {
		for _, g := range gopherSwitches {
			b.Gopher = g
			got := access.ReadGopher(s, b)
			if _, ok := got.(access.Allowed); !ok {
				continue
			}
			if web := access.ReadBlog(s, b, access.Stranger{}); web != got {
				t.Errorf("%+v %+v: ReadGopher = %#v, but a stranger's page is %#v", s, b, got, web)
			}
		}
	})
}

// TestReadGopherRefusesUnknownValues: a value outside its closed set is a
// bug in the caller, so the rule panics rather than guess, even where the
// switch alone would decide.
func TestReadGopherRefusesUnknownValues(t *testing.T) {
	t.Parallel()
	good := access.Blog{
		Owner: owner, Writer: access.WriterActive, Standing: blog.StandingNormal, Visibility: blog.VisibilityPublic,
	}
	tests := map[string]func(){
		"unknown switch": func() {
			b := good
			b.Gopher = 9
			access.ReadGopher(site.Settings{}, b)
		},
		"zero writer, switch off": func() {
			b := good
			b.Writer, b.Gopher = 0, blog.GopherOff
			access.ReadGopher(site.Settings{}, b)
		},
		"zero standing, switch off": func() {
			b := good
			b.Standing, b.Gopher = 0, blog.GopherOff
			access.ReadGopher(site.Settings{}, b)
		},
		"no state": func() { access.ReadGopherPost(site.Settings{}, good, nil) },
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			call()
		})
	}
}
