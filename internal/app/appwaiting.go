// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/indieauth"
)

const (
	appWaitingLife = 10 * time.Minute
	appWaitingEach = 5
	appWaitingAll  = 4096
)

// The bindings retain the request's spelling for the exchange. Only the
// parsed addresses ever decide ownership or where to redirect.
type pendingApp struct {
	user                        auth.UserID
	request                     indieauth.AuthRequest
	to                          indieauth.ApprovedRedirect
	clientID, redirectURI, name string
	blogs                       []account.PublicID
	profile                     bool
}

type waitingApp struct {
	digest  auth.Digest
	ends    time.Time
	pending *pendingApp
}

// A single queue gives both bounds the same eviction order, even when
// several requests arrive at the same instant.
type appWaiting struct {
	mu    sync.Mutex
	queue []waitingApp
}

func (w *appWaiting) put(now time.Time, handle auth.Token, p *pendingApp) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queue = slices.DeleteFunc(w.queue, func(e waitingApp) bool { return !now.Before(e.ends) })
	first, n := -1, 0
	digest := handle.Digest()
	for i, e := range w.queue {
		if e.digest.Equal(digest) {
			return errors.New("a consent handle was drawn twice")
		}
		if e.pending.user == p.user {
			if first < 0 {
				first = i
			}
			n++
		}
	}
	if n >= appWaitingEach {
		w.queue = slices.Delete(w.queue, first, first+1)
	}
	if len(w.queue) >= appWaitingAll {
		w.queue = slices.Delete(w.queue, 0, 1)
	}
	w.queue = append(w.queue, waitingApp{digest: digest, ends: now.Add(appWaitingLife), pending: p})
	return nil
}

func (w *appWaiting) take(now time.Time, user auth.UserID, handle string) (pendingApp, error) {
	t, ok := auth.ParseToken(handle)
	if !ok {
		return pendingApp{}, &ConsentPageError{Why: AppFaultEnded}
	}
	digest := t.Digest()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, e := range w.queue {
		if e.pending.user == user && e.digest.Equal(digest) {
			w.queue = slices.Delete(w.queue, i, i+1)
			if now.Before(e.ends) {
				return *e.pending, nil
			}
			break
		}
	}
	return pendingApp{}, &ConsentPageError{Why: AppFaultEnded}
}
