// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"net/http"

	"github.com/pisati-platform/pisati/internal/api/apigen"
)

// ActionsOf lets the external tests read the table of operations.
var ActionsOf = actionsOf

// NewPanicking returns the API New returns, but for the operation
// getToken, which panics: no operation does on its own.
func NewPanicking(d Deps) (http.Handler, error) {
	return build(d, func(h apigen.Handler) apigen.Handler { return panicking{h} })
}

// panicking is h, but for GetToken, which panics.
type panicking struct {
	apigen.Handler
}

func (panicking) GetToken(context.Context) (*apigen.TokenInfo, error) {
	panic("getToken panics, as the test asks")
}
