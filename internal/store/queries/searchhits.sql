-- name: SearchHitsOf :many
-- SearchHitsOf returns what a page of search results shows of each of
-- the posts ids that has a search document for audience: the post's ID,
-- public ID, kind, state, slug and dates; the document's title; for the
-- writer's documents, the display title of the post's newest revision,
-- empty for none, and empty for the public ones, as a reader may never
-- have been shown it; and its blog's ID, name, title and time zone. A
-- post with no such document, as one deleted or unpublished since the
-- search, has no row.
SELECT p.id, p.public_id, p.kind, p.state, p.slug, p.writer_date, p.scheduled_at, p.first_public_at, d.title,
    CAST(CASE WHEN d.audience = 'writer' THEN coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') ELSE '' END AS TEXT) AS newest_display_title,
    b.id AS blog_id, b.name AS blog_name, b.title AS blog_title, b.time_zone
FROM search_docs AS d
JOIN posts AS p ON p.id = d.post_id
JOIN blogs AS b ON b.id = p.blog_id
WHERE d.audience = sqlc.arg(audience) AND d.post_id IN (sqlc.slice(ids));

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
