// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/core/search"
	"github.com/divbast/pisati/internal/store/storedb"
)

// audience is whose search reads a search document, as search_docs spells
// it.
type audience string

// The audiences.
const (
	// audiencePublic is a post's public revision, which readers search.
	audiencePublic audience = "public"
	// audienceWriter is a post's working copy, which its writer searches.
	audienceWriter audience = "writer"
)

// indexPublic writes, through q, the public search document of the post
// postID from its public revision: the title readers see, its own or
// else its display title; its tags as written, joined by spaces; and the
// plain text of its text, r's core renderer's Text, in its blog's maths
// switch; each through search.Clean. It deletes the document when the
// post has no public revision. Every change to a post's public revision
// or its blog calls it in that change's transaction, so that a reader's
// search never finds what the post's page no longer shows.
func indexPublic(ctx context.Context, q *storedb.Queries, r *Renderer, postID int64) error {
	row, err := q.PublicSearchText(ctx, postID)
	if errors.Is(err, sql.ErrNoRows) {
		return deleteDoc(ctx, q, postID, audiencePublic)
	}
	if err != nil {
		return fmt.Errorf("a post's public revision cannot be read from the database to index it: %w", err)
	}
	var written []string
	if err := json.Unmarshal([]byte(row.Tags), &written); err != nil {
		return fmt.Errorf("a revision's tags in the database cannot be read: %w", err)
	}
	body, err := r.plainText(row.Body, row.Font, row.Maths)
	if err != nil {
		return err
	}
	return writeDoc(ctx, q, storedb.UpsertSearchDocParams{
		PostID: postID, BlogID: row.BlogID, Audience: string(audiencePublic), Title: titleOr(row.Title, row.DisplayTitle),
		Tags: strings.Join(written, " "), Body: body,
	})
}

// indexWriter writes, through q, the writer's search document of the post
// postID from its working copy: its title as typed and the plain text of
// its text, as indexPublic takes it, with no tags, as the working copy
// records none apart from its text. It reports false, writing nothing,
// for a post that is gone, whose documents went with it.
func indexWriter(ctx context.Context, q *storedb.Queries, r *Renderer, postID int64) (bool, error) {
	row, err := q.WriterSearchText(ctx, postID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("a post's working copy cannot be read from the database to index it: %w", err)
	}
	body, err := r.plainText(row.Body, row.Font, row.Maths)
	if err != nil {
		return false, err
	}
	return true, writeDoc(ctx, q, storedb.UpsertSearchDocParams{
		PostID: postID, BlogID: row.BlogID, Audience: string(audienceWriter), Title: row.Title, Body: body,
	})
}

// writeDoc writes the search document d, each of its texts through
// search.Clean, so that it holds no line break, no control character and
// neither of the marks a snippet puts around a match.
func writeDoc(ctx context.Context, q *storedb.Queries, d storedb.UpsertSearchDocParams) error {
	d.Title, d.Tags, d.Body = search.Clean(d.Title), search.Clean(d.Tags), search.Clean(d.Body)
	if err := q.UpsertSearchDoc(ctx, d); err != nil {
		return fmt.Errorf("a post's %s search document cannot be written to the database: %w", d.Audience, err)
	}
	return nil
}

// deleteDoc deletes the search document of the post postID for a, if it
// has one.
func deleteDoc(ctx context.Context, q *storedb.Queries, postID int64, a audience) error {
	if err := q.DeleteSearchDoc(ctx, storedb.DeleteSearchDocParams{PostID: postID, Audience: string(a)}); err != nil {
		return fmt.Errorf("a post's %s search document cannot be deleted from the database: %w", a, err)
	}
	return nil
}

// plainText returns the plain text of body, in the font named font, in a
// blog whose maths column is maths, as the core renderer's Text gives it
// for a search index.
func (r *Renderer) plainText(body, font string, maths int64) (string, error) {
	f, ok := render.ParseFont(font)
	if !ok {
		return "", errors.New("a post in the database has a font this Pisati never writes")
	}
	sw := render.MathsOff
	if maths == 1 {
		sw = render.MathsOn
	}
	text, err := r.core.Text(body, f, sw)
	if err != nil {
		return "", fmt.Errorf("a post's plain text cannot be taken from its text: %w", err)
	}
	return text, nil
}
