// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/divbast/pisati/internal/web/msg"
)

// accountExportPath is the export page, whose form downloads the export.
const accountExportPath = "/account/export"

// exportPage serves the export page: what the export holds, and the plain
// form that downloads it.
func (s *Site) exportPage(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.ExportTitle(l)), exportContent(l))
}

// exportPost answers the export page's form: app.Accounts.Export gathers
// the account's data, and records the export, and the answer is its zip,
// as an attachment named as the export says, with the catalogue's
// README. A session that is not fresh is sent to confirm it is its user,
// back to this page, as WriteError sends it. The zip's writing reads the
// account's blogs and posts as it sends them, so it can fail once the
// answer has begun, when it can no longer change the answer: the
// response is then aborted, so that the browser shows the download
// failed, and the failure is logged, but once the request has ended, as
// when the browser went away, whatever error the writing gave, which is
// no failure of the server's.
func (s *Site) exportPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	e, err := s.accounts.Export(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	// The name holds a username and digits alone, which need no quoting
	// beyond the quotes.
	w.Header().Set("Content-Disposition", `attachment; filename="`+e.Name()+`"`)
	w.WriteHeader(http.StatusOK)
	if err := e.WriteZip(r.Context(), w, msg.ExportReadme(msg.English)); err != nil {
		if r.Context().Err() == nil {
			s.log.ErrorContext(r.Context(), "the account's export could not be finished", "error", err)
		}
		// The zip is unfinished: aborting the response has the browser
		// show the download failed, rather than keep what it has as the
		// whole.
		panic(http.ErrAbortHandler)
	}
}
