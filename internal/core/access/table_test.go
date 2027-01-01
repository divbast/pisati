// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package access_test

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// The blog's owner and another member, in every case the tests build.
const (
	owner auth.UserID = 1
	other auth.UserID = 2
)

// row is one line of testdata/readrule.txt.
type row struct {
	name     string
	settings site.Settings
	blog     access.Blog
	asker    access.Asker
	read     access.Decision
	feeds    bool
	listed   bool
	sitemap  bool
}

var (
	switches     = map[string]site.Switch{"off": site.Off, "on": site.On}
	visibilities = byName(blog.VisibilityPublic, blog.VisibilityUnlisted,
		blog.VisibilityPassword, blog.VisibilityPrivate)
	writers   = map[string]access.Writer{"active": access.WriterActive, "off": access.WriterOff}
	standings = map[string]blog.Standing{
		"normal": blog.StandingNormal, "hidden": blog.StandingHidden, "suspended": blog.StandingSuspended,
	}
	locks  = map[string]access.Lock{"locked": access.Locked, "unlocked": access.Unlocked}
	askers = map[string]access.Asker{
		"stranger": access.Stranger{},
		"member":   access.Member{User: other},
		"owner":    access.Member{User: owner},
	}
	decisions = map[string]access.Decision{
		"missing":               access.Missing{},
		"sign-in":               access.SignIn{},
		"password":              access.Password{},
		"allowed/private/hide":  access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide},
		"allowed/private/index": access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsIndex},
		"allowed/shared/hide":   access.Allowed{Cache: access.CacheShared, Robots: access.RobotsHide},
		"allowed/shared/index":  access.Allowed{Cache: access.CacheShared, Robots: access.RobotsIndex},
	}
	answers = map[string]bool{"yes": true, "no": false}
)

// readTable returns the rows of testdata/readrule.txt, and fails the
// test unless they hold every blog state and asker exactly once.
func readTable(t *testing.T) []row {
	t.Helper()
	f, err := os.Open("testdata/readrule.txt")
	if err != nil {
		t.Fatalf("open the table: %v", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close the table: %v", err)
		}
	}()
	var rows []row
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 10 && len(fields) != 11 {
			t.Fatalf("line %d has %d fields, want 10 or 11: %q", n, len(fields), line)
		}
		key := strings.Join(fields[:6], "-")
		if first, ok := seen[key]; ok {
			t.Fatalf("line %d repeats line %d's case %s", n, first, key)
		}
		seen[key] = n
		r := row{
			name:     key,
			settings: site.Settings{MembersOnly: field(t, n, switches, fields[0])},
			blog: access.Blog{
				Owner:      owner,
				Writer:     field(t, n, writers, fields[2]),
				Standing:   field(t, n, standings, fields[3]),
				Visibility: field(t, n, visibilities, fields[1]),
				Lock:       field(t, n, locks, fields[4]),
			},
			asker:   field(t, n, askers, fields[5]),
			read:    field(t, n, decisions, fields[6]),
			feeds:   field(t, n, answers, fields[7]),
			listed:  field(t, n, answers, fields[8]),
			sitemap: field(t, n, answers, fields[9]),
		}
		if len(fields) == 11 {
			r.name = fields[10]
		}
		rows = append(rows, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read the table: %v", err)
	}
	want := len(switches) * len(visibilities) * len(writers) * len(standings) * len(locks) * len(askers)
	if len(rows) != want {
		t.Fatalf("the table has %d cases, want every one of the %d", len(rows), want)
	}
	return rows
}

// field returns the value word spells in m, or fails the test.
func field[T any](t *testing.T, line int, m map[string]T, word string) T {
	t.Helper()
	v, ok := m[word]
	if !ok {
		t.Fatalf("line %d: %q is not a word the table knows", line, word)
	}
	return v
}

// everyCase calls f with every combination of the site's members-only
// setting, a blog's visibility, writer, standing and lock, and an asker.
func everyCase(f func(s site.Settings, b access.Blog, a access.Asker)) {
	for _, mo := range switches {
		for _, v := range visibilities {
			for _, w := range writers {
				for _, st := range standings {
					for _, l := range locks {
						for _, a := range askers {
							f(site.Settings{MembersOnly: mo},
								access.Blog{Owner: owner, Writer: w, Standing: st, Visibility: v, Lock: l}, a)
						}
					}
				}
			}
		}
	}
}

// byName returns vs by the names the database, and the table, spell them.
func byName(vs ...blog.Visibility) map[string]blog.Visibility {
	m := make(map[string]blog.Visibility, len(vs))
	for _, v := range vs {
		m[v.String()] = v
	}
	return m
}
