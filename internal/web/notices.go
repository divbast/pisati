// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/web/msg"
)

// dismissPattern dismisses, in the session that posts it, the notice
// whose public ID is id.
const dismissPattern = "/account/notices/{id}/dismiss"

// dismissPath returns the path of the form that dismisses the notice
// whose public ID is id.
func dismissPath(id string) string {
	return "/account/notices/" + url.PathEscape(id) + "/dismiss"
}

// noticeItem is one notice as a page shows it: its public ID, and its
// text in the catalogue's words.
type noticeItem struct {
	id, text string
}

// isAccountPage reports whether path is one of the account's pages, which
// show the notices: the sign-in and security page and those under it, and
// the set-up of how the account signs in and those under it.
func isAccountPage(path string) bool {
	for _, root := range []string{accountPath, enrolPath} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

// withNotices puts in p the notices r's session shows now, the newest
// first, when r is for one of the account's pages, as isAccountPage says,
// and its answer, of status, is a success; none otherwise, nor for a
// request with no session. An error is the notices' that cannot be read,
// or one of a kind web does not know.
func (s *Site) withNotices(r *http.Request, status int, p *page) error {
	if status < http.StatusOK || status >= http.StatusMultipleChoices || !isAccountPage(r.URL.Path) {
		return nil
	}
	sess, ok := SessionFrom(r.Context())
	if !ok {
		return nil
	}
	live, err := s.notices.Live(r.Context(), sess)
	if err != nil {
		return err
	}
	for _, n := range live {
		text, err := noticeText(p.lang, n)
		if err != nil {
			return err
		}
		p.notices = append(p.notices, noticeItem{id: n.ID.String(), text: text})
	}
	return nil
}

// noticeText returns n's text in l, as the catalogue words its kind, with
// its date, and its browser and system for a kind that names them; an
// error for a kind web does not know, which is a bug.
func noticeText(l msg.Lang, n app.Notice) (string, error) {
	switch n.Kind {
	case app.NoticeMethodChanged:
		return msg.NoticeMethodChanged(l, n.At), nil
	case app.NoticeRecovery:
		return msg.NoticeRecovery(l, n.At), nil
	case app.NoticeSecondStepFailed:
		return msg.NoticeSecondStepFailed(l, n.At, n.Agent), nil
	case app.NoticeNewBrowser:
		return msg.NoticeNewBrowser(l, n.At, n.Agent), nil
	}
	return "", fmt.Errorf("a notice of the kind %d, which web does not know, which is a bug in Pisati", n.Kind)
}

// dismissNotice answers the form that dismisses a notice in this session:
// the notice its path names by its public ID goes to
// app.Notices.Dismiss, and the browser back to the page that sent the
// form, as returnPage gives it, or the account's page. A path that names
// no notice of the account is 404.
func (s *Site) dismissNotice(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue("id"))
	if !ok {
		s.WriteError(w, r, &app.NotFound{})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.notices.Dismiss(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, s.returnPage(r, localPath{path: accountPath}).String())
}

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
// removed, the site's provider's name, the role given, or the kind of
// reset. It is an error, a bug, for a kind web does not know, and for one
// whose detail the catalogue has no words for.
func (s *Site) eventText(l msg.Lang, e app.Event) (string, error) {
	var text string
	switch e.Kind {
	case app.EventAccountCreated:
		text = msg.EventCreated(l)
	case app.EventSignedIn:
		text = msg.EventSignedIn(l, e.Method, s.provider)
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
		text = msg.EventProviderLinked(l, s.provider)
	case app.EventProviderUnlinked:
		text = msg.EventProviderUnlinked(l, s.provider)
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
	}
	if text == "" {
		return "", fmt.Errorf("an event of the kind %d, which web cannot word, which is a bug in Pisati", e.Kind)
	}
	return text, nil
}
