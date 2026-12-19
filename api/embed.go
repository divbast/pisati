// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package api holds the OpenAPI document of the /api/v1 interface, from
// which internal/api/apigen is generated.
package api

import _ "embed"

//go:embed openapi.yaml
var document []byte

// Document returns the OpenAPI document, as the server serves it.
func Document() []byte {
	return document
}
