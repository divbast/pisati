// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/pisati-platform/pisati/internal/explain"
)

// inOtherCase reports whether doc, a file decoded into a map, which keeps
// keys as written, holds a table or a key that go-toml would match to a
// section or a setting though it is spelt otherwise: in another case,
// which strings.ToLower, as go-toml lowers a key to match it, makes the
// settings table's. It looks at the sections in the order of their names,
// as fromMap does, so that a file is looked at the same way each time,
// never in a map's order, which Go draws anew each time.
func inOtherCase(doc map[string]any) bool {
	for _, name := range slices.Sorted(maps.Keys(doc)) {
		v := doc[name]
		section := strings.ToLower(name)
		if !knownSection(section) {
			continue
		}
		if name != section {
			return true
		}
		table, ok := v.(map[string]any)
		if !ok {
			continue // a section that holds no table holds no key either
		}
		for key := range table {
			if lower := strings.ToLower(key); lower != key && knownSetting(section+"."+lower) {
				return true
			}
		}
	}
	return false
}

// fromMap returns the layer doc, the file name decoded into a map, gives:
// each section and setting spelt exactly as the settings table spells it.
// It returns an error wrapping ErrUnknown for each table or key spelt any
// other way, named as written with the file, a table once for all it
// holds; an error wrapping ErrInvalid for each value not of its setting's
// type; and the keys of the settings that a key in another case would
// set, which, since that key is reported, are not to be reported missing.
func fromMap(name string, doc map[string]any) (l layer, unknown, wrongType []error, otherCase map[string]bool) {
	otherCase = make(map[string]bool)
	for _, tableName := range slices.Sorted(maps.Keys(doc)) {
		table, isTable := doc[tableName].(map[string]any)
		section := strings.ToLower(tableName)
		if tableName != section || !knownSection(section) {
			unknown = append(unknown, unknownTopLevel(name, tableName, section, doc[tableName], isTable))
			if knownSection(section) {
				markOtherCase(otherCase, section, doc[tableName])
			}
			continue
		}
		if !isTable {
			wrongType = append(wrongType, explain.New(ErrInvalid, "the configuration file %q has %s at its top "+
				"level, but %s is one table of settings. Write it as one table, [%s], with its settings in it. %s",
				name, notTable(tableName, doc[tableName]), tableName, tableName, notUsed))
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(table)) {
			if knownSetting(section + "." + key) {
				continue
			}
			s := section + "." + strings.ToLower(key)
			unknown = append(unknown, unknownName(name, aKey, tableName+"."+key, s))
			if knownSetting(s) {
				otherCase[s] = true
			}
		}
	}
	l, wrongTypes := readSettings(name, doc)
	wrongType = append(wrongType, wrongTypes...)
	return l, unknown, wrongType, otherCase
}

// unknownTopLevel returns the problem of the top-level entry tableName
// of the file name, which is not a known section spelt in lower case:
// value is what it holds, and isTable says whether that is a table.
// section is tableName in lower case.
func unknownTopLevel(name, tableName, section string, value any, isTable bool) error {
	switch {
	case isTable:
		return unknownName(name, aTable, tableName, section)
	case knownSection(section):
		// Fixing the case alone would give a table's name a value
		// that is no table.
		return explain.New(ErrUnknown, "the configuration file %q has %s at its top "+
			"level, but Pisati takes only tables there, with names in lower case. Write it as one table, "+
			"[%s], with its settings in it", name, notTable(strconv.Quote(tableName), value), section)
	default:
		return unknownName(name, aKey, tableName, section)
	}
}

// markOtherCase records in otherCase each setting of the known section
// that value, a table or an array of tables under a misspelt name, holds
// in another case.
func markOtherCase(otherCase map[string]bool, section string, value any) {
	for _, t := range tablesOf(value) {
		for key := range t {
			if s := section + "." + strings.ToLower(key); knownSetting(s) {
				otherCase[s] = true
			}
		}
	}
}

// readSettings returns the layer that the known sections of doc give,
// and an error for each value of the wrong type, in the file name.
func readSettings(name string, doc map[string]any) (l layer, wrongType []error) {
	for _, s := range settings() {
		section, key, _ := strings.Cut(s.key, ".")
		// A section that holds no table, refused above, gives no setting.
		table, ok := doc[section].(map[string]any)
		v, given := table[key]
		if !ok || !given {
			continue
		}
		if !fromValue(&l, s, v) {
			takes := "one value in quotes"
			if _, ok := s.kind.(list); ok {
				takes = `a list of values in quotes, such as ["192.0.2.1"]`
			}
			wrongType = append(wrongType, explain.New(ErrInvalid, "the configuration file %q gives the setting %s a "+
				"value of the wrong type: it takes %s. Pisati does not show the value, as it may be a secret. %s",
				name, s.key, takes, notUsed))
		}
	}
	return l, wrongType
}

// notTable names what the file holds at its top level under name, which
// is no table: an array of tables, as [[name]] or name = [{…}] make it,
// or a key with a value of another kind.
func notTable(name string, v any) string {
	if _, ok := v.([]any); ok && len(tablesOf(v)) > 0 {
		return "an array of tables named " + name
	}
	return "the key " + name
}

