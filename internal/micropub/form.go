// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"net/url"
	"slices"
	"strings"
)

// formHTML is the field a form sends a text as HTML in.
const formHTML = "content[html]"

func single(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return ""
}

// isCredential reports whether name is a field that holds the token, in
// either of its spellings. Its value is never part of a post.
func isCredential(name string) bool { return strings.TrimSuffix(name, "[]") == "access_token" }

// FormToken separates the credential and returns a private copy of the rest.
// The caller checks credential multiplicity before using the token.
func FormToken(v url.Values) (string, url.Values) {
	rest := make(url.Values, len(v))
	for name, values := range v {
		if !isCredential(name) {
			rest[name] = slices.Clone(values)
		}
	}
	return single(v["access_token"]), rest
}

// ParseForm decodes a create, delete or undelete. Updates require JSON.
func ParseForm(v url.Values, l Limits) (Request, error) {
	if !formWithin(v, l) {
		return nil, invalid()
	}
	if v.Has("action") {
		return removal(single(v["action"]), single(v["url"]))
	}
	kind := single(v["h"])
	if kind == "" {
		return nil, invalid()
	}
	c := Create{Type: "h-" + kind, Props: make(Properties)}
	// url.Values loses interleaving between the two spellings. Keep
	// the plain spelling first when a client mixes both.
	for key, values := range v {
		if base, ok := strings.CutSuffix(key, "[]"); ok && v.Has(base) {
			continue
		}
		if !strings.HasSuffix(key, "[]") && v.Has(key+"[]") {
			values = slices.Concat(values, v[key+"[]"])
		}
		name := strings.TrimSuffix(key, "[]")
		// A field spelt access_token[][] is still named as the token
		// here, and is dropped like it.
		if reserved(name) || isCredential(name) {
			continue
		}
		if strings.HasPrefix(name, "mp-") {
			command(&c, name, values)
			continue
		}
		for _, s := range values {
			c.Props[name] = append(c.Props[name], Text(s))
		}
	}
	content, ok := formContent(c.Props["content"], v[formHTML])
	if !ok {
		return nil, invalid()
	}
	if len(content) > 0 {
		c.Props["content"] = content
	}
	return c, nil
}

// formWithin reports whether v has no more values than l allows, and no
// content in a shape that is not read, as dropping it would lose a text.
func formWithin(v url.Values, l Limits) bool {
	for key, values := range v {
		if len(values) > l.MaxValues {
			return false
		}
		l.MaxValues -= len(values)
		if strings.HasPrefix(key, "content[") && key != "content[]" && key != formHTML {
			return false
		}
	}
	return true
}

// formContent returns the one text of a form's content: of its plain
// values, or, when they hold none, of its html ones. It is false for two.
func formContent(plain []Value, html []string) ([]Value, bool) {
	list, ok := soleText(plain)
	if !ok || len(list) > 0 && list[0] != Text("") {
		return list, ok
	}
	for _, s := range html {
		list = append(list, HTML(s))
	}
	return soleText(list)
}

func reserved(name string) bool {
	switch name {
	case "access_token", "h", "action", formHTML:
		return true
	}
	return false
}

func command(c *Create, name string, values []string) {
	if c.Commands == nil {
		c.Commands = make(map[string][]string)
	}
	c.Commands[name] = append(c.Commands[name], values...)
}
