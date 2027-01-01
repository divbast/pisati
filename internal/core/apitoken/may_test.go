// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// The blogs the table's grants reach when they reach only some: blog 1
// is in reach and blog 3 is not.
const (
	blogIn  int64 = 1
	blogOut int64 = 3
)

var (
	actions = map[string]apitoken.Action{
		"draft":  apitoken.ActDraft,
		"self":   apitoken.ActSelf,
		"read":   apitoken.ActRead,
		"create": apitoken.ActCreate,
		"update": apitoken.ActUpdate,
		"delete": apitoken.ActDelete,
	}
	verdicts = map[string]apitoken.Verdict{
		"allowed":      apitoken.Allowed,
		"no-scope":     apitoken.NoScope,
		"out-of-reach": apitoken.OutOfReach,
	}
	// targets gives, for each word of the table's on field, the reach of
	// the grant and what the action is done on.
	targets = map[string]struct {
		reach apitoken.Reach
		on    apitoken.On
	}{
		"any": {apitoken.OnlyBlogs(blogIn, 2), apitoken.AnyBlog{}},
		"in":  {apitoken.OnlyBlogs(blogIn, 2), apitoken.Blog{ID: blogIn}},
		"out": {apitoken.OnlyBlogs(blogIn, 2), apitoken.Blog{ID: blogOut}},
		"all": {apitoken.AllBlogs(), apitoken.Blog{ID: blogOut}},
	}
	// letters spells each scope in the table's scopes field, in the order
	// of the field's five places.
	letters = []struct {
		letter byte
		scope  apitoken.Scope
	}{
		{'r', apitoken.ScopeRead},
		{'c', apitoken.ScopeCreate},
		{'u', apitoken.ScopeUpdate},
		{'d', apitoken.ScopeDelete},
		{'f', apitoken.ScopeDraft},
	}
)

// mayRow is one line of testdata/may.txt.
type mayRow struct {
	line   int
	name   string
	act    apitoken.Action
	grant  apitoken.Grant
	on     apitoken.On
	answer string
}

// readMay returns the rows of testdata/may.txt, and fails the test
// unless they hold every action, set of scopes and thing acted on
// exactly once.
func readMay(t *testing.T) []mayRow {
	t.Helper()
	f, err := os.Open("testdata/may.txt")
	if err != nil {
		t.Fatalf("open the table: %v", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close the table: %v", err)
		}
	}()
	var rows []mayRow
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 4 {
			t.Fatalf("line %d has %d fields, want 4: %q", n, len(fields), line)
		}
		key := strings.Join(fields[:3], "-")
		if first, ok := seen[key]; ok {
			t.Fatalf("line %d repeats line %d's case %s", n, first, key)
		}
		seen[key] = n
		tg := word(t, n, targets, fields[2])
		r := mayRow{
			line:   n,
			name:   key,
			act:    word(t, n, actions, fields[0]),
			grant:  apitoken.Grant{Scopes: scopes(t, n, fields[1]), Reach: tg.reach},
			on:     tg.on,
			answer: fields[3],
		}
		if r.answer != "panic" {
			word(t, n, verdicts, r.answer)
		}
		rows = append(rows, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read the table: %v", err)
	}
	// Every action, with each of the 32 sets of the five scopes, on each
	// of the four things.
	if want := len(actions) * (1 << len(letters)) * len(targets); len(rows) != want {
		t.Fatalf("the table has %d cases, want every one of the %d", len(rows), want)
	}
	return rows
}

// scopes returns the set of scopes a line's scopes field spells, five
// places each holding its scope's letter or -, or fails the test. The
// empty set is the zero Scopes, which NewScopes never makes.
func scopes(t *testing.T, line int, field string) apitoken.Scopes {
	t.Helper()
	if len(field) != len(letters) {
		t.Fatalf("line %d: scopes %q is not %d places", line, field, len(letters))
	}
	var in []apitoken.Scope
	for i, l := range letters {
		switch field[i] {
		case l.letter:
			in = append(in, l.scope)
		case '-':
		default:
			t.Fatalf("line %d: scopes %q holds %q in place %d, want %q or -", line, field, field[i], i+1, l.letter)
		}
	}
	if len(in) == 0 {
		return apitoken.Scopes{}
	}
	s, err := apitoken.NewScopes(in...)
	if err != nil {
		t.Fatalf("line %d: NewScopes(%v): %v", line, in, err)
	}
	return s
}

// word returns the value w spells in m, or fails the test.
func word[T any](t *testing.T, line int, m map[string]T, w string) T {
	t.Helper()
	v, ok := m[w]
	if !ok {
		t.Fatalf("line %d: %q is not a known word", line, w)
	}
	return v
}