// notUsed says what Pisati does with a file whose value is of the wrong
// type.
const notUsed = "Pisati uses none of the file's settings until it is fixed"

// What unknownName calls a name the file holds.
const (
	aKey   = "key"
	aTable = "table"
)

// unknownName is the problem of written, a table or a key, as what says,
// that the file name holds, which is no table or setting as the settings
// table spells them. lower is written in lower case: when that is a table
// or a setting of Pisati's, the problem is the case alone.
func unknownName(name, what, written, lower string) error {
	if knownSection(lower) || knownSetting(lower) {
		return explain.New(ErrUnknown, "the configuration file %q has the %s %q, but Pisati's tables and keys are written "+
			"in lower case. Write it as %s", name, what, written, lower)
	}
	setting := "setting"
	if what == aTable {
		setting = "table"
	}
	return explain.New(ErrUnknown, "the configuration file %q has the %s %q, but Pisati has no %s of that name. Check its "+
		"spelling, or remove it", name, what, written, setting)
}

// tablesOf returns the tables v holds, as go-toml decoded it into a map:
// v itself when it is a table, the tables among its items when it is an
// array of them, such as [[SERVER]] makes, and none otherwise.
func tablesOf(v any) []map[string]any {
	switch v := v.(type) {
	case map[string]any:
		return []map[string]any{v}
	case []any:
		var tables []map[string]any
		for _, item := range v {
			if t, ok := item.(map[string]any); ok {
				tables = append(tables, t)
			}
		}
		return tables
	}
	return nil
}

// fromValue sets s in l to v, a value go-toml decoded into a map, and
// reports whether v is of s's type: a string, or for a list an array of
// strings. A refused setting takes any value, which it never reads.
func fromValue(l *layer, s setting, v any) bool {
	switch k := s.kind.(type) {
	case text:
		str, ok := v.(string)
		if ok {
			*k.field(l) = &str
		}
		return ok
	case list:
		values, ok := v.([]any)
		items := make([]string, 0, len(values))
		for _, value := range values {
			item, isString := value.(string)
			ok = ok && isString
			items = append(items, item)
		}
		if ok {
			*k.field(l) = &items
		}
		return ok
	case refused:
		given := ""
		*k.field(l) = &given
		return true
	}
	return false
}

// knownPrefix returns the longest start of path, a key's parts, that
// names a section or a setting as the settings table spells them: its
// section, then the setting in it; none when its first part is no
// section.
func knownPrefix(path []string) []string {
	n := 0
	if len(path) > 0 && knownSection(path[0]) {
		n = 1
		if len(path) > 1 && knownSetting(path[0]+"."+path[1]) {
			n = 2
		}
	}
	return path[:n]
}

// knownSection reports whether name is a section the settings table
// spells, exactly.
func knownSection(name string) bool {
	return slices.ContainsFunc(settings(), func(s setting) bool {
		section, _, _ := strings.Cut(s.key, ".")
		return section == name
	})
}

// knownSetting reports whether key, section.name, is a setting the
// settings table spells, exactly.
func knownSetting(key string) bool {
	return slices.ContainsFunc(settings(), func(s setting) bool { return s.key == key })
}

// failedKey returns the key of the expression data fails to decode in, as
// TOML, at offset at, with the table that holds it: as much of the key as
// reads, or the table alone when no key does or the failure is in a
// comment. go-toml's errors name no key for text that does not parse, and
// for a key given twice only the key as its table holds it.
//
// Every expression before the one that fails is valid TOML, so a scan that
// follows only lines, strings, brackets and comments finds where each
// starts, and so where the failing one does and the table it is in.
func failedKey(data []byte, at int) []string {
	start, header := expressionAt(data, at)
	var table []string
	if header >= 0 {
		table = headerKey(data[header:])
	}
	rest := data[start:]
	switch {
	case len(rest) == 0 || rest[0] == '#':
		return table
	case rest[0] == '[':
		return headerKey(rest)
	}
	return append(table, keyParts(rest)...)
}

// unknownKey returns the whole key of an unknown key go-toml names as key
// at offset at of data. go-toml names a key whole, from the start of its
// expression, but one inside an inline table relative to that table:
// there, inside the expression, it is put after the expression's own key.
func unknownKey(data []byte, at int, key []string) []string {
	start, _ := expressionAt(data, at)
	if start >= len(data) || at <= start || data[start] == '[' {
		return key
	}
	return append(failedKey(data, at), key...)
}

// expressionAt returns where the expression of data that holds offset at
// starts, a comment counting as one, and where the last table header
// before it starts, or -1 when there is none. An expression holds the
// line ending that ends it: go-toml reports there a value that is missing,
// a string left open and a key with no "=", and the text after it is the
// next expression's, never this one's key.
func expressionAt(data []byte, at int) (start, header int) {
	header = -1
	i := 0
	for {
		i += betweenExpressions(data[i:])
		if i >= at || i >= len(data) {
			return i, header
		}
		// The last expression also holds the end of the file, where
		// go-toml reports a value cut short with no line ending after it.
		end := expressionEnd(data, i)
		if at < end || end == len(data) {
			return i, header
		}
		if data[i] == '[' {
			header = i
		}
		i = end
	}
}

