-- name: SearchHitsOf :many
-- SearchHitsOf returns what a page of search results shows of each of
-- the posts ids that has a search document for audience: the post's ID,
-- public ID, kind, state, slug and dates; the document's title; for the
-- writer's documents, the display title of the post's newest revision,
-- empty for none, and empty for the public ones, as a reader may never
-- have been shown it; the language and direction of what the document
-- was written from, the working copy's for the writer's and the public
-- revision's for the public ones; its blog's ID, name, title and time
-- zone; and, for the public ones alone, the public revision's summary
-- and when it was saved or its render last drawn again, empty and 0 for
-- the writer's. A
-- post with no such document, as one deleted or unpublished since the
-- search, has no row.
SELECT p.id, p.public_id, p.kind, p.state, p.slug, p.writer_date, p.scheduled_at, p.first_public_at, d.title,
    CAST(CASE WHEN d.audience = 'writer' THEN coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') ELSE '' END AS TEXT) AS newest_display_title,
    CAST(CASE WHEN d.audience = 'writer' THEN p.lang ELSE coalesce(pr.lang, p.lang) END AS TEXT) AS lang,
    CAST(CASE WHEN d.audience = 'writer' THEN p.dir ELSE coalesce(pr.dir, p.dir) END AS TEXT) AS dir,
    b.id AS blog_id, b.name AS blog_name, b.title AS blog_title, b.time_zone,
    CAST(CASE WHEN d.audience = 'writer' THEN '' ELSE coalesce(pr.summary, '') END AS TEXT) AS summary,
    CAST(CASE WHEN d.audience = 'writer' THEN 0 ELSE coalesce(max(pr.saved_at, pr.rendered_at), 0) END AS INTEGER)
        AS public_changed_at
FROM search_docs AS d
JOIN posts AS p ON p.id = d.post_id
JOIN blogs AS b ON b.id = p.blog_id
LEFT JOIN revisions AS pr ON pr.post_id = p.id AND pr.role = 'public'
WHERE d.audience = sqlc.arg(audience) AND d.post_id IN (sqlc.slice(ids));

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
