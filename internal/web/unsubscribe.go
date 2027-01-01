// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// multipartForm is the media type of a form posted as multipart, which
// RFC 8058 lets a one-click POST use.
const multipartForm = "multipart/form-data"

// unsubscribePage serves the page of a newsletter's unsubscribe link: a
// question and the button that unsubscribes. It is the same page, byte
// for byte, for every token, a subscriber's, a made-up one and one whose
// subscriber is gone, so that the page tells nothing of the token; and
// showing it changes nothing, so that a mail client's preview, a prefetch
// or a scanner that follows the link leaves it working. The token is
// checked, with the one read app.Unsubscribe.Check does, as every link's
// page checks its own, but its answer changes nothing the page shows.
// While the site sends no mail, every link's page says it no longer
// works, as the other mailed links do.
func (s *Site) unsubscribePage(w http.ResponseWriter, r *http.Request) {
	if !s.mail {
		s.linkGone(w, r)
		return
	}
	if _, err := s.unsub.Check(r.Context(), r.PathValue(tokenValue)); err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	title := msg.UnsubscribeTitle(l)
	s.render(w, r, http.StatusOK, title, mailedLinkContent(title, msg.UnsubscribeBody(l), msg.UnsubscribeButton(l)))
}

// unsubscribePost answers a POST to an unsubscribe link, the form
// urlencoded or multipart, within the route's limit:
//   - a form that asks for one click (RFC 8058), as a mail client's
//     server sends it, unsubscribes, as app.Unsubscribe.Do does, and is
//     answered 200 with an empty body, whatever the token;
//   - any other form with neither Sec-Fetch-Site nor Origin, which
//     httpx.CrossOrigin let through only for the one click, is refused as
//     a cross-origin request, changing nothing;
//   - the page's button unsubscribes, and is answered with the page that
//     says so, the same for every token; while the site sends no mail, it
//     gets the page that says the link no longer works.
func (s *Site) unsubscribePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readFormOrMultipart(w, r)
	if !ok {
		return
	}
	token := r.PathValue(tokenValue)
	if mailkit.IsOneClick(form) {
		if err := s.unsub.Do(r.Context(), token); err != nil {
			s.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "" && r.Header.Get("Origin") == "" {
		w.Header().Set("Cache-Control", "no-store")
		s.Refuse(w, r, httpx.RefusedCrossOrigin)
		return
	}
	if !s.mail {
		s.linkGone(w, r)
		return
	}
	if err := s.unsub.Do(r.Context(), token); err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	title := msg.UnsubscribeTitle(l)
	s.render(w, r, http.StatusOK, title, mailedLinkDone(title, msg.Unsubscribed(l)))
}

// readFormOrMultipart returns the form r posts, urlencoded as readForm
// reads it, or multipart, the values of its parts that are no file, or
// false once it has answered as readForm does: 413 for a body past the
// route's limit, and 400 for a form that cannot be parsed. A multipart
// form is read part by part from the body, which the route's limit
// bounds, so nothing is written to a file and nothing grows past it.
func (s *Site) readFormOrMultipart(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != multipartForm {
		return s.readForm(w, r)
	}
	values, err := multipartValues(r)
	if err != nil {
		if httpx.RefuseTooLarge(w, r, err, s) {
			return nil, false
		}
		s.WriteError(w, r, &app.InvalidError{Field: formField, Reason: app.Malformed})
		return nil, false
	}
	return values, true
}

// multipartValues returns the values of the parts of r's multipart form
// that are no file, by their names, or the error that stopped reading
// it.
func multipartValues(r *http.Request) (url.Values, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	values := url.Values{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}
		if part.FileName() == "" {
			values.Add(part.FormName(), string(b))
		}
	}
}
