// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package sitemap writes the documents crawlers read: a sitemap, a sitemap
// index (both sitemaps.org 0.9) and robots.txt (RFC 9309). It works from
// values to bytes and decides nothing about who may be listed.
package sitemap

import (
	"encoding/xml"
	"errors"
	"time"

	"github.com/pisati-platform/pisati/internal/core/feed"
)

// MaxURLs is how many addresses one sitemap file may hold, and how many
// files one index may name (sitemaps.org).
const MaxURLs = 50_000

// ErrTooMany reports a document that would hold more than MaxURLs entries.
var ErrTooMany = errors.New("sitemap: more than 50,000 entries")

// namespace is the sitemaps.org 0.9 namespace both documents use.
const namespace = "http://www.sitemaps.org/schemas/sitemap/0.9"

// URL is one entry: an absolute address and when it last changed in public.
// A zero Modified writes no lastmod.
type URL struct {
	Loc      string
	Modified time.Time
}

// entry is one url or sitemap element.
type entry struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// urlSet is a sitemap document.
type urlSet struct {
	XMLName xml.Name `xml:"urlset"`
	NS      string   `xml:"xmlns,attr"`
	URLs    []entry  `xml:"url"`
}

// indexDoc is a sitemap index document.
type indexDoc struct {
	XMLName xml.Name `xml:"sitemapindex"`
	NS      string   `xml:"xmlns,attr"`
	Parts   []entry  `xml:"sitemap"`
}

// URLSet writes a sitemap of urls, in order. Each lastmod is a W3C
// date-time in UTC. It returns ErrTooMany past MaxURLs entries.
func URLSet(urls []URL) ([]byte, error) {
	entries, err := entries(urls)
	if err != nil {
		return nil, err
	}
	return write(urlSet{NS: namespace, URLs: entries})
}

// Index writes a sitemap index that names parts, in order: each Loc is a
// sitemap file's address and Modified when it last changed. It returns
// ErrTooMany past MaxURLs entries.
func Index(parts []URL) ([]byte, error) {
	entries, err := entries(parts)
	if err != nil {
		return nil, err
	}
	return write(indexDoc{NS: namespace, Parts: entries})
}

// Parts returns 0 when total addresses fit one file of at most perFile,
// and otherwise how many numbered files they need. A perFile below 1 or
// above MaxURLs counts as MaxURLs.
func Parts(total, perFile int) int {
	if perFile < 1 || perFile > MaxURLs {
		perFile = MaxURLs
	}
	if total <= perFile {
		return 0
	}
	return (total + perFile - 1) / perFile
}

// entries converts urls, cleaned for XML, or reports ErrTooMany.
func entries(urls []URL) ([]entry, error) {
	if len(urls) > MaxURLs {
		return nil, ErrTooMany
	}
	out := make([]entry, len(urls))
	for i, u := range urls {
		out[i].Loc = feed.Clean(u.Loc)
		if !u.Modified.IsZero() {
			out[i].LastMod = u.Modified.UTC().Format("2006-01-02T15:04:05Z")
		}
	}
	return out, nil
}

// write marshals doc under an XML declaration, indented by two spaces and
// ending in a newline.
func write(doc any) ([]byte, error) {
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(append([]byte(xml.Header), body...), '\n'), nil
}
