// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/telemetry"
)

// Refusals answers app requests in their protocol and delegates the rest.
func Refusals(next httpx.Refuser) Refuser { return Refuser{next: next} }

// Refuser adapts the outer guard and limiters to the app endpoints.
type Refuser struct{ next httpx.Refuser }

// Refuse keeps the limiter's Retry-After on a protocol error.
func (f Refuser) Refuse(w http.ResponseWriter, r *http.Request, why httpx.Refusal) {
	if !Under(r) {
		f.next.Refuse(w, r, why)
		return
	}
	telemetry.RecordRouteAs(r, r.URL.Path)
	refusal(newWriter(w, r), r, why.Status())
}
