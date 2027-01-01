// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/api/apigen"
)

// documentRoute is the route of the API's own document, which needs no
// token.
const documentRoute = Prefix + "/openapi.yaml"

// routeOf returns the route telemetry records r under: documentRoute for
// a GET of the document, the pattern of the operation r is a call of
// under Prefix, and Prefix and a slash for any other path, so that no
// metric holds anything of a path.
func routeOf(gen *apigen.Server, r *http.Request) string {
	if r.Method == http.MethodGet && r.URL.Path == documentRoute {
		return documentRoute
	}
	if found, ok := gen.FindPath(r.Method, r.URL); ok {
		return Prefix + found.PathPattern()
	}
	return Prefix + "/"
}

// notFound answers a path under Prefix that no operation takes.
func (*service) notFound(w http.ResponseWriter, _ *http.Request) {
	writeProblem(w, titled(http.StatusNotFound))
}

// notAllowed answers a method the path's operations do not take, OPTIONS
// among them, as the API allows no other origin: 405, with the methods
// they do take.
func (*service) notAllowed(w http.ResponseWriter, _ *http.Request, allowed string) {
	w.Header().Set("Allow", strings.ReplaceAll(allowed, ",", ", "))
	writeProblem(w, titled(http.StatusMethodNotAllowed))
}
