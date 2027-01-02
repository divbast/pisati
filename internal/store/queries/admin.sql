-- name: InsertAdminHistory :exec
-- InsertAdminHistory stores one entry of the panel's history.
INSERT INTO admin_history (
    at, by_kind, by_user, by_public, kind, target_kind, target_user, target_blog, target_public, target_name,
    old_value, new_value, reason
)
VALUES (
    sqlc.arg(at), sqlc.arg(by_kind), sqlc.narg(by_user), sqlc.narg(by_public), sqlc.arg(kind), sqlc.arg(target_kind),
    sqlc.narg(target_user), sqlc.narg(target_blog), sqlc.narg(target_public), sqlc.narg(target_name),
    sqlc.narg(old_value), sqlc.narg(new_value), sqlc.narg(reason)
);

-- name: AdminHistoryBefore :many
-- AdminHistoryBefore returns at most batch of the history's entries whose
-- IDs come before before, the newest first, each with the username of
-- the admin who made it, NULL for the command line and once the account
-- is gone.
SELECT h.id, h.at, h.by_kind, u.username AS by_username, h.by_public, h.kind, h.target_kind,
    h.target_user IS NOT NULL AS user_exists, h.target_blog IS NOT NULL AS blog_exists, h.target_public, h.target_name,
    h.old_value, h.new_value, h.reason
FROM admin_history AS h
LEFT JOIN users AS u ON u.id = h.by_user
WHERE h.id < sqlc.arg(before)
ORDER BY h.id DESC
LIMIT sqlc.arg(batch);

-- name: SweepAdminHistory :execrows
-- SweepAdminHistory deletes at most batch of the history's entries made
-- before before, the oldest first, and returns how many it deleted.
DELETE FROM admin_history
WHERE id IN (
    SELECT old.id FROM admin_history AS old
    WHERE old.at < sqlc.arg(before)
    ORDER BY old.at
    LIMIT sqlc.arg(batch)
);

-- name: BlogByName :one
-- BlogByName returns the blog named name, as an admin names one: its ID,
-- public ID, writer and standing.
SELECT id, public_id, user_id, name, standing FROM blogs WHERE name = ?;

-- name: SetBlogStanding :execrows
-- SetBlogStanding gives the blog id the standing standing, with the
-- reason its writer is shown, empty for none, and when it changed, and
-- returns how many rows it changed: 1, or 0 when there is no such blog.
UPDATE blogs SET standing = sqlc.arg(standing), standing_reason = sqlc.arg(reason), standing_at = sqlc.arg(at)
WHERE id = sqlc.arg(id);

-- name: BlogsHeld :one
-- BlogsHeld returns what keeps the account id from making a new blog:
-- own, its own block, 1 once one of its blogs was deleted while
-- suspended; and suspended, 1 while one of its blogs is suspended.
SELECT u.blogs_held AS own, CAST(EXISTS (
    SELECT 1 FROM blogs AS b WHERE b.user_id = u.id AND b.standing = 'suspended'
) AS INTEGER) AS suspended
FROM users AS u
WHERE u.id = ?;

-- name: SetBlogsHeld :exec
-- SetBlogsHeld sets the account id's own block on new blogs to held, 1
-- or 0.
UPDATE users SET blogs_held = sqlc.arg(held) WHERE id = sqlc.arg(id);

-- name: PanelCounts :one
-- PanelCounts returns what the panel's overview counts: the applications
-- waiting, the open reports, the accounts and blogs in any state, and
-- the published posts, not pages.
SELECT
    (SELECT count(*) FROM users AS a WHERE a.state = 'pending' AND a.enrolled_at IS NOT NULL) AS signups,
    (SELECT count(*) FROM fed_reports AS r WHERE r.state = 'open') AS open_reports,
    (SELECT count(*) FROM users AS u) AS accounts,
    (SELECT count(*) FROM blogs AS b) AS blogs,
    (SELECT count(*) FROM posts AS p WHERE p.state = 'published' AND p.kind = 'post') AS published;

-- name: PanelAccounts :many
-- PanelAccounts returns at most batch of the accounts whose usernames
-- come after after, in the order of their usernames: each one's
-- username, role, state and when it was made. A role or state that is
-- empty matches every account.
SELECT username, role, state, created_at FROM users
WHERE username > sqlc.arg(after)
    AND (CAST(sqlc.arg(role) AS TEXT) = '' OR role = sqlc.arg(role))
    AND (CAST(sqlc.arg(state) AS TEXT) = '' OR state = sqlc.arg(state))
ORDER BY username
LIMIT sqlc.arg(batch);

-- name: PanelAccount :one
-- PanelAccount returns the account named username as AccountByUsername
-- does, with how it was made and its own block on new blogs.
SELECT
    u.id, u.public_id, u.username, u.role, u.state, u.created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp,
    u.origin, u.blogs_held
FROM users AS u
WHERE u.username = sqlc.arg(username);

