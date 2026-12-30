// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
)

type object map[string]jsontext.Value

// ParseJSON parses a single JSON write request. Duplicate keys, including
// those in ignored objects, invalidate the request.
func ParseJSON(data []byte, l Limits) (Request, error) {
	var fields object
	if !withinLimits(data, l) || json.Unmarshal(data, &fields) != nil {
		return nil, invalid()
	}
	if action, ok := fields["action"]; ok {
		var op, address string
		if json.Unmarshal(action, &op) != nil || json.Unmarshal(fields["url"], &address) != nil || address == "" {
			return nil, invalid()
		}
		if op == "update" {
			return update(fields, address)
		}
		return removal(op, address)
	}
	return create(fields)
}

func create(fields object) (Request, error) {
	var types []string
	if json.Unmarshal(fields["type"], &types) != nil || single(types) == "" {
		return nil, invalid()
	}
	c := Create{Type: types[0]}
	props, ok := properties(fields["properties"], createValues)
	if !ok {
		return nil, invalid()
	}
	c.Props = props
	for name, raw := range fields {
		if strings.HasPrefix(name, "mp-") {
			list, _ := values(raw, name)
			textCommand(&c, name, list)
		}
	}
	for name, list := range props {
		if strings.HasPrefix(name, "mp-") {
			delete(props, name)
			textCommand(&c, name, list)
		}
	}
	return c, nil
}

func textCommand(c *Create, name string, list []Value) {
	for _, v := range list {
		if t, ok := v.(Text); ok {
			command(c, name, []string{string(t)})
		}
	}
}

// Count before materialising values, including those we later ignore.
func withinLimits(data []byte, l Limits) bool {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.ReadToken()
		depth := dec.StackDepth()
		if err != nil || depth > l.MaxDepth {
			return false
		}
		if depth == 0 {
			return true
		}
		kind, index := dec.StackIndex(depth)
		if tok.Kind() != '}' && tok.Kind() != ']' && (kind == '[' || index%2 == 0) {
			if l.MaxValues <= 0 {
				return false
			}
			l.MaxValues--
		}
	}
}

type syntax uint8

const (
	createValues syntax = iota
	updateLists
	replacementLists
)

// properties reads the properties raw holds. It refuses a content with a
// value that can't be read, or with two texts, as a post has one and
// dropping the other would lose it.
func properties(raw jsontext.Value, shape syntax) (Properties, bool) {
	var fields object
	if raw.Kind() != '{' || json.Unmarshal(raw, &fields) != nil {
		return nil, false
	}
	p := make(Properties)
	for name, data := range fields {
		if shape != createValues && data.Kind() != '[' {
			return nil, false
		}
		if name == "access_token" {
			continue
		}
		list, all := values(data, name)
		if name == "content" {
			sole, ok := soleText(list)
			if !ok || !all {
				return nil, false
			}
			list = sole
		}
		if len(list) > 0 || (shape == replacementLists && list != nil) {
			p[name] = list
		}
	}
	return p, true
}

// values reads the values of the property name: a string, or an object's
// html; for content, also an object's value, its plain text, when its html
// is empty. It drops any other, reporting whether it read all, and returns nil
// when that leaves none.
func values(raw jsontext.Value, name string) (_ []Value, all bool) {
	items := []jsontext.Value{raw}
	if raw.Kind() == '[' {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, false
		}
	}
	// Only an explicitly empty array can clear a property on replacement.
	// A nonempty array of unsupported values must still yield nil.
	if len(items) == 0 {
		return []Value{}, true
	}
	var result []Value
	for _, item := range items {
		if v, ok := readValue(item, name); ok {
			result = append(result, v)
		}
	}
	return result, len(result) == len(items)
}

// readValue reads one value of the property name, for values. An empty
// value beside an html it can't read is not read as an empty text.
func readValue(item jsontext.Value, name string) (Value, bool) {
	if s, ok := text(item); ok {
		return Text(s), true
	}
	var obj object
	if item.Kind() != '{' || json.Unmarshal(item, &obj) != nil {
		return nil, false
	}
	html, isHTML := text(obj["html"])
	plain, isPlain := text(obj["value"])
	raw := obj["html"]
	noHTML := len(raw) == 0 || raw.Kind() == 'n'
	if name == "content" && isPlain && html == "" && (plain != "" || noHTML) {
		return Text(plain), true
	}
	return HTML(html), isHTML
}

// text returns the string raw holds, and false when it holds none.
func text(raw jsontext.Value) (string, bool) {
	var s string
	if raw.Kind() != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// soleText returns the one of list, the values of a content, that holds a
// text, or an empty one when none does; and false when two do.
func soleText(list []Value) ([]Value, bool) {
	texts := slices.DeleteFunc(slices.Clone(list), func(v Value) bool { return v == Text("") || v == HTML("") })
	if len(texts) == 0 {
		return list[:min(len(list), 1)], true
	}
	return texts, len(texts) == 1
}
