-- name: SitemapCount :one
-- SitemapCount returns how many addresses the sitemap lists: one for each
-- public blog in normal standing of an active account, and one for each
-- published post and page of such a blog.
SELECT CAST((
    SELECT count(*) FROM blogs AS b CROSS JOIN users AS u ON u.id = b.user_id
    WHERE b.visibility = 'public' AND b.standing = 'normal' AND u.state = 'active'
) + (
    SELECT count(*) FROM blogs AS b
    CROSS JOIN users AS u ON u.id = b.user_id
    CROSS JOIN posts AS p ON p.blog_id = b.id
    WHERE b.visibility = 'public' AND b.standing = 'normal' AND u.state = 'active' AND p.state = 'published'
) AS INTEGER) AS total;

-- name: SitemapEntries :many
-- SitemapEntries returns at most most of the sitemap's addresses, after
-- the first skip, in the order the sitemap lists them: each public blog in
-- normal standing of an active account, by its ID, its home first, its
-- post_id 0 and its slug empty, then its published posts and pages, by
-- their IDs. Each row holds the blog's name, visibility, standing and
-- writer's state, and when the address last changed in public: a post's
-- public revision saved, and a home's blog changed or its newest public
-- revision of a post saved.
SELECT e.blog_id, e.blog_name, e.visibility, e.standing, e.writer_state, e.post_id, e.slug, e.changed_at
FROM (
    SELECT b.id AS blog_id, b.name AS blog_name, b.visibility, b.standing, u.state AS writer_state,
        CAST(0 AS INTEGER) AS post_id, CAST('' AS TEXT) AS slug, CAST(max(b.changed_at, coalesce((
            SELECT max(r.saved_at) FROM posts AS p
            CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
            WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'published'
        ), 0)) AS INTEGER) AS changed_at
    FROM blogs AS b
    CROSS JOIN users AS u ON u.id = b.user_id
    WHERE b.visibility = 'public' AND b.standing = 'normal' AND u.state = 'active'
    UNION ALL
    SELECT b.id, b.name, b.visibility, b.standing, u.state, p.id, p.slug, r.saved_at
    FROM blogs AS b
    CROSS JOIN users AS u ON u.id = b.user_id
    CROSS JOIN posts AS p ON p.blog_id = b.id
    CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
    WHERE b.visibility = 'public' AND b.standing = 'normal' AND u.state = 'active' AND p.state = 'published'
) AS e
ORDER BY e.blog_id, e.post_id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
