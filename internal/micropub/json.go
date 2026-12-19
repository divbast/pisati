// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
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
			textCommand(&c, name, values(raw))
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
		if !v.IsHTML {
			command(c, name, []string{v.Text})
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
		list := values(data)
		if len(list) > 0 || (shape == replacementLists && list != nil) {
			p[name] = list
		}
	}
	return p, true
}

func values(raw jsontext.Value) []Value {
	items := []jsontext.Value{raw}
	if raw.Kind() == '[' {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil
		}
	}
	// Only an explicitly empty array can clear a property on replacement.
	// A nonempty array of unsupported values must still yield nil.
	if len(items) == 0 {
		return []Value{}
	}
	var result []Value
	for _, item := range items {
		switch {
		case item.Kind() == '"':
			var s string
			if json.Unmarshal(item, &s) == nil {
				result = append(result, Value{Text: s})
			}
		case item.Kind() == '{':
			var obj object
			var html string
			if json.Unmarshal(item, &obj) == nil && obj["html"].Kind() == '"' && json.Unmarshal(obj["html"], &html) == nil {
				result = append(result, Value{HTML: html, IsHTML: true})
			}
		}
	}
	return result
}
