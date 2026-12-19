// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"net/url"
	"slices"
	"strings"
)

func single(values []string) string {
	if len(values) == 1 {
		return values[0]
	}
	return ""
}

// FormToken separates the credential and returns a private copy of the rest.
// The caller checks credential multiplicity before using the token.
func FormToken(v url.Values) (string, url.Values) {
	rest := make(url.Values, len(v))
	for name, values := range v {
		if strings.TrimSuffix(name, "[]") != "access_token" {
			rest[name] = slices.Clone(values)
		}
	}
	return single(v["access_token"]), rest
}

// ParseForm decodes a create, delete or undelete. Updates require JSON.
func ParseForm(v url.Values, l Limits) (Request, error) {
	for _, values := range v {
		if len(values) > l.MaxValues {
			return nil, invalid()
		}
		l.MaxValues -= len(values)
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
		if reserved(name) {
			continue
		}
		if strings.HasPrefix(name, "mp-") {
			command(&c, name, values)
			continue
		}
		for _, s := range values {
			c.Props[name] = append(c.Props[name], Value{Text: s})
		}
	}
	return c, nil
}

func reserved(name string) bool {
	switch name {
	case "access_token", "h", "url", "action":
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