// betweenExpressions returns how many bytes b starts with that lie between
// expressions: spaces, tabs and line endings, LF or CRLF. A carriage return
// alone is no line ending, and go-toml fails there: it starts no
// expression's key.
func betweenExpressions(b []byte) int {
	n := 0
	for n < len(b) {
		switch {
		case b[n] == ' ' || b[n] == '\t' || b[n] == '\n':
			n++
		case bytes.HasPrefix(b[n:], []byte("\r\n")):
			n += 2
		default:
			return n
		}
	}
	return n
}

// expressionEnd returns the offset just past the line ending that ends
// the expression starting at offset i of data, or the length of data: the
// first one outside a string and outside brackets and braces, which a
// table header and a key-value's arrays and inline tables open, comments
// skipped.
func expressionEnd(data []byte, i int) int {
	depth := 0
	for i < len(data) {
		switch c := data[i]; {
		case c == '\n' && depth == 0:
			return i + 1
		case c == '#':
			i = lineEnd(data, i)
			continue
		case c == '"' || c == '\'':
			i = stringEnd(data, i)
			continue
		case c == '[' || c == '{':
			depth++
		case (c == ']' || c == '}') && depth > 0:
			depth--
		}
		i++
	}
	return len(data)
}

// stringEnd returns the offset just past the string that starts at offset
// i of data, basic or literal, on one line or many; or where the text
// ends, or the line does for a string on one line, when it is not closed.
func stringEnd(data []byte, i int) int {
	q := data[i]
	delim := []byte{q, q, q}
	if bytes.HasPrefix(data[i:], delim) {
		for j := i + 3; j < len(data); j++ {
			switch {
			case q == '"' && data[j] == '\\':
				j++ // the escaped character, which cannot end the string
			case bytes.HasPrefix(data[j:], delim):
				// Up to two more quotes are the string's, before its end.
				end := j + 3
				for n := 0; n < 2 && end < len(data) && data[end] == q; n++ {
					end++
				}
				return end
			}
		}
		return len(data)
	}
	for j := i + 1; j < len(data) && data[j] != '\n'; j++ {
		switch {
		case q == '"' && data[j] == '\\':
			j++
		case data[j] == q:
			return j + 1
		}
	}
	return lineEnd(data, i)
}

// headerKey returns the parts of the key of the table header b starts
// with, as far as it reads.
func headerKey(b []byte) []string {
	b = bytes.TrimPrefix(bytes.TrimPrefix(b, []byte("[")), []byte("["))
	return keyParts(b[blanks(b):])
}

// lineEnd returns the offset of the newline that ends the line holding
// offset i of data, or the length of data on its last line.
func lineEnd(data []byte, i int) int {
	if n := bytes.IndexByte(data[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(data)
}

// keyParts returns the parts of the key b starts with, as far as it reads
// as one, or nil when it starts with none: a quoted part without its
// quotes and escapes, as go-toml reads it.
func keyParts(b []byte) []string {
	n := keyLength(b)
	if n == 0 {
		return nil
	}
	// The key alone, made a whole document for go-toml to decode, as
	// nested tables down to the one value.
	var doc map[string]any
	if err := toml.Unmarshal(append(slices.Clone(b[:n]), " = 0"...), &doc); err != nil {
		return nil
	}
	var parts []string
	for table, ok := doc, true; ok && len(table) == 1; {
		for name, v := range table {
			parts = append(parts, name)
			table, ok = v.(map[string]any)
		}
	}
	return parts
}

// keyLength returns the length of the dotted key b starts with, as TOML
// spells one: bare parts of letters, digits, "-" and "_", or quoted ones,
// joined by dots with white space around them; 0 when b starts with none.
func keyLength(b []byte) int {
	end, n := 0, 0
	for {
		part := simpleKeyLength(b[n:])
		if part == 0 {
			return end
		}
		end = n + part
		n = end + blanks(b[end:])
		if n >= len(b) || b[n] != '.' {
			return end
		}
		n++
		n += blanks(b[n:])
	}
}

// blanks returns how many spaces and tabs b starts with.
func blanks(b []byte) int {
	return len(b) - len(bytes.TrimLeft(b, " \t"))
}

// simpleKeyLength returns the length of the one part of a key b starts
// with, bare or quoted, or 0 when it starts with none.
func simpleKeyLength(b []byte) int {
	if len(b) == 0 {
		return 0
	}
	if q := b[0]; q == '"' || q == '\'' {
		for i := 1; i < len(b) && b[i] != '\n'; i++ {
			switch {
			case b[i] == q:
				return i + 1
			case q == '"' && b[i] == '\\':
				i++ // the escaped character, which cannot end the part
			}
		}
		return 0
	}
	n := 0
	for n < len(b) && bareKeyByte(b[n]) {
		n++
	}
	return n
}

// bareKeyByte reports whether c may appear in a bare key.
func bareKeyByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_'
}
