// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// recordTags replaces the tags the post id, in state, records, in the
// blog blog, through q: its public revision's when it is published, and
// otherwise its newest revision's, none for a post with no revision.
func recordTags(ctx context.Context, q *storedb.Queries, id, blog int64, state post.State) error {
	var tags string
	var err error
	if _, published := state.(post.Published); published {
		var r storedb.RevisionOfRoleRow
		r, err = q.RevisionOfRole(ctx, storedb.RevisionOfRoleParams{PostID: id, Role: post.RolePublic.String()})
		tags = r.Tags
	} else {
		var r storedb.NewestRevisionRow
		r, err = q.NewestRevision(ctx, id)
		tags = r.Tags
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		tags = "[]"
	case err != nil:
		return fmt.Errorf("a post's revision cannot be read from the database: %w", err)
	}
	return storeTags(ctx, q, id, blog, tags)
}

// storeTags replaces the tags the post id records, in the blog blog,
// through q, with tags, as a revision holds them: each once by its key, as
// first written.
func storeTags(ctx context.Context, q *storedb.Queries, id, blog int64, tags string) error {
	var written []string
	if err := json.Unmarshal([]byte(tags), &written); err != nil {
		return fmt.Errorf("a revision's tags in the database cannot be read: %w", err)
	}
	if err := q.DeleteTags(ctx, id); err != nil {
		return fmt.Errorf("a post's tags cannot be deleted from the database: %w", err)
	}
	seen := make(map[string]bool, len(written))
	for _, w := range written {
		key := render.TagKey(w)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if err := q.InsertTag(ctx, storedb.InsertTagParams{PostID: id, BlogID: blog, TagKey: key, Written: w}); err != nil {
			return fmt.Errorf("a post's tag cannot be stored in the database: %w", err)
		}
	}
	return nil
}
