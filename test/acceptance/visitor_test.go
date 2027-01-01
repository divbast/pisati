// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
)

// The cookies the site sets over plain http on localhost, whose values
// are secrets: the session's, the flow's and the device's.
const (
	sessionCookie = "pisati-sid"
	flowCookie    = "pisati-flow"
	deviceCookie  = "pisati-device"
)

// secretCookies are those cookies.
var secretCookies = []string{sessionCookie, flowCookie, deviceCookie}

// visitor is a browser at the site s serves, as far as these tests need
// one. It keeps the cookies the site sets, and sends them back, as a
// browser does for one site; and it posts each form as a browser does
// from the site's own page, which the site's cross-origin check lets
// through. It follows no redirect: each test reads where an answer sends
// it. It keeps every value the site gave each cookie in secretCookies,
// by the cookie's name.
type visitor struct {
	s       *harness.Serving
	cookies map[string]string
	held    map[string][]string
}

// newVisitor returns a visitor of s with no cookies.
func newVisitor(s *harness.Serving) *visitor {
	return &visitor{s: s, cookies: make(map[string]string), held: make(map[string][]string)}
}

// get sends GET path, with the visitor's cookies.
func (v *visitor) get(ctx context.Context, path string) (harness.Response, error) {
	return v.do(ctx, http.MethodGet, path, http.Header{}, nil)
}

// post sends form to path, as a browser posts a form on the site's own
// page, with the visitor's cookies.
func (v *visitor) post(ctx context.Context, path string, form url.Values) (harness.Response, error) {
	header := http.Header{
		"Content-Type":   {"application/x-www-form-urlencoded"},
		"Sec-Fetch-Site": {"same-origin"},
		"Origin":         {baseURL},
	}
	return v.do(ctx, http.MethodPost, path, header, []byte(form.Encode()))
}

// do sends method path with header, the visitor's cookies, and body, and
// keeps each cookie the answer sets, or forgets it when the answer
// expires it.
func (v *visitor) do(ctx context.Context, method, path string, header http.Header, body []byte) (harness.Response, error) {
	if len(v.cookies) > 0 {
		pairs := make([]string, 0, len(v.cookies))
		for _, name := range slices.Sorted(maps.Keys(v.cookies)) {
			pairs = append(pairs, name+"="+v.cookies[name])
		}
		header.Set("Cookie", strings.Join(pairs, "; "))
	}
	resp, err := v.s.Do(ctx, nil, method, path, header, body)
	if err != nil {
		return resp, err
	}
	for _, line := range resp.Header.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(line)
		if err != nil {
			return resp, fmt.Errorf("%s %s set a cookie a browser would not take, %q: %w", method, path, line, err)
		}
		if c.MaxAge < 0 || (!c.Expires.IsZero() && c.Expires.Before(time.Now())) {
			delete(v.cookies, c.Name)
			continue
		}
		v.cookies[c.Name] = c.Value
		if slices.Contains(secretCookies, c.Name) {
			v.held[c.Name] = append(v.held[c.Name], c.Value)
		}
	}
	return resp, nil
}

// has reports whether the visitor holds the cookie name.
func (v *visitor) has(name string) bool {
	_, ok := v.cookies[name]
	return ok
}

// shown checks that resp, the answer to what, is 200 with one of the
// site's pages, and reports whether it is.
func shown(tb testing.TB, checks *harness.Checks, what string, resp harness.Response, err error) bool {
	tb.Helper()
	harness.Answers(tb, what+" answers 200", http.StatusOK, resp, err)
	if err != nil || resp.Status != http.StatusOK {
		answered(tb, what, resp, err)
		return false
	}
	isPage(checks, what, resp)
	return true
}

// sentTo checks that resp, the answer to what, is 303 See Other to where,
// and reports whether it is.
func sentTo(tb testing.TB, checks *harness.Checks, what string, resp harness.Response, err error, where string) bool {
	tb.Helper()
	harness.Answers(tb, what+" answers 303", http.StatusSeeOther, resp, err)
	if err != nil || resp.Status != http.StatusSeeOther {
		answered(tb, what, resp, err)
		return false
	}
	got := resp.Header.Get("Location")
	harness.Equal(checks, what+" sends the browser to "+where, where, got)
	return got == where
}

// answered logs what the site answered to what, when it was not what a
// check wanted, so that the failure shows the page the site served.
func answered(tb testing.TB, what string, resp harness.Response, err error) {
	tb.Helper()
	if err == nil {
		tb.Logf("%s answered %d, sending the browser to %q: %s", what, resp.Status, resp.Header.Get("Location"),
			harness.Clip(string(resp.Body)))
	}
}
