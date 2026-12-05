-- name: UpsertSearchDoc :exec
-- UpsertSearchDoc writes the search document of the post post_id, in the
-- blog blog_id, for audience: its title, tags and body, plain text with
-- no control character. The triggers on search_docs write both indexes.
INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (post_id, audience) DO UPDATE SET
    blog_id = excluded.blog_id, title = excluded.title, tags = excluded.tags, body = excluded.body;

-- name: DeleteSearchDoc :exec
-- DeleteSearchDoc deletes the search document of the post post_id for
-- audience, and its entries in both indexes, if it has one.
DELETE FROM search_docs WHERE post_id = ? AND audience = ?;

-- name: PublicSearchText :one
-- PublicSearchText returns what the public search document of the post
-- id is written from: its blog, its public revision's title, display
-- title, tags, text and font, and its blog's maths switch; no row when
-- it has no public revision.
SELECT p.blog_id, r.title, r.display_title, r.tags, r.body, r.font, b.maths
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
JOIN blogs AS b ON b.id = p.blog_id
WHERE p.id = sqlc.arg(id);

-- name: WriterSearchText :one
-- WriterSearchText returns what the writer's search document of the post
-- id is written from: its blog, its working copy's title, text and font,
-- and its blog's maths switch; no row when the post is gone.
SELECT p.blog_id, p.title, p.body, p.font, b.maths
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
WHERE p.id = sqlc.arg(id);

-- name: PostIDsFrom :many
-- PostIDsFrom returns, in order, at most most of the IDs of the posts
-- above after, of every blog, for a job that writes every post's search
-- documents again a batch at a time.
SELECT id FROM posts WHERE id > sqlc.arg(after) ORDER BY id LIMIT sqlc.arg(most);

-- name: SearchState :one
-- SearchState returns the versions of the tokenizer and of the plain text
-- the indexes were made with; 0 is none yet.
SELECT tokenizer_version, text_version FROM search_state WHERE id = 1;

-- name: SetSearchState :exec
-- SetSearchState records the versions of the tokenizer and of the plain
-- text the indexes are made with now.
UPDATE search_state SET tokenizer_version = ?, text_version = ? WHERE id = 1;

-- name: RebuildSearchWords :exec
-- RebuildSearchWords makes the words index again from search_docs, as a
-- new version of the tokenizer cuts the text.
INSERT INTO search_words (search_words) VALUES ('rebuild');

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
