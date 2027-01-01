// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package logtest_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/logtest"
)

// A record as the operator's log writes them, which names an account by
// a public ID that happens to hold zoe: 24 places in 26 characters of
// base32 make that about one ID in 1,400.
const byPublicID = `{"time":"2026-11-29T00:37:43Z","level":"WARN","msg":"sign-in refused","account":"p6nrm4ivwpo6zoea6th7ezyrnq"}`

func TestNameIn(t *testing.T) {
	for _, tc := range []struct {
		name, log, want string
		found           bool
	}{
		{"a public ID that holds the name", byPublicID, "", false},
		{"no record", "", "", false},
		{"the name as a value", `{"msg":"made","account":"zoe"}`, "zoe", true},
		{"the name in another case", `{"msg":"made","account":"ZoE"}`, "ZoE", true},
		{"the name as a word of a message", `{"msg":"the account zoe was made"}`, "the account zoe was made", true},
		{"the name between non-alphanumeric characters", `{"path":"/u/zoe/edit"}`, "/u/zoe/edit", true},
		{"the name in a group", `{"msg":"x","request":{"user":"zoe"}}`, "zoe", true},
		{"the name in a list", `{"msg":"x","names":["bob","zoe"]}`, "zoe", true},
		{"the name inside a longer word", `{"msg":"zoetrope and amazoes"}`, "", false},
		{"the name beside digits", `{"msg":"2zoe7"}`, "", false},
		{"the name as a key alone", `{"zoe":"x"}`, "", false},
		{"the second of two records", `{"msg":"a"}` + "\n" + `{"msg":"b","who":"zoe"}` + "\n", "zoe", true},
		{"a number", `{"msg":"x","n":12}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := logtest.NameIn(tc.log, "zoe")
			if err != nil {
				t.Fatalf("NameIn: %v", err)
			}
			if found != tc.found || got != tc.want {
				t.Errorf("NameIn = %q, %t; want %q, %t", got, found, tc.want, tc.found)
			}
		})
	}
}

func TestNameInRefuses(t *testing.T) {
	for name, c := range map[string]struct{ log, name string }{
		"a line that is no JSON record": {"pisati: the account zoe was made\n", "zoe"},
		"a record cut short":            {`{"msg":"made","account":"zo`, "zoe"},
		"no name, which proves nothing": {`{"msg":"made"}`, ""},
	} {
		if _, _, err := logtest.NameIn(c.log, c.name); err == nil {
			t.Errorf("%s: NameIn gave no error", name)
		}
	}
}

func TestNameInText(t *testing.T) {
	for text, want := range map[string]bool{
		"The account is deleted.":            false,
		"The account zoe is deleted.":        true,
		"The account ZOE is deleted.":        true,
		"zoe":                                true,
		"p6nrm4ivwpo6zoea6th7ezyrnq":         false,
		"Delete zoetrope with pisati delete": false,
	} {
		if got := logtest.NameInText(text, "zoe"); got != want {
			t.Errorf("NameInText(%q) = %t, want %t", text, got, want)
		}
	}
}

// FuzzNameIn: a value of letters and digits alone, as a public ID is,
// names a name of letters and digits only when it is the name, in some
// case: never by holding it, however it was drawn.
func FuzzNameIn(f *testing.F) {
	f.Add("p6nrm4ivwpo6zoea6th7ezyrnq", "zoe")
	f.Add("zoe", "ZOE")
	f.Add("alice", "alice")
	f.Fuzz(func(t *testing.T, value, name string) {
		if !alphanumeric(value) || !alphanumeric(name) || name == "" {
			return
		}
		record, err := json.Marshal(map[string]string{"account": value})
		if err != nil {
			t.Fatal(err)
		}
		_, found, err := logtest.NameIn(string(record), name)
		if err != nil {
			t.Fatalf("NameIn: %v", err)
		}
		if want := strings.EqualFold(value, name); found != want {
			t.Errorf("NameIn(%q, %q) = %t, want %t", value, name, found, want)
		}
	})
}

// alphanumeric reports whether s holds ASCII letters and digits alone.
func alphanumeric(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}
