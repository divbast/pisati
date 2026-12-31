// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"errors"
	"strconv"
)

// The ways rendering refuses. Each is returned as it is, so its message
// is fixed and never holds what a writer wrote.
var (
	// ErrHighlightBudget means a page comparison could not finish
	// because the highlighter ran out of time.
	ErrHighlightBudget = errors.New("highlighting ran out of its time before the page was whole")
	// ErrNoDocument is a code-font post, which opens as plain text.
	ErrNoDocument = errors.New("a post in the code font is one plain block, and has no document")
	// ErrTextTooLong is a text of more than MaxTextBytes bytes.
	ErrTextTooLong = errors.New("the text is longer than " + strconv.Itoa(MaxTextBytes) + " bytes")
	// ErrDocumentTooLarge is a text of an allowed length whose editor
	// document would be too large, or would not hold all of the text.
	ErrDocumentTooLarge = errors.New("the text's editor document would be too large")
	// ErrNoMaths is a text to be rendered with maths on, by a Renderer
	// made without a maths parser or given no Maths to draw it.
	ErrNoMaths = errors.New("maths is on, but the renderer was given no maths parser or no maths engine")
	// ErrTooDeep is a text whose HTML nests elements more than 512
	// deep, which x/net/html's parser, and so the cleaning step, refuses.
	ErrTooDeep = errors.New("the text nests elements inside one another more than 512 deep")
	// ErrNoClock is a Config with no Clock, which highlighting's budget
	// is measured by.
	ErrNoClock = errors.New("the renderer was given no clock")
	// ErrBasePathForm is a base path ParseBasePath refuses.
	ErrBasePathForm = errors.New("the base path must be / or a blog's name between two slashes, such as /notes/")
	// ErrMentionLink is a mention or a link NewMentionLinks refuses.
	ErrMentionLink = errors.New("a mention's link must be an absolute https address for a mention as @user@host")
)
