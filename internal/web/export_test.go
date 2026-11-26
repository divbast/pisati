// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import "net/http"

// StoreNothing is storeNothing, for the tests: no route of the site marks
// a page a cache could otherwise keep.
func StoreNothing(h http.Handler) http.Handler { return storeNothing(h) }

// CachePolicy is cachePolicy, for the tests.
func CachePolicy(h http.Handler) http.Handler { return cachePolicy(h) }
