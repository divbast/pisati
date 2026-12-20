// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"encoding/json/v2"
	"slices"
	"strings"
)

func update(fields object, address string) (Request, error) {
	u := Update{URL: address}
	found := false
	for name, dst := range map[string]*Properties{"replace": &u.Replace, "add": &u.Add, "delete": &u.Delete} {
		raw, ok := fields[name]
		if !ok {
			continue
		}
		found = true
		if name == "delete" && raw.Kind() == '[' {
			if json.Unmarshal(raw, &u.DeleteAll) != nil || slices.Contains(u.DeleteAll, "") {
				return nil, invalid()
			}
			u.DeleteAll = slices.DeleteFunc(u.DeleteAll, func(s string) bool { return strings.TrimSuffix(s, "[]") == "access_token" })
			continue
		}
		shape := updateLists
		if name == "replace" {
			shape = replacementLists
		}
		*dst, ok = properties(raw, shape)
		if !ok {
			return nil, invalid()
		}
	}
	if !found {
		return nil, invalid()
	}
	return u, nil
}
