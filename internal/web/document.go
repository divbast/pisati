// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"
)

// etagBytes is how much of a document's SHA-256 its ETag holds: 16 bytes,
// 128 bits, as 32 hex digits.
const etagBytes = 16

// etagOf returns the strong ETag of body: the first etagBytes of its
// SHA-256, in hex, quoted. It changes whenever a byte of body does, so
// whatever a document shows, its blog's and the site's settings, the
// reader's theme and Pisati's own build among them, moves it.
func etagOf(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:etagBytes]) + `"`
}

// serveDocument answers r with body, a whole document of contentType,
// last changed at modified, through http.ServeContent: with its ETag
// (etagOf) and, unless modified is zero, Last-Modified; 304 and no body
// to a request that already holds it, by If-None-Match, or by
// If-Modified-Since when it sends no If-None-Match; and the headers alone
// to a HEAD. Whether a cache may keep it is the cache policy's to decide,
// a 304 as the 200 it stands for. ServeContent answers a Range request
// with 206 and a part of body, which the policy's table keeps from every
// cache, as any status but 200, 304 and 404.
func (s *Site) serveDocument(w http.ResponseWriter, r *http.Request, body []byte, contentType string, modified time.Time) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("ETag", etagOf(body))
	http.ServeContent(w, r, "", modified, bytes.NewReader(body))
}
