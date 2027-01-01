// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	"strings"
	"unicode"

	"github.com/k3a/html2text"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// Parts is one message's subject and parts, ready to send.
type Parts struct {
	// Subject is the subject, fit for the header (mail.CleanSubject).
	Subject string
	// Flowed is the text part, laid out as format=flowed.
	Flowed string
	// HTML is the HTML part, or "" for a message of text alone.
	HTML string
}

// plainText returns the text of mailHTML, HTML a message holds: written
// by k3a/html2text from its text form (mail.TextFormOf), so each link is
// kept as its text and its address, and laid out by the form's Finish.
func plainText(mailHTML string) (string, error) {
	form, err := mail.TextFormOf(mailHTML)
	if err != nil {
		return "", err
	}
	converted := html2text.HTML2TextWithOptions(form.HTML(), html2text.WithUnixLineBreaks(), html2text.WithListSupport())
	return form.Finish(converted), nil
}

// cleanText returns s, text an admin wrote, fit for a text part: text
// that is not UTF-8 replaced, line breaks as LF, control characters but
// tabs gone, each line without trailing spaces, and no blank line at
// either end.
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// flowed lays text out as format=flowed.
func flowed(text string) string {
	return mailkit.EncodeFlowed(text, mailkit.FlowedWidth)
}
