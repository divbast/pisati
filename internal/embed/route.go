// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package embed serves discovery and embedded representations of public writing.
package embed

import (
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/telemetry"
)

// OEmbedPath serves the oEmbed representation of a published entry.
const OEmbedPath = "/_/oembed"

// CardPrefix precedes the canonical public path of an embedded post.
const CardPrefix = "/_/embed"

// Under recognises only oEmbed and the card subtree.
func Under(r *http.Request) bool {
	return r.URL.Path == OEmbedPath || r.URL.Path == CardPrefix || strings.HasPrefix(r.URL.Path, CardPrefix+"/")
}

func record(r *http.Request) {
	if r.URL.Path == OEmbedPath {
		telemetry.RecordRouteAs(r, OEmbedPath)
		return
	}
	telemetry.RecordRouteAs(r, CardPrefix+"/{post...}")
}
