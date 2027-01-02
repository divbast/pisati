-- name: InsertUsernameTombstone :exec
-- InsertUsernameTombstone keeps username, the name of an account being
-- deleted, as a tombstone, so that no account takes it again. The account's
-- deletion, DeleteUser, and this run in one transaction.
INSERT INTO username_tombstones (username) VALUES (?);

-- name: InsertBlogTombstone :exec
-- InsertBlogTombstone records that the account user_id deleted its blog
-- name, whose tombstone InsertUsernameTombstone keeps, in the deletion's
-- transaction.
INSERT INTO blog_tombstones (user_id, name) VALUES (?, ?);

-- name: InsertBlogNameTombstones :exec
-- InsertBlogNameTombstones keeps the name of every blog of the account
-- user_id, which is being deleted, as a tombstone, so that no account or
-- blog takes it again. Its own blog's name is its username, which
-- InsertUsernameTombstone keeps already: a name kept already is left as
-- it is. It runs before DeleteUser, which deletes the blogs, in its
-- transaction.
INSERT INTO username_tombstones (username)
SELECT name FROM blogs WHERE user_id = ?
ON CONFLICT (username) DO NOTHING;

-- name: BlogTombstonesOf :many
-- BlogTombstonesOf returns the name of each blog the account user_id
-- deleted, in order.
SELECT name FROM blog_tombstones WHERE user_id = ? ORDER BY name;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
