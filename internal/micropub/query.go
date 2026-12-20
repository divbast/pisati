// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"net/url"
	"slices"
)

// Query is a read operation on a Micropub endpoint.
//
//sumtype:decl
type Query interface{ query() }

// ConfigQuery requests the endpoint's capabilities.
type ConfigQuery struct{}

// SourceQuery selects properties of one item, all when none are named.
type SourceQuery struct {
	URL        string
	Properties []string
}

// SyndicateToQuery requests the available syndication targets.
type SyndicateToQuery struct{}

func (ConfigQuery) query()      {}
func (SourceQuery) query()      {}
func (SyndicateToQuery) query() {}

// ParseQuery decodes a single query without accepting credentials.
func ParseQuery(v url.Values) (Query, error) {
	if v.Has("access_token") {
		return nil, invalid()
	}
	switch single(v["q"]) {
	case "config":
		return ConfigQuery{}, nil
	case "syndicate-to":
		return SyndicateToQuery{}, nil
	case "source":
		if address := single(v["url"]); address != "" {
			return SourceQuery{address, slices.Concat(v["properties"], v["properties[]"])}, nil
		}
	}
	return nil, invalid()
}
