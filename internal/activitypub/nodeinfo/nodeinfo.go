// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package nodeinfo

import (
	"encoding/json/v2"
	"errors"
	"net/url"
)

const (
	// Schema21 names NodeInfo version 2.1; it is the rel of the discovery
	// link.
	Schema21 = "http://nodeinfo.diaspora.software/ns/schema/2.1"

	// ContentType is the media type of a NodeInfo document: JSON with the
	// schema's profile.
	ContentType = `application/json; profile="http://nodeinfo.diaspora.software/ns/schema/2.1#"`

	// DiscoveryContentType is the media type of the discovery document.
	DiscoveryContentType = "application/json"
)

// ErrDocument is returned for a Document that Encode refuses, and for an
// address that Discovery refuses.
var ErrDocument = errors.New("nodeinfo: not a valid document")

// Document is a NodeInfo 2.1 document. The zero value is not valid: a
// document needs a software name and version, and at least one protocol.
type Document struct {
	Software          Software
	Protocols         []string
	Services          Services
	OpenRegistrations bool
	Usage             Usage
	// NodeName is metadata.nodeName, the server's display name; it is left
	// out when empty.
	NodeName string
}

// Software names the server software.
type Software struct {
	// Name is the canonical name: lower-case letters, digits and hyphens.
	Name string
	// Version is the release; required.
	Version string
	// Repository and Homepage are addresses; each is left out when empty.
	Repository string
	Homepage   string
}

// Services lists the third-party services the server can read from
// (Inbound) and publish to (Outbound), as the schema names them.
type Services struct {
	Inbound  []string
	Outbound []string
}

// Usage holds the server's counts, none of them negative.
type Usage struct {
	Users      Users
	LocalPosts int
}

// Users counts the server's accounts.
type Users struct {
	Total          int
	ActiveMonth    int
	ActiveHalfyear int
}

// validName reports whether s matches the schema's ^[a-z0-9-]+$.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-':
		default:
			return false
		}
	}
	return true
}

type docWire struct {
	Version           string       `json:"version"`
	Software          softwareWire `json:"software"`
	Protocols         []string     `json:"protocols"`
	Services          servicesWire `json:"services"`
	OpenRegistrations bool         `json:"openRegistrations"`
	Usage             usageWire    `json:"usage"`
	Metadata          metadataWire `json:"metadata"`
}

type softwareWire struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Repository string `json:"repository,omitempty"`
	Homepage   string `json:"homepage,omitempty"`
}

type servicesWire struct {
	Inbound  []string `json:"inbound"`
	Outbound []string `json:"outbound"`
}

type usageWire struct {
	Users      usersWire `json:"users"`
	LocalPosts int       `json:"localPosts"`
}

type usersWire struct {
	Total          int `json:"total"`
	ActiveMonth    int `json:"activeMonth"`
	ActiveHalfyear int `json:"activeHalfyear"`
}

type metadataWire struct {
	NodeName string `json:"nodeName,omitempty"`
}

// Encode writes d as a NodeInfo 2.1 document, members in a fixed order.
// It returns ErrDocument when the software name is not lower-case letters,
// digits and hyphens, when the version is empty, when there is no
// protocol, when a count is negative, or when any text is not valid
// UTF-8. It checks nothing else of the document.
func Encode(d Document) ([]byte, error) {
	u := d.Usage
	if !validName(d.Software.Name) || d.Software.Version == "" ||
		len(d.Protocols) == 0 ||
		u.Users.Total < 0 || u.Users.ActiveMonth < 0 || u.Users.ActiveHalfyear < 0 || u.LocalPosts < 0 {
		return nil, ErrDocument
	}
	w := docWire{
		Version:           "2.1",
		Software:          softwareWire(d.Software),
		Protocols:         d.Protocols,
		Services:          servicesWire{Inbound: d.Services.Inbound, Outbound: d.Services.Outbound},
		OpenRegistrations: d.OpenRegistrations,
		Usage:             usageWire{Users: usersWire(u.Users), LocalPosts: u.LocalPosts},
		Metadata:          metadataWire{NodeName: d.NodeName},
	}
	b, err := json.Marshal(w, json.Deterministic(true))
	if err != nil {
		return nil, ErrDocument
	}
	return b, nil
}

type discoveryWire struct {
	Links []discoveryLink `json:"links"`
}

type discoveryLink struct {
	Rel  string `json:"rel"`
	Href string `json:"href"`
}

// Discovery writes the document served at /.well-known/nodeinfo: one link,
// of rel Schema21, to href, where the document itself is served. It
// returns ErrDocument unless href is an absolute http or https address
// with a host and no user information.
func Discovery(href string) ([]byte, error) {
	u, err := url.Parse(href)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil, ErrDocument
	}
	b, err := json.Marshal(discoveryWire{Links: []discoveryLink{{Rel: Schema21, Href: href}}}, json.Deterministic(true))
	if err != nil {
		return nil, ErrDocument
	}
	return b, nil
}
