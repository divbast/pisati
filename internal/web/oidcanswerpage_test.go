// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// TestAnswerPageShowsWhatItNames: the page a provider's callback sends
// the browser on to shows what its query names, for a flow of the purpose
// it names, and is the 404 page for a query that names nothing it shows,
// or no purpose.
func TestAnswerPageShowsWhatItNames(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	for _, tc := range []struct {
		query  string
		status int
		says   string
	}{
		{"shown=passkey&purpose=sign-in", http.StatusOK, msg.ProveTitle(l)},
		{"shown=sign-up-closed&purpose=sign-in", http.StatusForbidden, msg.SignupClosed(l)},
		{"shown=waiting&purpose=sign-in", http.StatusOK, msg.WaitingTitle(l)},
		{"shown=failed&purpose=sign-in", http.StatusOK, msg.ProviderFailed(l, "Example ID")},
		{"shown=unreachable&purpose=sign-in", http.StatusOK, msg.ProviderUnreachable(l, "Example ID")},
		{"shown=start-over&purpose=sign-in", http.StatusOK, msg.StartOverTitle(l)},
		{"shown=nothing&purpose=sign-in", http.StatusNotFound, ""},
		{"shown=failed", http.StatusNotFound, ""},
		{"shown=failed&purpose=none", http.StatusNotFound, ""},
	} {
		w := p.do(request{target: "/oidc/answer?" + tc.query})
		if w.Code != tc.status || !strings.Contains(text(parse(t, w)), tc.says) {
			t.Errorf("GET /oidc/answer?%s = %d, want %d saying %q", tc.query, w.Code, tc.status, tc.says)
		}
	}
}

// TestTooManyAnswerCapsItsWait: the answer page that says the limit of
// new accounts held an account back gives the wait its query names as
// Retry-After, and never more than the limit ever makes anyone wait,
// whatever the query says: the browser can change the query.
func TestTooManyAnswerCapsItsWait(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{oidc: true})
	longest := int64(math.Ceil(1 / float64(httpx.NewAccountLimiterOptions().Rate)))
	for _, tc := range []struct {
		wait, want int64
	}{
		{60, 60},
		{longest, longest},
		{longest + 1, longest},
		{1 << 40, longest},
	} {
		target := "/oidc/answer?shown=too-many&purpose=sign-in&wait=" + strconv.FormatInt(tc.wait, 10)
		w := p.do(request{target: target})
		if got := w.Header().Get("Retry-After"); w.Code != http.StatusTooManyRequests ||
			got != strconv.FormatInt(tc.want, 10) {
			t.Errorf("GET %s = %d, Retry-After %q; want 429 and %d", target, w.Code, got, tc.want)
		}
	}
}
