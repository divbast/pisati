// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package logtest finds a name in what Pisati wrote, for the tests that
// check that no record names an account by its username. It looks at
// whole values, never at the text as a whole: a value names a name when
// it is the name, in any case, or holds it as a word of its own, between
// characters that are no letter or digit. So a public ID, 26 letters and
// digits drawn at random, never names a name by chance, as it would when
// a test looked for the name anywhere in the text.
package logtest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// maxRecord is the longest record NameIn reads, far past any the log
// writes.
const maxRecord = 1 << 20

// NameIn returns the first value of the records log holds that names
// name, as the package says, and true; or false when none does. log is
// what the operator's log wrote: one JSON record a line. Each record's
// values are looked at, in its groups and lists too, never its keys,
// which the code fixes; a number is looked at as it is written. A line
// that is not one JSON record, and an empty name, which proves nothing,
// are errors.
func NameIn(log, name string) (string, bool, error) {
	if name == "" {
		return "", false, errors.New("logtest.NameIn was given no name to look for")
	}
	word := wordOf(name)
	sc := bufio.NewScanner(strings.NewReader(log))
	sc.Buffer(make([]byte, 0, 64<<10), maxRecord)
	for sc.Scan() {
		d := json.NewDecoder(strings.NewReader(sc.Text()))
		d.UseNumber()
		var record map[string]any
		if err := d.Decode(&record); err != nil {
			return "", false, fmt.Errorf("a line of the log is not a JSON record: %w", err)
		}
		if d.More() {
			return "", false, errors.New("a line of the log holds more than one JSON record")
		}
		if v, found := valueNaming(record, word); found {
			return v, true, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", false, fmt.Errorf("the log cannot be read: %w", err)
	}
	return "", false, nil
}

// NameInText reports whether text, a plain line a command wrote, names
// name: is it, in any case, or holds it as a word of its own.
func NameInText(text, name string) bool {
	return name != "" && wordOf(name).MatchString(text)
}

// wordOf returns what matches name, in any case, as a value of its own or
// a word of one: not beside a letter or a digit.
func wordOf(name string) *regexp.Regexp {
	// The name is quoted, so the expression is always one.
	return regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])` + regexp.QuoteMeta(name) + `(?:[^\p{L}\p{N}]|$)`)
}

// valueNaming returns the first value under v that word matches, its
// keys in order, and true; false when none does.
func valueNaming(v any, word *regexp.Regexp) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, word.MatchString(v)
	case json.Number:
		return v.String(), word.MatchString(v.String())
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if s, found := valueNaming(v[k], word); found {
				return s, true
			}
		}
	case []any:
		for _, e := range v {
			if s, found := valueNaming(e, word); found {
				return s, true
			}
		}
	}
	return "", false
}
