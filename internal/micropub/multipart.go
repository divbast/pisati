// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// ParseMultipart parses the fields and returns the form credential separately.
func ParseMultipart(r *multipart.Reader, l Limits) (Request, string, error) {
	v, err := ReadMultipart(r, l)
	if err != nil {
		return nil, "", err
	}
	token, rest := FormToken(v)
	req, err := ParseForm(rest, l)
	return req, token, err
}

// ReadMultipart streams files to io.Discard and returns bounded form fields
// so a caller can authenticate before interpreting a post. The caller owns
// the reader and sets its byte limit, cancellation and deadline.
func ReadMultipart(r *multipart.Reader, l Limits) (url.Values, error) {
	if r == nil {
		return nil, invalid()
	}
	v := make(url.Values)
	for {
		part, err := r.NextPart()
		// NextPart wraps EOF when a boundary is missing.
		if errors.Is(err, io.EOF) && errors.Unwrap(err) == nil {
			return v, nil
		}
		if err != nil {
			return nil, readError(err)
		}
		if part.FileName() != "" {
			if _, err := io.Copy(io.Discard, part); err != nil {
				return nil, readError(err)
			}
			continue
		}
		if l.MaxValues <= 0 || l.MaxFields < 0 {
			return nil, invalid()
		}
		l.MaxValues--
		b, err := io.ReadAll(io.LimitReader(part, l.MaxFields))
		if err != nil {
			return nil, readError(err)
		}
		l.MaxFields -= int64(len(b))
		if l.MaxFields == 0 {
			var extra [1]byte
			n, err := io.ReadFull(part, extra[:])
			if n != 0 || !errors.Is(err, io.EOF) {
				return nil, readError(err)
			}
		}
		v.Add(part.FormName(), string(b))
	}
}

func readError(err error) error {
	if limit, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return errors.Join(invalid(), limit)
	}
	return invalid()
}
