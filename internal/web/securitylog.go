// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// logLine is one entry of the security log as the page lists it, each
// part in the catalogue's words: what happened, when, from which browser
// and system, "" for the operator's, which have none, and who did it, "" for
// events from app servers and ended tokens, which name neither, and for the
// site's change of provider, a setting and no command; and
// whether it is not proven.
type logLine struct {
	text, when, agent, by string
	unproven              bool
}

// logLines returns events, the account's security log, as the page lists
// them, in their order, or an error for one web cannot word, which is a
// bug.
func (s *Site) logLines(l msg.Lang, events []app.Event) ([]logLine, error) {
	lines := make([]logLine, 0, len(events))
	for _, e := range events {
		text, err := s.eventText(l, e)
		if err != nil {
			return nil, err
		}
		line := logLine{text: text, when: msg.DateTime(l, e.At), unproven: e.Unproven}
		switch e.Actor {
		case app.ActorAccount:
			// A call using a token or exchanging a code does not come
			// from a signed-in browser. Never attribute it to the writer.
			if e.Kind == app.EventTokenRefused || e.Kind == app.EventAppApproved || e.Kind == app.EventTokenCodeReused {
				break
			}
			// The account's own events always name the browser and system,
			// as unknown ones when the User-Agent told of neither.
			line.agent, line.by = msg.SessionAgent(l, e.Agent), msg.ByYou(l)
		case app.ActorOperatorCLI:
			if e.Kind != app.EventProviderReplaced {
				line.by = msg.ByOperator(l)
			}
		case app.ActorAdmin:
			line.by = msg.ByAdmin(l)
		default:
			return nil, fmt.Errorf("an event by the actor %d, which web does not know, which is a bug in Pisati", e.Actor)
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// eventText returns what e tells of, in l, as the catalogue words its
// kind, with what that kind names: a sign-in's method, the factor added or
// removed, the provider's name as it was when the event was written, the
// role given, or the kind of reset. It is an error, a bug, for a kind web
// does not know, and for one whose detail the catalogue has no words for.
func (s *Site) eventText(l msg.Lang, e app.Event) (string, error) {
	var text string
	switch e.Kind {
	case app.EventAccountCreated:
		text = msg.EventCreated(l)
	case app.EventSignedIn:
		name, _ := e.Detail.Provider()
		text = msg.EventSignedIn(l, e.Method, name)
	case app.EventMethodAdded:
		text = msg.EventMethodAdded(l, e.Factor)
	case app.EventMethodRemoved:
		text = msg.EventMethodRemoved(l, e.Factor)
	case app.EventPasswordChanged:
		text = msg.EventPasswordChanged(l)
	case app.EventRecoveryCodesMade:
		text = msg.EventCodesMade(l)
	case app.EventRecoveryCodeUsed:
		text = msg.EventCodeUsed(l)
	case app.EventRecoveryCompleted:
		text = msg.EventRecovered(l)
	case app.EventProviderLinked:
		name, _ := e.Detail.Provider()
		text = msg.EventProviderLinked(l, name)
	case app.EventProviderUnlinked:
		name, _ := e.Detail.Provider()
		text = msg.EventProviderUnlinked(l, name)
	case app.EventSessionRevoked:
		text = msg.EventSessionRevoked(l)
	case app.EventOtherSessionsRevoked:
		text = msg.EventOthersRevoked(l)
	case app.EventSignedOutEverywhere:
		text = msg.EventSignedOutEverywhere(l)
	case app.EventExported:
		text = msg.EventExported(l)
	case app.EventRoleChanged:
		role, _ := e.Detail.Role()
		text = msg.EventRoleChanged(l, role)
	case app.EventDisabled:
		text = msg.EventDisabled(l)
	case app.EventEnabled:
		text = msg.EventEnabled(l)
	case app.EventReset:
		kind, _ := e.Detail.Reset()
		text = msg.EventReset(l, kind)
	case app.EventBecameOwner:
		text = msg.EventBecameOwner(l)
	case app.EventGaveOwnership:
		text = msg.EventGaveOwnership(l)
	case app.EventApproved:
		text = msg.EventApproved(l)
	case app.EventShareMade:
		text = msg.EventShareMade(l)
	case app.EventShareWithdrawn:
		text = msg.EventShareWithdrawn(l)
	case app.EventAddressAdded:
		text = msg.EventAddressAdded(l)
	case app.EventAddressChanged:
		text = msg.EventAddressChanged(l)
	case app.EventAddressRemoved:
		text = msg.EventAddressRemoved(l)
	case app.EventAddressReported:
		text = msg.EventAddressReported(l)
	case app.EventPasswordReset:
		text = msg.EventPasswordReset(l)
	case app.EventNewBlogsAllowed:
		text = msg.EventNewBlogsAllowed(l)
	case app.EventAppApproved:
		name, _ := e.Detail.Token()
		text = msg.EventAppApproved(l, name.String())
	case app.EventAppSignedIn:
		name, _ := e.Detail.Token()
		text = msg.EventAppSignedIn(l, name.String())
	case app.EventTokenCodeReused:
		name, _ := e.Detail.Token()
		text = msg.EventTokenCodeReused(l, name.String())
	case app.EventTokenMade:
		name, _ := e.Detail.Token()
		text = msg.EventTokenMade(l, name.String())
	case app.EventTokenRevoked:
		name, _ := e.Detail.Token()
		text = msg.EventTokenRevoked(l, name.String())
	case app.EventTokensEnded:
		text = msg.EventTokensEnded(l)
	case app.EventTokenRefused:
		name, _ := e.Detail.Token()
		text = msg.EventTokenRefused(l, name.String())
	case app.EventProviderReplaced:
		name, _ := e.Detail.Provider()
		text = msg.EventProviderReplaced(l, name)
	case app.EventLogAcknowledged:
		text = msg.EventLogAcknowledged(l)
	}
	if text == "" {
		return "", fmt.Errorf("an event of the kind %d, which web cannot word, which is a bug in Pisati", e.Kind)
	}
	return text, nil
}
