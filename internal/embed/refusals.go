// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// Refuser keeps the public endpoints outside website error pages.
type Refuser struct{ next httpx.Refuser }

// Refusals delegates unrelated requests to next.
func Refusals(next httpx.Refuser) Refuser { return Refuser{next: next} }

// Refuse preserves Retry-After and never loads a page or session.
func (f Refuser) Refuse(w http.ResponseWriter, r *http.Request, why httpx.Refusal) {
	if !Under(r) {
		f.next.Refuse(w, r, why)
		return
	}
	record(r)
	answer(w, r, why.Status(), nil)
}
