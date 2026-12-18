// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"net/http"

	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/web/msg"
)

// Refusals returns the httpx.Refuser of the site's outer chain: under
// Prefix, it answers each refusal as a problem, with the API's headers and
// the Retry-After a limiter set; anywhere else, as site does.
func Refusals(site httpx.Refuser) Refuser {
	return Refuser{site: site}
}

// Refuser is the httpx.Refuser Refusals returns.
type Refuser struct {
	site httpx.Refuser
}

// Refuse answers r, refused for why: as a problem under Prefix, and as
// the site's Refuser does anywhere else.
func (f Refuser) Refuse(w http.ResponseWriter, r *http.Request, why httpx.Refusal) {
	if !Under(r) {
		f.site.Refuse(w, r, why)
		return
	}
	if why == httpx.RefusedCrossOrigin {
		writeProblem(&apiWriter{ResponseWriter: w}, problem(why.Status(), msg.ProblemCrossSite(lang)))
		return
	}
	writeProblem(&apiWriter{ResponseWriter: w}, titled(why.Status()))
}
