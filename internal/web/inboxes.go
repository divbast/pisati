// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"io"
	"net/http"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// inboxBodyLimit is the body limit of a post to an inbox: the most an
// activity the inbox decodes may hold.
func inboxBodyLimit() httpx.ByteLimit {
	return httpx.ByteLimit(activitypub.InboxLimits().MaxBytes)
}

// inboxPost answers a post to one of the inboxes, the site's or a
// blog's, which answer alike: the inbox an activity is posted to never
// decides what is done with it, so a blog that is hidden, missing or
// public takes the same path to the same answer. Route has refused a body
// past inboxBodyLimit, 413, and the inbox limiter a client past its
// limit, by its address, before it runs. The inbox of a blog whose actor
// departed answers 410 with no body, as every address of that actor
// does. Then app.Inbox.Receive answers it, each answer by its status:
// accepted, 202 with no body; a Content-Type that is not an ActivityPub
// one, 415; a body that is not a document, 400; a server not admitted,
// 403; a signature that does not pass, 401; a key that cannot be fetched
// now, 503 with Retry-After; a server past its limit, 429; and federation
// off, as a route that is not there. Only an activity whose signature
// verified spends from the limit of its key's server, the host limiter,
// so that no one can spend another server's limit by naming its key.
func (s *Site) inboxPost(w http.ResponseWriter, r *http.Request) {
	// No answer of an inbox runs a script: none has a body but the 404
	// page, which runs none.
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
	if s.inbox == nil {
		s.notFound(w, r)
		return
	}
	if blog := r.PathValue("blog"); blog != "" && s.departed(w, r, blogOf(r)) {
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if httpx.RefuseTooLarge(w, r, err, s) {
			return
		}
		// The sender stopped before its body ended.
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	answer, err := s.inbox.Receive(r.Context(), r, body, s.inboxHosts.AdmitKey)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	switch a := answer.(type) {
	case app.InboxAccepted:
		w.WriteHeader(http.StatusAccepted)
	case app.InboxUnsupported:
		w.WriteHeader(http.StatusUnsupportedMediaType)
	case app.InboxMalformed:
		w.WriteHeader(http.StatusBadRequest)
	case app.InboxForbidden:
		w.WriteHeader(http.StatusForbidden)
	case app.InboxUnauthorized:
		w.WriteHeader(http.StatusUnauthorized)
	case app.InboxUnavailable:
		w.Header().Set("Retry-After", retryAfter(a.RetryAfter))
		w.WriteHeader(http.StatusServiceUnavailable)
	case app.InboxTooMany:
		httpx.RefuseTooMany(w, r, a.RetryAfter, s)
	case app.InboxMissing:
		s.notFound(w, r)
	default:
		s.serverError(w, r, errors.New("the inbox gave an answer web does not know, which is a bug in Pisati"))
	}
}
