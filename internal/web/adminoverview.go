// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// overviewView is what the panel's overview shows: its counts; whether it
// counts sign-ups, as a multi-user site has them; whether it links to the
// page that moves the site's ownership, as it does for the owner; and the
// version of Pisati.
type overviewView struct {
	o       app.Overview
	signups bool
	owner   bool
	version string
}

// adminOverviewPage serves the panel's overview: what waits for the
// admins, what needs their attention, and the site's counts.
func (s *Site) adminOverviewPage(w http.ResponseWriter, r *http.Request) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	l := msg.English
	v := overviewView{
		o: o, signups: s.mode == site.ModeMulti, owner: sess.Account().Role == account.RoleOwner, version: s.version,
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminOverview(l), adminPath, o, overviewContent(l, v))
}