// TestMayTable: May answers every line of testdata/may.txt as the line
// says, panicking exactly where it says panic.
func TestMayTable(t *testing.T) {
	for _, r := range readMay(t) {
		t.Run(r.name, func(t *testing.T) {
			got, panicked := may(r.grant, r.act, r.on)
			switch {
			case r.answer == "panic" && !panicked:
				t.Errorf("line %d: May = %d, want a panic", r.line, got)
			case r.answer != "panic" && panicked:
				t.Errorf("line %d: May panicked, want %s", r.line, r.answer)
			case r.answer != "panic" && got != verdicts[r.answer]:
				t.Errorf("line %d: May = %d, want %s", r.line, got, r.answer)
			}
		})
	}
}

// TestScopeIsCheckedBeforeTheBlog: a grant without the action's scope is
// told NoScope, whether the blog is in its reach or not, and whatever is
// acted on, so the answer tells nothing about any blog.
func TestScopeIsCheckedBeforeTheBlog(t *testing.T) {
	readOnly, err := apitoken.NewScopes(apitoken.ScopeRead)
	if err != nil {
		t.Fatalf("NewScopes: %v", err)
	}
	g := apitoken.Grant{Scopes: readOnly, Reach: apitoken.OnlyBlogs(blogIn)}
	for _, on := range []apitoken.On{apitoken.Blog{ID: blogIn}, apitoken.Blog{ID: blogOut}, nil} {
		for _, act := range []apitoken.Action{apitoken.ActCreate, apitoken.ActUpdate, apitoken.ActDelete} {
			if got := apitoken.May(g, act, on); got != apitoken.NoScope {
				t.Errorf("May(read only, %d, %#v) = %d, want NoScope", act, on, got)
			}
		}
	}
}

// TestMayPanicsOnBugs: an action that is none of the constants, or
// nothing acted on when the scope is held, is a bug in the caller.
func TestMayPanicsOnBugs(t *testing.T) {
	all, err := apitoken.NewScopes(apitoken.ScopeRead, apitoken.ScopeCreate, apitoken.ScopeUpdate, apitoken.ScopeDelete)
	if err != nil {
		t.Fatalf("NewScopes: %v", err)
	}
	g := apitoken.Grant{Scopes: all, Reach: apitoken.AllBlogs()}
	for _, tc := range []struct {
		name string
		act  apitoken.Action
		on   apitoken.On
	}{
		{"the zero action", 0, apitoken.AnyBlog{}},
		{"an action past the last", apitoken.ActDraft + 1, apitoken.AnyBlog{}},
		{"nothing acted on", apitoken.ActRead, nil},
		{"nothing acted on by self", apitoken.ActSelf, nil},
	} {
		if got, panicked := may(g, tc.act, tc.on); !panicked {
			t.Errorf("%s: May = %d, want a panic", tc.name, got)
		}
	}
}

// may returns May's answer, or reports that it panicked.
func may(g apitoken.Grant, act apitoken.Action, on apitoken.On) (got apitoken.Verdict, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return apitoken.May(g, act, on), false
}

func TestDraftAloneNeverPublishes(t *testing.T) {
	scopes, err := apitoken.NewScopes(apitoken.ScopeDraft)
	if err != nil {
		t.Fatal(err)
	}
	grant := apitoken.Grant{Scopes: scopes, Reach: apitoken.AllBlogs()}
	for _, act := range []apitoken.Action{apitoken.ActCreate, apitoken.ActRead, apitoken.ActDelete, apitoken.ActUpdate} {
		if got := apitoken.May(grant, act, apitoken.Blog{ID: 1}); got != apitoken.NoScope {
			t.Errorf("May(%d) = %d, want NoScope", act, got)
		}
	}
	if got := apitoken.May(grant, apitoken.ActDraft, apitoken.Blog{ID: 1}); got != apitoken.Allowed {
		t.Errorf("May(ActDraft) = %d, want Allowed", got)
	}
}

func TestCreateCoversDraft(t *testing.T) {
	scopes, err := apitoken.NewScopes(apitoken.ScopeCreate)
	if err != nil {
		t.Fatal(err)
	}
	grant := apitoken.Grant{Scopes: scopes, Reach: apitoken.AllBlogs()}
	if got := apitoken.May(grant, apitoken.ActDraft, apitoken.Blog{ID: 1}); got != apitoken.Allowed {
		t.Errorf("May(ActDraft) = %d, want Allowed", got)
	}
}
