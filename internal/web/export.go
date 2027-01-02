// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// accountExportPath is the export page, whose form downloads the export.
const accountExportPath = "/account/export"

// The limits of the exports, of an account and of a blog's subscribers.
const (
	// exportWriteLimit is how long an export may take to reach its
	// client: a slow one needs more than the server's own limit, and a
	// fixed end keeps a client from holding an export for ever.
	exportWriteLimit = 30 * time.Minute
	// maxExports is how many exports the site serves at once, and
	// maxAccountExports how many of them one account may have: an
	// account's export holds one of the store's connections until it
	// ends.
	maxExports        = 8
	maxAccountExports = 2
	// exportsBusyWait is how long a client refused for these is asked
	// to wait.
	exportsBusyWait = time.Minute
)

// exportPlaces counts the exports being served, in all and by account. Its
// zero value counts none.
type exportPlaces struct {
	mu        sync.Mutex
	all       int
	byAccount map[auth.UserID]int
}

// take takes a place for an export of the account user, and reports
// whether there was one. Each place taken is given back with leave.
func (p *exportPlaces) take(user auth.UserID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.all >= maxExports || p.byAccount[user] >= maxAccountExports {
		return false
	}
	if p.byAccount == nil {
		p.byAccount = make(map[auth.UserID]int)
	}
	p.all++
	p.byAccount[user]++
	return true
}

// leave gives back a place take took for user.
func (p *exportPlaces) leave(user auth.UserID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all--
	if p.byAccount[user]--; p.byAccount[user] == 0 {
		delete(p.byAccount, user)
	}
}

// exportLimited serves next, an export, with exportWriteLimit to send it
// in, only while the site serves fewer than maxExports exports, and fewer
// than maxAccountExports of the account of the request's session, and
// otherwise answers 429 as every limiter does.
func (s *Site) exportLimited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _ := SessionFrom(r.Context())
		user, _ := sess.User()
		if !s.exports.take(user) {
			httpx.RefuseTooMany(w, r, exportsBusyWait, s)
			return
		}
		defer s.exports.leave(user)
		err := http.NewResponseController(w).SetWriteDeadline(s.clock().Add(exportWriteLimit))
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			s.log.WarnContext(r.Context(), "an export keeps the server's own time limit, as a longer one could not be set",
				"error", err)
		}
		next.ServeHTTP(w, r)
	})
}

// exportPage serves the export page: what the export holds, and the plain
// form that downloads it.
func (s *Site) exportPage(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.ExportTitle(l), exportContent(l))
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
