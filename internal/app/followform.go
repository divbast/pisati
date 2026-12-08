// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/divbast/pisati/internal/activitypub/webfinger"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/federation"
)

// maxFollowTemplate is the longest follow template of a server that
// Pisati sends a reader to: the longest address a browser is sent to.
const maxFollowTemplate = 2048

// maxTypedHandle is the longest text a reader types as their address: far
// above the longest handle, which is 512 bytes at most.
const maxTypedHandle = 512

// followMarker stands for a template's variable while the template is
// checked: a word no host name or user name of a template holds by
// accident.
const followMarker = "pisatimarker"

// The two variables a follow template names the address to follow with:
// "{uri}" in OStatus's, "{object}" in FEP-3b86's.
const (
	followURIVariable    = "{uri}"
	followObjectVariable = "{object}"
)

// FollowAnswer is what the Follow form does with what a reader typed.
// Each answer is its own type: FollowGoTo sends the reader to their
// server, FollowManual shows the blog's handle to search for,
// FollowInvalid and FollowNotFound say what is wrong with the text, and
// FollowWait says how long to wait.
//
//sumtype:decl
type FollowAnswer interface{ followAnswer() }

// FollowGoTo is a reader's own server's address to follow the blog at: an
// https address, made from the server's template alone.
type FollowGoTo struct{ URL string }

// FollowManual is a reader whose server does not say where to follow
// from: the blog's handle, for them to search for in their app.
type FollowManual struct{ Handle string }

// FollowInvalid is text that is not a handle.
type FollowInvalid struct{}

// FollowNotFound is a server that cannot be reached, whatever the reason:
// it does not answer, the site's lists refuse it, or it has no such
// account. The reader is told no more, so that the form says nothing of
// the lists.
type FollowNotFound struct{}

// FollowWait is a reader held back by the limit of their server's host:
// the whole seconds, at least 1, until they may try again.
type FollowWait struct{ Seconds int }

func (FollowGoTo) followAnswer()     {}
func (FollowManual) followAnswer()   {}
func (FollowInvalid) followAnswer()  {}
func (FollowNotFound) followAnswer() {}
func (FollowWait) followAnswer()     {}

// FollowFormDeps is what NewFollowForm builds a FollowForm from, each
// required: the Federation, which names the blogs on the fediverse and
// keeps the site's lists; the Fetcher, the process's one, which looks a
// reader's server up; Limit, which takes a token from the bucket of a
// target host and says how long to wait for one when there is none, as
// httpx.Limiter.AdmitKey does; and Log.
type FollowFormDeps struct {
	Federation *Federation
	Fetcher    *Fetcher
	Limit      func(host string) (time.Duration, bool)
	Log        *slog.Logger
}

// FollowForm sends a reader who types their fediverse address to their own
// server, with the blog's handle filled in. It is safe for concurrent use.
// The zero FollowForm answers with an error.
type FollowForm struct {
	fed   *Federation
	fetch *Fetcher
	limit func(string) (time.Duration, bool)
	log   *slog.Logger
}

