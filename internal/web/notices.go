// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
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
	case app.NoticeAddressChanged:
		return msg.NoticeAddressChanged(l, n.At), nil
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
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.notices.Dismiss(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, s.returnPage(r, localPath{path: accountPath}).String())
}
