// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "sync"

// hostSlots counts the deliveries running to each server, in this process,
// so that no more than its field most run to one at once. It holds a host only while a
// delivery to it runs, so it holds no more hosts than deliveries run at
// once. Its methods are safe for concurrent use.
type hostSlots struct {
	mu   sync.Mutex
	held map[string]int
	most int
}

// newHostSlots returns the slots of most deliveries to each server.
func newHostSlots(most int) *hostSlots {
	return &hostSlots{held: map[string]int{}, most: most}
}

// take takes a slot of host, and reports whether one was free; a caller
// that took one gives it back.
func (s *hostSlots) take(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[host] >= s.most {
		return false
	}
	s.held[host]++
	return true
}

// give gives back a slot of host that take gave.
func (s *hostSlots) give(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[host] <= 1 {
		delete(s.held, host)
		return
	}
	s.held[host]--
}
