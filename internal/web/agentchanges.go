// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"container/list"
	"sync"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// agentChangesKept is how many sessions agentChanges remembers a change
// of browser for at most: 65,536, as each per-IP limiter's table keeps.
const agentChangesKept = 1 << 16

// agentChanges remembers, for each session whose request last came from
// another browser or system than it signed in from, which one that was,
// so that the change is warned of once, and again only when the browser
// or system changes once more. It keeps at most agentChangesKept
// sessions, in memory alone: when it holds as many, the session it heard
// from longest ago is forgotten, and a change of that session's is warned
// of again. Its methods are safe for concurrent use.
type agentChanges struct {
	mu    sync.Mutex
	seen  map[account.PublicID]*list.Element
	order *list.List
}

// agentSeen is one session's remembered change: its public ID, and the
// browser and system its request last came from.
type agentSeen struct {
	session account.PublicID
	agent   auth.Agent
}

// newAgentChanges returns an agentChanges that remembers nothing yet.
func newAgentChanges() *agentChanges {
	return &agentChanges{seen: make(map[account.PublicID]*list.Element), order: list.New()}
}

// changed reports whether a request of session from now, which is not
// the browser and system the session signed in from, is a change to warn
// of: true unless the session's last request came from now too. It
// remembers now for the session.
func (c *agentChanges) changed(session account.PublicID, now auth.Agent) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.seen[session]; ok {
		c.order.MoveToFront(e)
		// The list holds agentSeen values alone.
		if s, ok := e.Value.(*agentSeen); ok {
			if s.agent == now {
				return false
			}
			s.agent = now
		}
		return true
	}
	if c.order.Len() >= agentChangesKept {
		oldest := c.order.Back()
		if s, ok := oldest.Value.(*agentSeen); ok {
			delete(c.seen, s.session)
		}
		c.order.Remove(oldest)
	}
	c.seen[session] = c.order.PushFront(&agentSeen{session: session, agent: now})
	return true
}

// back forgets session's change, as its request came from the browser and
// system it signed in from again: a change after that is a new one.
func (c *agentChanges) back(session account.PublicID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.seen[session]; ok {
		delete(c.seen, session)
		c.order.Remove(e)
	}
}

// len returns how many sessions c remembers a change for.
func (c *agentChanges) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
