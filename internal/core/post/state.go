// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import "time"

// State is where a post stands: a Draft, Scheduled or Published.
//
//sumtype:decl
type State interface {
	state()
}

// Draft is a post only its writer sees, apart from a share link.
type Draft struct{}

// Scheduled is a post that publishes at At.
type Scheduled struct {
	At time.Time
}

// Published is a post its readers see. First is when it first went
// public, which publishing it again, or after unpublishing it, keeps.
type Published struct {
	First time.Time
}

func (Draft) state()     {}
func (Scheduled) state() {}
func (Published) state() {}

// StateName returns s as the database spells it: draft (for nil too),
// scheduled or published.
func StateName(s State) string {
	switch s.(type) {
	case Scheduled:
		return "scheduled"
	case Published:
		return "published"
	case Draft, nil:
	}
	return "draft"
}
