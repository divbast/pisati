// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile

import (
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

const (
	// MaxFile is the most bytes a file may hold.
	MaxFile = 327_680
	// MaxFrontMatter is the most bytes a front matter block may hold,
	// from the line after its opening --- to its closing line.
	MaxFrontMatter = 65_536
	// MaxDepth is the deepest a front matter block's YAML may nest.
	MaxDepth = 16
)

// Draft is what a file gives a new draft. Each field holds the file's
// text as it came, for the use case to check by the editor's rules, but
// Kind, Font and Dir, which are among the values the editor offers, and
// Date. A Kind, Font or Dir the front matter does not name is the zero
// value, the default; a Slug it does not name is the file name's,
// cleaned, which is "" when the name holds nothing a slug keeps, and
// SlugGiven tells the two apart: true for the front matter's. Date is
// post.NoDate or a post.At, never nil.
type Draft struct {
	Kind                    post.Kind
	Title, Text, Slug, Lang string
	SlugGiven               bool
	Date                    post.DateGiven
	Font                    render.Font
	Dir                     render.Dir
}

// Note is what a writer is told of a file that made a draft.
//
//sumtype:decl
type Note interface {
	note()
}

// KeysNotUsed names the front matter's keys that nothing reads, as the
// file spelt them, sorted.
type KeysNotUsed struct {
	Keys []string
}

// TagsLeftOut names the tags of the front matter that are no hashtag,
// in the order it gave them.
type TagsLeftOut struct {
	Tags []string
}

// FrontMatterUnread is a file that starts as front matter does whose
// block never closes, is too large, does not parse within the limits or
// is not a set of keys. The whole file is the draft's text.
type FrontMatterUnread struct{}

func (KeysNotUsed) note()       {}
func (TagsLeftOut) note()       {}
func (FrontMatterUnread) note() {}

// The notes.
var (
	_ Note = KeysNotUsed{}
	_ Note = TagsLeftOut{}
	_ Note = FrontMatterUnread{}
)

// Refusal is why a file is refused. The zero Refusal is unspecified.
type Refusal uint8

// The refusals.
const (
	// RefusedEnding is a name whose ending is not .md, .markdown or .txt.
	RefusedEnding Refusal = iota + 1
	// RefusedExtraCopy is a name the export gives its copy of a text that
	// differs from the working copy.
	RefusedExtraCopy
	// RefusedTooLarge is a file of more than MaxFile bytes, or one whose
	// text, after its front matter, holds more than render.MaxTextBytes.
	RefusedTooLarge
	// RefusedNotText is a file that is not UTF-8, or that holds a NUL.
	RefusedNotText
	// RefusedValue is a front matter value that is not one its key takes.
	RefusedValue
)

// RefusedError is a file refused, and why. For RefusedValue, Key is the
// key, in lower case, and Err says what is wrong with its value.
type RefusedError struct {
	Why Refusal
	Key string
	Err error
}

// Error says why the file was refused.
func (e *RefusedError) Error() string {
	switch e.Why {
	case RefusedEnding:
		return "the file's name does not end in .md, .markdown or .txt"
	case RefusedExtraCopy:
		return "the file is the export's copy of a text that differs from the working copy"
	case RefusedTooLarge:
		return "the file is too large"
	case RefusedNotText:
		return "the file is not text"
	case RefusedValue:
		if e.Err == nil {
			return "the front matter's value of " + e.Key + " cannot be used"
		}
		return "the front matter's value of " + e.Key + " cannot be used: " + e.Err.Error()
	}
	return "the file is refused"
}

// Unwrap returns what is wrong with a refused value; nil for any other
// refusal.
func (e *RefusedError) Unwrap() error { return e.Err }

// Read reads the file named name that holds data, and returns the draft
// it makes with what the writer is told of it, or a *RefusedError. tagsIn
// returns the hashtags a text holds in a font, and is given the draft's;
// an error from it is returned as it is. Only the last part of name
// after any / or \ is read, and only to check its ending and to make a
// slug.
func Read(name string, data []byte, tagsIn func(text string, font render.Font) ([]string, error)) (Draft, []Note, error) {
	slug, err := nameSlug(name)
	if err != nil {
		return Draft{}, nil, err
	}
	text, err := plainText(data)
	if err != nil {
		return Draft{}, nil, err
	}
	d := Draft{Text: text, Slug: slug, Date: post.NoDate{}}
	var keys map[string]*yaml.Node
	var notes []Note
	switch block, body, opened, closed := split(text); {
	case !opened:
	case !closed:
		notes = []Note{FrontMatterUnread{}}
	default:
		var ok bool
		if keys, ok = parse(block); ok {
			d.Text = body
		} else {
			notes = []Note{FrontMatterUnread{}}
		}
	}
	// A text the renderer refuses could never be saved, and tagsIn could
	// not read it.
	if len(d.Text) > render.MaxTextBytes {
		return Draft{}, nil, &RefusedError{Why: RefusedTooLarge}
	}
	if keys == nil {
		return d, notes, nil
	}
	return apply(d, keys, tagsIn)
}

// plainText returns data as text: without a UTF-8 byte order mark, and
// with each CRLF line end made LF. It refuses data of more than MaxFile
// bytes, and data that then is not UTF-8 or holds a NUL.
func plainText(data []byte) (string, error) {
	if len(data) > MaxFile {
		return "", &RefusedError{Why: RefusedTooLarge}
	}
	s := strings.TrimPrefix(string(data), "\uFEFF")
	if !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return "", &RefusedError{Why: RefusedNotText}
	}
	return strings.ReplaceAll(s, "\r\n", "\n"), nil
}
