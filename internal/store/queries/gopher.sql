-- name: GopherBlogs :many
-- GopherBlogs returns at most most of the blogs Gopher lists, after the
-- first skip: each public blog in normal standing of an active account
-- whose Gopher switch is on, A to Z by title ignoring case, which folds
-- ASCII letters alone, then by ID. Each row holds the blog's name,
-- title, description as its writer wrote it, and language, and when what
-- readers see of it last changed, as its own menu has it: the blog
-- itself, or the newest public revision of its published posts and
-- pages saved or drawn again. It walks blogs_for_gopher in its order, so
-- that no page sorts every blog.
SELECT b.name, b.title, b.description, b.lang, CAST(max(b.changed_at, coalesce((
    SELECT max(max(r.saved_at, r.rendered_at)) FROM posts AS p
    CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
    WHERE p.blog_id = b.id AND p.kind IN ('post', 'page') AND p.state = 'published'
), 0)) AS INTEGER) AS changed_at
FROM blogs AS b INDEXED BY blogs_for_gopher
CROSS JOIN users AS u ON u.id = b.user_id
WHERE b.visibility = 'public' AND b.gopher_on = 1 AND b.standing = 'normal' AND u.state = 'active'
ORDER BY b.title COLLATE NOCASE, b.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: GopherTags :many
-- GopherTags returns at most most of the tags of the published posts,
-- not pages, of the blog blog_id, after the first skip, by key: each
-- key, how many of them have it, when the newest public revision of
-- them was saved or its render last drawn again, and the tag as the post
-- of that revision writes it: SQLite takes a bare column from the row
-- that the query's one max() picks.
SELECT t.tag_key, count(*) AS posts, CAST(max(max(r.saved_at, r.rendered_at)) AS INTEGER) AS changed_at, t.written
FROM post_tags AS t
CROSS JOIN posts AS p ON p.id = t.post_id
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE t.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
GROUP BY t.tag_key
ORDER BY t.tag_key
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