-- name: PanelBlogs :many
-- PanelBlogs returns at most batch of the blogs whose names come after
-- after, in the order of their names: each one's name; its title, empty
-- for a private blog; its visibility and standing; and how many of its
-- posts, not pages, are published, drafts and scheduled.
SELECT b.name, CAST(CASE WHEN b.visibility = 'private' THEN '' ELSE b.title END AS TEXT) AS title, b.visibility,
    b.standing,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'published') AS published,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'draft') AS drafts,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'scheduled') AS scheduled
FROM blogs AS b
WHERE b.name > sqlc.arg(after)
ORDER BY b.name
LIMIT sqlc.arg(batch);

-- name: PanelBlogsOf :many
-- PanelBlogsOf returns the blogs of the account user_id as PanelBlogs
-- returns each, in the order of their names.
SELECT b.name, CAST(CASE WHEN b.visibility = 'private' THEN '' ELSE b.title END AS TEXT) AS title, b.visibility,
    b.standing,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'published') AS published,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'draft') AS drafts,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'scheduled') AS scheduled
FROM blogs AS b
WHERE b.user_id = ?
ORDER BY b.name;

-- name: PanelBlog :one
-- PanelBlog returns the blog named name as PanelBlogs returns each, with
-- its row, the username of its writer, and the reason its writer is
-- shown for its standing.
SELECT b.id, b.name, CAST(CASE WHEN b.visibility = 'private' THEN '' ELSE b.title END AS TEXT) AS title, b.visibility,
    b.standing, b.standing_reason, u.username AS owner,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'published') AS published,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'draft') AS drafts,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'scheduled') AS scheduled
FROM blogs AS b
JOIN users AS u ON u.id = b.user_id
WHERE b.name = ?;

-- name: PanelPublishedBefore :many
-- PanelPublishedBefore returns at most batch of the published posts, not
-- pages, of the blog blog_id whose rows come before before, the newest
-- made first: each one's row, public ID, and the title and the title
-- drawn from its text of the copy its readers see.
SELECT p.id, p.public_id, v.title, v.display_title
FROM posts AS p
JOIN revisions AS v ON v.post_id = p.id AND v.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.id < sqlc.arg(before) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.id DESC
LIMIT sqlc.arg(batch);

-- name: PanelPost :one
-- PanelPost returns what decides whether an admin may read the post
-- public_id, a post or a page: its row and state, and its blog's name,
-- public ID, visibility and standing.
SELECT p.id, p.state, b.name, b.public_id AS blog_public_id, b.visibility, b.standing
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
WHERE p.public_id = ?;

-- name: PanelBlockCount :one
-- PanelBlockCount returns how many follows the accounts of a domain and
-- its subdomains hold: the followers a block of the domain removes.
-- key_from and key_to are as for DeleteFollowersOfDomain.
SELECT count(*) FROM remote_actors AS a
JOIN followers AS f ON f.actor_id = a.id
WHERE a.host_key >= sqlc.arg(key_from) AND a.host_key < sqlc.arg(key_to);

-- name: SearchAccountsByName :many
-- SearchAccountsByName returns at most batch of the accounts whose
-- usernames match the LIKE pattern pattern, in the order of their
-- usernames, as PanelAccounts returns each. The caller escapes what it
-- searches for with a backslash and puts a % at each end; LIKE is blind
-- to case in ASCII, as usernames are. like() is LIKE's function form,
-- which sqlc reads where it refuses a second ESCAPE.
SELECT username, role, state, created_at FROM users
WHERE like(sqlc.arg(pattern), username, '\')
ORDER BY username
LIMIT sqlc.arg(batch);

-- name: SearchAccountByAddress :one
-- SearchAccountByAddress returns the account whose confirmed address has
-- the keyed hash lookup, as PanelAccounts returns each: no row for none.
SELECT u.username, u.role, u.state, u.created_at FROM account_addresses AS a
JOIN users AS u ON u.id = a.user_id
WHERE a.lookup = ?;

-- name: SearchBlogsByName :many
-- SearchBlogsByName returns at most batch of the blogs whose names match
-- the LIKE pattern pattern, or whose titles do when the blog is not
-- private, in the order of their names, as PanelBlogs returns each.
-- pattern is made as for SearchAccountsByName.
SELECT b.name, CAST(CASE WHEN b.visibility = 'private' THEN '' ELSE b.title END AS TEXT) AS title, b.visibility,
    b.standing,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'published') AS published,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'draft') AS drafts,
    (SELECT count(*) FROM posts AS p WHERE p.blog_id = b.id AND p.kind = 'post' AND p.state = 'scheduled') AS scheduled
FROM blogs AS b
WHERE like(sqlc.arg(pattern), b.name, '\')
    OR b.visibility <> 'private' AND like(sqlc.arg(pattern), b.title, '\')
ORDER BY b.name
LIMIT sqlc.arg(batch);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
