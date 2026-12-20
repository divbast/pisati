// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"net/http"
)

// Values and stacks may contain credentials. Abort a partial answer without
// passing the panic value to the outer logger.
func (s *server) recoverRequest(w *writer, r *http.Request) {
	if v := recover(); v != nil {
		if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) || w.wrote {
			panic(http.ErrAbortHandler)
		}
		s.failed(w, r)
	}
}
