// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// ErrArguments is returned to FTS5 when a table names the tokenizer with
// arguments: it takes none.
var ErrArguments = errors.New("tokenizer: " + Name + " takes no arguments")

// Register registers FTS5 on conn, with the tokenizer as Name. A document
// is cut as Tokens cuts it, and a token at SamePosition is passed as
// colocated. A query is cut the same way, except that a CJK run gives its
// pairs, each at its own position, so that a phrase of pairs matches the
// run in order, and then its last rune: 東京都 gives 東京, 京都 and 都, and
// 京 gives 京, which the document holds too.
func Register(conn *sqlite3.Conn) error {
	return fts5.RegisterCustom(conn, func(api *fts5.API) error {
		return api.CreateTokenizer(Name, newFTS5)
	})
}

// newFTS5 makes the tokenizer for one FTS5 table.
func newFTS5(args []string) (fts5.Tokenizer, error) { //nolint:ireturn // fts5.TokenizerConstructor, whose type this must have, returns the interface
	if len(args) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrArguments, strings.Join(args, " "))
	}
	return fts5Tokenizer{}, nil
}

// fts5Tokenizer passes the tokens of a text to FTS5.
type fts5Tokenizer struct{}

// Tokenize passes FTS5 the tokens of text: a query's when flags say the
// text is a query, else a document's.
func (fts5Tokenizer) Tokenize(flags fts5.TokenizeFlag, text, _ string, xToken fts5.TokenCallback) error {
	m := document
	if flags&fts5.TOKENIZE_QUERY != 0 {
		m = query
	}
	return tokenize(text, m, func(tok Token) error {
		var tflags fts5.TokenFlag
		if tok.Colocated == SamePosition {
			tflags = fts5.TOKEN_COLOCATED
		}
		return xToken(tflags, tok.Text, tok.Start, tok.End)
	})
}
