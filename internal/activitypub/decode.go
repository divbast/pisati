// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"
)

// The errors Decode and CheckJSON return; a shape error is a *ShapeError,
// which wraps ErrShape.
var (
	ErrTooLarge  = errors.New("activitypub: document past the byte limit")
	ErrTooDeep   = errors.New("activitypub: document nested past the depth limit")
	ErrTooMany   = errors.New("activitypub: array past the item limit")
	ErrDuplicate = errors.New("activitypub: member name given twice")
	ErrNotJSON   = errors.New("activitypub: not one valid JSON value")
	ErrShape     = errors.New("activitypub: member of an unexpected shape")
)

// ShapeError is a member Decode found in a shape its document's type does
// not allow: of the wrong JSON kind, an IRI ParseIRI refuses, or a JSON-LD
// keyword such as @id where a plain member is read. Neither it nor any
// error it wraps holds text from the document.
type ShapeError struct {
	// Path names the member from the document's top, as "object.tag[1].href";
	// "" is the document itself. It holds member names this package reads
	// and array indices, never text from the document.
	Path string
	err  error
}

func (e *ShapeError) Error() string {
	if e.Path == "" {
		return "activitypub: document of an unexpected shape"
	}
	return "activitypub: member " + e.Path + " of an unexpected shape"
}

// Unwrap returns ErrShape, and ErrIRI when the member is an IRI ParseIRI
// refused.
func (e *ShapeError) Unwrap() []error {
	if e.err == nil {
		return []error{ErrShape}
	}
	return []error{ErrShape, e.err}
}

// CheckJSON reads data as JSON tokens without building any value, and
// returns nil when it is exactly one valid JSON value within l: at most
// l.MaxBytes bytes, objects and arrays nested at most l.MaxDepth levels,
// at most l.MaxItems entries in any array, and no member name given twice
// in any object. Otherwise it returns ErrTooLarge, ErrTooDeep, ErrTooMany,
// ErrDuplicate or ErrNotJSON; an error holds at most a byte offset, never
// text from data. Its work is linear in len(data).
//
// Run it before any decoder that would build values from data, so that a
// document made to cost time or memory is refused first.
func CheckJSON(data []byte, l Limits) error {
	if len(data) > l.MaxBytes {
		return ErrTooLarge
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(false))
	for {
		if _, err := dec.ReadToken(); err != nil {
			if errors.Is(err, jsontext.ErrDuplicateName) {
				return ErrDuplicate
			}
			// jsontext's error names the place by the document's own
			// member names, so only the byte offset is kept.
			return fmt.Errorf("%w at byte %d", ErrNotJSON, dec.InputOffset())
		}
		depth := dec.StackDepth()
		if depth > l.MaxDepth {
			return ErrTooDeep
		}
		if depth == 0 {
			break
		}
		if kind, n := dec.StackIndex(depth); kind == '[' && n > int64(l.MaxItems) {
			return ErrTooMany
		}
	}
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: data after the value", ErrNotJSON)
	}
	return nil
}

// Decode reads one ActivityPub document. It runs CheckJSON first, then
// reads the document's type, and the members that type has, checking the
// shape of each; members it does not read are ignored, and so is
// @context. It returns the document, or nil and an error: one of
// CheckJSON's, or a *ShapeError.
//
// Every IRI in it is checked by ParseIRI. type may be a string or an array
// of one string; to and cc a string or an array, where as:Public and
// Public name the public collection; attributedTo a string or an array of
// one. A Flag's content is read, as a string; no other activity's is.
// Times are read as RFC 3339 and kept in UTC to the whole second.
func Decode(data []byte, l Limits) (Document, error) {
	if err := CheckJSON(data, l); err != nil {
		return nil, err
	}
	d, err := decodeDocument("", jsontext.Value(data))
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ContentType is the media type of an ActivityPub document.
const ContentType = "application/activity+json"

// ldProfile is the profile that makes application/ld+json an ActivityPub
// document.
const ldProfile = "https://www.w3.org/ns/activitystreams"

// IsDocumentType reports whether a Content-Type names an ActivityPub
// document: application/activity+json, or application/ld+json with the
// ActivityStreams profile, each with no other parameter than
// charset=utf-8.
func IsDocumentType(mediaType string) bool {
	mt, params, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	return documentType(mt, params)
}

// AcceptsDocument reports whether an Accept header asks for an ActivityPub
// document: one of IsDocumentType's two types, in any position, with a
// quality above 0.
func AcceptsDocument(accept string) bool {
	for part := range strings.SplitSeq(accept, ",") {
		mt, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		if q, ok := params["q"]; ok {
			if strings.Trim(q, "0.") == "" {
				continue
			}
			delete(params, "q")
		}
		if documentType(mt, params) {
			return true
		}
	}
	return false
}

// documentType is IsDocumentType for a parsed type.
func documentType(mt string, params map[string]string) bool {
	allowed := 0
	if cs, ok := params["charset"]; ok {
		if !strings.EqualFold(cs, "utf-8") {
			return false
		}
		allowed++
	}
	switch mt {
	case ContentType:
	case "application/ld+json":
		if params["profile"] != ldProfile {
			return false
		}
		allowed++
	default:
		return false
	}
	return len(params) == allowed
}
