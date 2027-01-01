// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package site holds Pisati's rules for the site as a whole, as pure
// functions that take values and return decisions: its Mode, which says
// whether it serves many accounts or one, its Name and Description, and
// the Switches for the reader, Chorus and members-only reading. Check,
// StartCheck and SignUpOpen say what a Mode allows.
package site

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// The bounds of the site's texts, in characters.
const (
	// MinNameChars is the fewest characters a name has, once trimmed.
	MinNameChars = 1
	// MaxNameChars is the most characters a name has, once trimmed.
	MaxNameChars = 60
	// MaxDescriptionChars is the most characters a description has, once
	// trimmed.
	MaxDescriptionChars = 200
)

// The ways the text parsers refuse. Each is returned as it is, so its
// message is fixed and never holds the text.
var (
	// ErrNameLength is a name of fewer than MinNameChars or more than
	// MaxNameChars characters, once trimmed.
	ErrNameLength = errors.New("the site's name must have 1 to 60 characters")
	// ErrNameForm is a name that is not valid UTF-8 or that holds what
	// render.BreaksLine reports.
	ErrNameForm = errors.New("the site's name must be one line of plain text")
	// ErrDescriptionLength is a description of more than
	// MaxDescriptionChars characters, once trimmed.
	ErrDescriptionLength = errors.New("the site's description may have at most 200 characters")
	// ErrDescriptionForm is a description that is not valid UTF-8 or that
	// holds what render.BreaksLine reports.
	ErrDescriptionForm = errors.New("the site's description must be one line of plain text")
)

// Name is the site's name: one line of plain text of 1 to 60 characters,
// with no space at either end. The zero Name is no name, which ParseName
// never returns.
type Name struct {
	text string
}

// DefaultName returns the name a site starts with, Pisati.
func DefaultName() Name {
	return Name{text: "Pisati"}
}

// ParseName returns s as a Name, with the white space at either end
// trimmed. Checked in this order, it returns ErrNameLength when what is
// left has fewer than MinNameChars or more than MaxNameChars characters,
// and ErrNameForm when it is not valid UTF-8 or holds a character that
// render.BreaksLine reports.
func ParseName(s string) (Name, error) {
	t, err := oneLine(s, MinNameChars, MaxNameChars, ErrNameLength, ErrNameForm)
	return Name{text: t}, err
}

// String returns the name; "" for the zero Name.
func (n Name) String() string {
	return n.text
}

// Description is the site's short description: one line of plain text of
// at most 200 characters, with no space at either end. The zero
// Description is none.
type Description struct {
	text string
}

// ParseDescription returns s as a Description, with the white space at
// either end trimmed, by ParseName's rules for a text of 0 to
// MaxDescriptionChars characters: ErrDescriptionLength, then
// ErrDescriptionForm.
func ParseDescription(s string) (Description, error) {
	t, err := oneLine(s, 0, MaxDescriptionChars, ErrDescriptionLength, ErrDescriptionForm)
	return Description{text: t}, err
}

// String returns the description; "" for none.
func (d Description) String() string {
	return d.text
}

// oneLine returns s trimmed when it is one line of plain text of min to
// max characters, else "" and badLength or badForm.
func oneLine(s string, minChars, maxChars int, badLength, badForm error) (string, error) {
	t := strings.TrimSpace(s)
	if n := utf8.RuneCountInString(t); n < minChars || n > maxChars {
		return "", badLength
	}
	if !utf8.ValidString(t) || strings.ContainsFunc(t, render.BreaksLine) {
		return "", badForm
	}
	return t, nil
}

// Settings are what an admin sets for the site with the CLI. The zero
// Settings are not the defaults: DefaultSettings gives those.
type Settings struct {
	Name        Name
	Description Description
	// Reader turns the site-wide reader on.
	Reader Switch
	// Chorus turns Chorus on; it needs the reader.
	Chorus Switch
	// MembersOnly asks for a sign-in to read anything.
	MembersOnly Switch
	// Subscriptions is the admins' switch for email subscriptions to the
	// site's blogs. Each blog is off until its owner turns it on.
	Subscriptions Switch
	// API turns the API at /api/v1 on or off. Off, no token works and no
	// new one can be made; the tokens themselves are kept.
	API Switch
	// Apps lets writers approve writing apps for their blogs.
	Apps Switch
}

// DefaultSettings returns the settings a site starts with: the default
// name, no description, and every switch off but Subscriptions and API,
// which are on.
func DefaultSettings() Settings {
	return Settings{Name: DefaultName(), Subscriptions: On, API: On}
}
