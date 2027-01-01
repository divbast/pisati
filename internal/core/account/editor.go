// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import "github.com/pisati-platform/pisati/internal/core/closed"

// Editor is the editor an account chooses for writing. Its zero value is the pad.
type Editor uint8

const (
	// EditorPad writes Markdown as text.
	EditorPad Editor = iota
	// EditorRich shows formatting while writing.
	EditorRich
)

// String returns the editor's spelling in the database, or "" for an unknown editor.
func (e Editor) String() string {
	switch e {
	case EditorPad:
		return "pad"
	case EditorRich:
		return "rich"
	}
	return ""
}

// ParseEditor reads an editor's spelling, returning false for any unknown name.
func ParseEditor(s string) (Editor, bool) {
	return closed.Parse(s, EditorPad)
}
