// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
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
	vals, err := f.blogValues(ctx, blogName)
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
	if to, ok := followURL(jrd, vals); ok {
		return FollowGoTo{URL: to}, nil
	}
	return FollowManual{Handle: vals.handle}, nil
}

// blogValues returns the handle and the actor's address of the blog named
// name, which must be on the fediverse now: ErrNotOnFediverse for any
// other.
func (f *FollowForm) blogValues(ctx context.Context, name string) (followValues, error) {
	n, err := blog.ParseName(name)
	if err != nil {
		return followValues{}, ErrNotOnFediverse
	}
	fb, ok, err := f.fed.BlogNamed(ctx, name)
	if err != nil {
		return followValues{}, err
	}
	if !ok {
		return followValues{}, ErrNotOnFediverse
	}
	on, err := f.fed.Federating(ctx, fb.ID)
	if err != nil {
		return followValues{}, err
	}
	if !on {
		return followValues{}, ErrNotOnFediverse
	}
	if f.fed.addrsErr != nil {
		return followValues{}, ErrNotOnFediverse
	}
	return followValues{handle: f.fed.Handle(n), actor: f.fed.addrs.Actor(fb.Public)}, nil
}

// followValues are what a follow template's variables are filled with:
// the blog's handle for OStatus's, its actor's address for FEP-3b86's.
type followValues struct{ handle, actor string }

// followVariable matches one variable of a template: "{" and a name of
// letters, digits, hyphens and underscores, "}".
var followVariable = regexp.MustCompile(`\{[A-Za-z0-9_-]+\}`)

// followURL returns the address to send a reader to from the descriptor
// jrd, for the blog v describes: the first template of rel FEP-3b86's
// Follow, else the first of OStatus's subscribe, that followTemplate
// accepts.
func followURL(jrd webfinger.JRD, v followValues) (string, bool) {
	for _, c := range [...]struct{ rel, variable, value string }{
		{webfinger.RelFollowIntent, followObjectVariable, v.actor},
		{webfinger.RelSubscribe, followURIVariable, v.handle},
	} {
		for _, l := range jrd.Links {
			if l.Rel != c.rel {
				continue
			}
			if to, ok := followTemplate(l.Template, c.variable, c.value, c.rel == webfinger.RelFollowIntent); ok {
				return to, true
			}
		}
	}
	return "", false
}

// followTemplate returns the address template names with value, escaped
// for a query, in place of its variable named variable, and true when
// template is an https address with a host and no user information, holds
// that variable, and has no variable in its host; and false for any other,
// a relative one and a script's included. With wipe, every other
// variable of the template is replaced by the empty string, as FEP-3b86
// asks of a server that does not know it.
func followTemplate(template, variable, value string, wipe bool) (string, bool) {
	if template == "" || len(template) > maxFollowTemplate || !strings.Contains(template, variable) {
		return "", false
	}
	u, err := url.Parse(followVariable.ReplaceAllString(template, followMarker))
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		strings.Contains(u.Host, followMarker) {
		return "", false
	}
	escaped := url.QueryEscape(value)
	out := followVariable.ReplaceAllStringFunc(template, func(m string) string {
		switch {
		case m == variable:
			return escaped
		case wipe:
			return ""
		}
		return m
	})
	to, err := url.Parse(out)
	if err != nil || to.Scheme != "https" || to.Host != u.Host {
		return "", false
	}
	return to.String(), true
}