// NewFollowForm returns the FollowForm d describes, or an error naming
// each of d's fields that is missing.
func NewFollowForm(d FollowFormDeps) (*FollowForm, error) {
	var errs []error
	if d.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewFollowForm was given no federation, "+bug))
	}
	if d.Fetcher.made() != nil {
		errs = append(errs, errors.New("app.NewFollowForm was given no fetcher, "+bug))
	}
	if d.Limit == nil {
		errs = append(errs, errors.New("app.NewFollowForm was given no limit by host, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewFollowForm was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &FollowForm{fed: d.Federation, fetch: d.Fetcher, limit: d.Limit, log: d.Log}, nil
}

// Made returns nil for a FollowForm that NewFollowForm made, and an error
// for any other, the zero FollowForm and a nil one among them.
func (f *FollowForm) Made() error {
	if f == nil || f.fed == nil {
		return errors.New("app.FollowForm was used without app.NewFollowForm, " + bug)
	}
	return nil
}

// Destination decides where the reader who typed the text typed goes to
// follow the blog named blogName.
//
// A blog that is not on the fediverse now, for any reason, and a site
// that does not federate, are ErrNotOnFediverse, with no lookup made. Text
// that is not a handle is FollowInvalid. The reader's server is looked up
// only when the site's lists admit it, and only while the limit of its
// host has a token: a host the lists refuse and a lookup that fails are
// FollowNotFound alike, and a host over its limit is FollowWait.
//
// The server's follow template is that of FEP-3b86's Follow intent, else
// OStatus's subscribe link. A template is used only when it is an https
// address that holds one of the variables {uri} and {object} outside its
// host and its user information; the reader is sent to it with every
// variable replaced by the blog's handle, escaped. A server with no such
// template is FollowManual.
func (f *FollowForm) Destination(ctx context.Context, blogName, typed string) (FollowAnswer, error) {
	if err := f.Made(); err != nil {
		return nil, err
	}
	handle, err := f.blogHandle(ctx, blogName)
	if err != nil {
		return nil, err
	}
	if len(typed) > maxTypedHandle {
		return FollowInvalid{}, nil
	}
	h, err := webfinger.ParseHandle(strings.TrimSpace(typed))
	if err != nil {
		return FollowInvalid{}, nil //nolint:nilerr // text that is no handle is an answer, not a failure
	}
	set, err := f.fed.Settings(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := f.fed.Lists(ctx)
	if err != nil {
		return nil, err
	}
	if lists.Admit(h.Host(), set.Mode) != federation.Admitted {
		return FollowNotFound{}, nil
	}
	if wait, ok := f.limit(h.Host()); !ok {
		return FollowWait{Seconds: max(1, int((wait+time.Second-1)/time.Second))}, nil
	}
	jrd, err := f.fetch.Lookup(ctx, h)
	if err != nil {
		f.log.InfoContext(ctx, "a reader's server could not be looked up for the follow form", "host", h.Host())
		return FollowNotFound{}, nil //nolint:nilerr // a lookup that fails is an answer to the reader, logged here, not a failure of the form
	}
	if to, ok := followURL(jrd, handle); ok {
		return FollowGoTo{URL: to}, nil
	}
	return FollowManual{Handle: handle}, nil
}

// blogHandle returns the handle of the blog named name, which must be on
// the fediverse now: ErrNotOnFediverse for any other.
func (f *FollowForm) blogHandle(ctx context.Context, name string) (string, error) {
	n, err := blog.ParseName(name)
	if err != nil {
		return "", ErrNotOnFediverse
	}
	fb, ok, err := f.fed.BlogNamed(ctx, name)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotOnFediverse
	}
	on, err := f.fed.Federating(ctx, fb.ID)
	if err != nil {
		return "", err
	}
	if !on {
		return "", ErrNotOnFediverse
	}
	return f.fed.Handle(n), nil
}

// followURL returns the address to send a reader to from the descriptor
// jrd, for the blog whose handle is handle: the first template of rel
// FEP-3b86's Follow, else the first of OStatus's subscribe, that
// followTemplate accepts.
func followURL(jrd webfinger.JRD, handle string) (string, bool) {
	for _, rel := range [...]string{webfinger.RelFollowIntent, webfinger.RelSubscribe} {
		for _, l := range jrd.Links {
			if l.Rel != rel {
				continue
			}
			if to, ok := followTemplate(l.Template, handle); ok {
				return to, true
			}
		}
	}
	return "", false
}

// followTemplate returns the address template names with handle in place
// of each of its variables, escaped as a query's value, and true when
// template is an https address with a host and no user information, and
// holds a variable; and false for any other, a relative one, a script's
// and one whose host is made by a variable included.
func followTemplate(template, handle string) (string, bool) {
	if template == "" || len(template) > maxFollowTemplate {
		return "", false
	}
	marked := template
	for _, v := range [...]string{followURIVariable, followObjectVariable} {
		marked = strings.ReplaceAll(marked, v, followMarker)
	}
	if marked == template {
		return "", false
	}
	u, err := url.Parse(marked)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		strings.Contains(u.Host, followMarker) {
		return "", false
	}
	escaped := url.QueryEscape(handle)
	out := template
	for _, v := range [...]string{followURIVariable, followObjectVariable} {
		out = strings.ReplaceAll(out, v, escaped)
	}
	to, err := url.Parse(out)
	if err != nil || to.Scheme != "https" || to.Host != u.Host {
		return "", false
	}
	return to.String(), true
}
