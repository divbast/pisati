// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/micropub"
)

type mpCall struct {
	*server
	caller app.TokenCaller
	blog   app.TokenBlog
}

func mpLimits() micropub.Limits {
	return micropub.Limits{MaxDepth: 8, MaxValues: 1000, MaxFields: int64(httpx.JSONLimit)}
}

func (s *server) micropub(w http.ResponseWriter, r *http.Request) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		media = ""
	}
	if len(r.Header.Values("Authorization")) > 0 || r.Method == http.MethodGet || media != "multipart/form-data" && media != "application/x-www-form-urlencoded" {
		s.mpRequest(w, r, media, params["boundary"], nil)
		return
	}
	// Without a header, only form fields can supply the credential.
	withForm(w, r, media, params["boundary"], func(fields url.Values) {
		s.mpRequest(w, r, media, params["boundary"], fields)
	})
}

func withForm(w http.ResponseWriter, r *http.Request, media, boundary string, next func(url.Values)) {
	limit := httpx.JSONLimit
	if media == "multipart/form-data" {
		limit = httpx.ImportLimit
	}
	httpx.BodyLimit(limit, Refuser{})(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		fields, err := formFields(req, media, boundary)
		if err != nil {
			if !httpx.RefuseTooLarge(out, req, err, Refuser{}) {
				refusal(out, req, http.StatusBadRequest)
			}
			return
		}
		next(fields)
	})).ServeHTTP(w, r)
}

func (s *server) mpRequest(w http.ResponseWriter, r *http.Request, media, boundary string, fields url.Values) {
	if len(fields["access_token"]) > 1 || fields.Has("access_token[]") {
		refusal(w, r, http.StatusBadRequest)
		return
	}
	token, form := micropub.FormToken(fields)
	caller, err := s.mpToken(r, token)
	if err != nil {
		s.mpFailure(w, r, err, "")
		return
	}
	defer s.d.Tokens.Used(r.Context(), caller)
	info := s.d.Tokens.Info(caller)
	if info.AllBlogs || len(info.Blogs) != 1 {
		why := "This token reaches more than one blog. Micropub needs a token made for one blog."
		if !info.AllBlogs && len(info.Blogs) == 0 {
			why = "This token reaches no blog, because its blogs were deleted. Micropub needs a token made for one blog."
		}
		mpError(w, http.StatusForbidden, micropub.ErrForbidden, why)
		return
	}
	c := mpCall{server: s, caller: caller, blog: info.Blogs[0]}
	switch {
	case r.Method == http.MethodGet:
		err = c.query(w, r)
	case media == "application/json":
		httpx.BodyLimit(httpx.JSONLimit, Refuser{})(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
			err = c.writePost(out, req, media, nil)
		})).ServeHTTP(w, r)
	case fields != nil:
		err = c.writePost(w, r, media, form)
	default:
		withForm(w, r, media, boundary, func(fields url.Values) {
			if fields.Has("access_token") || fields.Has("access_token[]") {
				err = invalid("Send the token in the header or in the body, not both")
				return
			}
			err = c.writePost(w, r, media, fields)
		})
	}
	if err != nil {
		s.mpFailure(w, r, err, c.blog.Zone)
	}
}

// Only a form can carry a body credential. Read its fields before
// authentication and leave the interpretation of properties until after.
func formFields(r *http.Request, media, boundary string) (url.Values, error) {
	switch media {
	case "multipart/form-data":
		fields, err := micropub.ReadMultipart(multipart.NewReader(r.Body, boundary), mpLimits())
		if err != nil {
			return nil, err
		}
		// The multipart reader stops at the final boundary. The byte limit
		// also covers an epilogue when no Content-Length was supplied.
		_, err = io.Copy(io.Discard, r.Body)
		return fields, err
	case "application/x-www-form-urlencoded":
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		return url.ParseQuery(string(b))
	}
	return url.Values{}, nil
}

func (c mpCall) writePost(w http.ResponseWriter, r *http.Request, media string, form url.Values) error {
	var req micropub.Request
	var err error
	switch media {
	case "multipart/form-data", "application/x-www-form-urlencoded":
		req, err = micropub.ParseForm(form, mpLimits())
	case "application/json":
		b, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			if !httpx.RefuseTooLarge(w, r, readErr, Refuser{}) {
				refusal(w, r, http.StatusBadRequest)
			}
			return nil
		}
		req, err = micropub.ParseJSON(b, mpLimits())
	default:
		return invalid("The request is not valid")
	}
	if err != nil {
		return err
	}
	ctx := r.Context()
	switch op := req.(type) {
	case micropub.Create:
		return c.create(ctx, w, op)
	case micropub.Update:
		return c.update(ctx, w, op)
	case micropub.Delete:
		return c.remove(ctx, w, op.URL)
	case micropub.Undelete:
		return invalid("A deleted post can't be brought back")
	}
	panic("unknown Micropub operation")
}
