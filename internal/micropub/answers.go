// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import "encoding/json/v2"

// Config describes available queries and supported post types.
type Config struct {
	Queries   []string
	PostTypes []PostType
}

// PostType names a supported post type for clients.
type PostType struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// JSON advertises no syndication targets or media endpoint.
func (c Config) JSON() ([]byte, error) {
	return json.Marshal(struct {
		Queries   []string   `json:"q"`
		PostTypes []PostType `json:"post-types"`
		Targets   []string   `json:"syndicate-to"`
	}{c.Queries, c.PostTypes, nil})
}

// Source holds the requested properties of one item.
type Source struct {
	Type  string
	Props map[string][]string
}

// JSON returns the item's Microformats 2 representation.
func (s Source) JSON() ([]byte, error) {
	return json.Marshal(struct {
		Types []string            `json:"type"`
		Props map[string][]string `json:"properties"`
	}{[]string{s.Type}, s.Props})
}

// SyndicateToJSON reports an empty list of syndication targets.
func SyndicateToJSON() []byte { return []byte(`{"syndicate-to":[]}`) }
