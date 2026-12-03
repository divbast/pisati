// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"io"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/web/msg"
)

// StoreNothing is storeNothing, for the tests: no route of the site marks
// a page a cache could otherwise keep.
func StoreNothing(h http.Handler) http.Handler { return storeNothing(h) }

// FlowToken is flowToken, for the tests.
func FlowToken(r *http.Request, flows *app.Flows) (auth.Token, bool) { return flowToken(r, flows) }

// ParseSecondCode is parseSecondCode, for the tests.
func ParseSecondCode(s string) (app.SecondCode, bool) { return parseSecondCode(s) }

// CachePolicy is cachePolicy, for the tests.
func CachePolicy(h http.Handler) http.Handler { return cachePolicy(h) }

// Seen counts r as SessionMiddleware counts a request whose session
// cookie names no session Pisati knows of, for the tests.
func (b *BadCookies) Seen(r *http.Request) { b.seen(r) }

// AgentChanges is the middleware's memory of changes of browser, for the
// tests.
type AgentChanges = agentChanges

// NewAgentChanges is newAgentChanges, for the tests.
func NewAgentChanges() *AgentChanges { return newAgentChanges() }

// Changed is changed, for the tests.
func (c *agentChanges) Changed(session account.PublicID, now auth.Agent) bool {
	return c.changed(session, now)
}

// Back is back, for the tests.
func (c *agentChanges) Back(session account.PublicID) { c.back(session) }

// Len is len, for the tests.
func (c *agentChanges) Len() int { return c.len() }

// QRSVG is qrSVG, for the tests, as the function that renders it.
func QRSVG(l msg.Lang, content string) (func(context.Context, io.Writer) error, error) {
	c, err := qrSVG(l, content)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ParseUses is parseUses, for the tests.
func ParseUses(s string) (int, bool) { return parseUses(s) }

// InvalidsOf is invalidsOf, for the tests.
func InvalidsOf(err error) []*app.Invalid { return invalidsOf(err) }
