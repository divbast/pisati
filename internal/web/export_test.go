// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
)

// StoreNothing is storeNothing, for the tests: no route of the site marks
// a page a cache could otherwise keep.
func StoreNothing(h http.Handler) http.Handler { return storeNothing(h) }

// FlowToken is flowToken, for the tests.
func FlowToken(r *http.Request, flows *app.Flows) (auth.Token, bool) { return flowToken(r, flows) }

// ParseSecondCode is parseSecondCode, for the tests.
func ParseSecondCode(s string) (app.SecondCode, bool) { return parseSecondCode(s) }

// CachePolicy is cachePolicy, for the tests.
func CachePolicy(h http.Handler) http.Handler { return cachePolicy(h) }

// Seen counts r as SessionMiddleware counts a request whose session
// cookie names no live session, for the tests.
func (b *BadCookies) Seen(r *http.Request) { b.seen(r) }
