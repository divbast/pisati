// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/web/msg"
)

// logLine is one entry of the security log as the page lists it, each
// part in the catalogue's words: what happened, when, from which browser
// and system, "" for the operator's, which have none, and who did it.
type logLine struct {
	text, when, agent, by string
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
		line := logLine{text: text, when: msg.DateTime(l, e.At)}
		switch e.Actor {
		case app.ActorAccount:
			// The account's own events always name the browser and system,
			// as unknown ones when the User-Agent told of neither.
			line.agent, line.by = msg.SessionAgent(l, e.Agent), msg.ByYou(l)
		case app.ActorOperatorCLI:
			line.by = msg.ByOperator(l)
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
	if words, ok := eventWords()[e.Kind]; ok {
		text = words(l, e)
	}
	if text == "" {
		return "", fmt.Errorf("an event of the kind %d, which web cannot word, which is a bug in Pisati", e.Kind)
	}
	return text, nil
}

// eventWords returns, for each kind of event web can word, what words it,
// in l, with what the event names: a sign-in's method, the factor added
// or removed, the provider's name as it was when the event was written,
// the role given, or the kind of reset.
func eventWords() map[app.EventKind]func(msg.Lang, app.Event) string {
	return map[app.EventKind]func(msg.Lang, app.Event) string{
		app.EventAccountCreated: eventPlainWords(msg.EventCreated),
		app.EventSignedIn: func(l msg.Lang, e app.Event) string {
			name, _ := e.Detail.Provider()
			return msg.EventSignedIn(l, e.Method, name)
		},
		app.EventMethodAdded:       func(l msg.Lang, e app.Event) string { return msg.EventMethodAdded(l, e.Factor) },
		app.EventMethodRemoved:     func(l msg.Lang, e app.Event) string { return msg.EventMethodRemoved(l, e.Factor) },
		app.EventPasswordChanged:   eventPlainWords(msg.EventPasswordChanged),
		app.EventRecoveryCodesMade: eventPlainWords(msg.EventCodesMade),
		app.EventRecoveryCodeUsed:  eventPlainWords(msg.EventCodeUsed),
		app.EventRecoveryCompleted: eventPlainWords(msg.EventRecovered),
		app.EventProviderLinked: func(l msg.Lang, e app.Event) string {
			name, _ := e.Detail.Provider()
			return msg.EventProviderLinked(l, name)
		},
		app.EventProviderUnlinked: func(l msg.Lang, e app.Event) string {
			name, _ := e.Detail.Provider()
			return msg.EventProviderUnlinked(l, name)
		},
		app.EventSessionRevoked:       eventPlainWords(msg.EventSessionRevoked),
		app.EventOtherSessionsRevoked: eventPlainWords(msg.EventOthersRevoked),
		app.EventSignedOutEverywhere:  eventPlainWords(msg.EventSignedOutEverywhere),
		app.EventExported:             eventPlainWords(msg.EventExported),
		app.EventRoleChanged: func(l msg.Lang, e app.Event) string {
			role, _ := e.Detail.Role()
			return msg.EventRoleChanged(l, role)
		},
		app.EventDisabled: eventPlainWords(msg.EventDisabled),
		app.EventEnabled:  eventPlainWords(msg.EventEnabled),
		app.EventReset: func(l msg.Lang, e app.Event) string {
			kind, _ := e.Detail.Reset()
			return msg.EventReset(l, kind)
		},
		app.EventBecameOwner:     eventPlainWords(msg.EventBecameOwner),
		app.EventGaveOwnership:   eventPlainWords(msg.EventGaveOwnership),
		app.EventApproved:        eventPlainWords(msg.EventApproved),
		app.EventShareMade:       eventPlainWords(msg.EventShareMade),
		app.EventShareWithdrawn:  eventPlainWords(msg.EventShareWithdrawn),
		app.EventAddressAdded:    eventPlainWords(msg.EventAddressAdded),
		app.EventAddressChanged:  eventPlainWords(msg.EventAddressChanged),
		app.EventAddressRemoved:  eventPlainWords(msg.EventAddressRemoved),
		app.EventAddressReported: eventPlainWords(msg.EventAddressReported),
		app.EventPasswordReset:   eventPlainWords(msg.EventPasswordReset),
	}
}

// eventPlainWords returns words as eventWords takes them, for a kind of
// event that names nothing beside its kind.
func eventPlainWords(words func(msg.Lang) string) func(msg.Lang, app.Event) string {
	return func(l msg.Lang, _ app.Event) string { return words(l) }
}
