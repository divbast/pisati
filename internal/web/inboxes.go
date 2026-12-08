// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"io"
	"net/http"

	"github.com/divbast/pisati/internal/activitypub"
	"github.com/divbast/pisati/internal/activitypub/httpsig"
	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/httpx"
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
// limit, before it runs. A request whose signature names a key on a
// server spends from that server's host's bucket of the host limiter,
// and is refused, 429, past it, before its body is read; one with no
// signature that can be read spends from none, and the inbox refuses it.
// Then app.Inbox.Receive answers it, each answer by its status:
// accepted, 202 with no body; a Content-Type that is not an ActivityPub
// one, 415; a body that is not a document, 400; a server not admitted,
// 403; a signature that does not pass, 401; a key that cannot be fetched
// now, 503 with Retry-After; and federation off, as a route that is not
// there.
func (s *Site) inboxPost(w http.ResponseWriter, r *http.Request) {
	// No answer of an inbox runs a script: none has a body but the 404
	// page, which runs none.
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
	if s.inbox == nil {
		s.notFound(w, r)
		return
	}
	if host, ok := signingHost(r); ok {
		if wait, admitted := s.inboxHosts.AdmitKey(host); !admitted {
			httpx.RefuseTooMany(w, r, wait, s)
			return
		}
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
	answer, err := s.inbox.Receive(r.Context(), r, body)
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
	case app.InboxMissing:
		s.notFound(w, r)
	default:
		s.serverError(w, r, errors.New("the inbox gave an answer web does not know, which is a bug in Pisati"))
	}
}

// signingHost returns the host of the server whose key signed r, in lower
// case, as the signature names the key, and true; or false when r carries
// no signature that can be read, or one whose key is not at an https
// address. It reads the signature's header fields alone, and trusts
// nothing of them: the inbox checks the signature.
func signingHost(r *http.Request) (string, bool) {
	sig, err := httpsig.Parse(httpsig.Request{Method: r.Method, Header: r.Header})
	if err != nil {
		return "", false
	}
	key, err := activitypub.ParseIRI(sig.KeyID())
	if err != nil {
		return "", false
	}
	return key.Host(), true
}
