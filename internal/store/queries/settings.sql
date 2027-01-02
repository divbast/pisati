-- name: SiteSettings :one
-- SiteSettings returns the site's settings, from their one row.
SELECT signup_mode, invite_makers, blogs_per_account, default_visibility FROM site_settings WHERE id = 1;

-- name: SetSiteSettings :execrows
-- SetSiteSettings replaces the site's settings, and returns how many rows
-- it changed: 1, as the migration makes the one row.
-- The site's own settings changed when the sign-up mode did, which the
-- landing page offers, so changed_at moves then and only then, and never
-- back.
UPDATE site_settings
SET changed_at = CASE WHEN signup_mode <> sqlc.arg(signup_mode) THEN max(changed_at, CAST(sqlc.arg(changed_at) AS INTEGER))
        ELSE changed_at END,
    signup_mode = sqlc.arg(signup_mode), invite_makers = sqlc.arg(invite_makers)
WHERE id = 1;

-- name: SetBlogSiteSettings :execrows
-- SetBlogSiteSettings replaces the site's settings for blogs: how many an
-- account may have, and the visibility a new one starts with. It returns
-- how many rows it changed: 1, as the migration makes the one row.
UPDATE site_settings SET blogs_per_account = ?, default_visibility = ? WHERE id = 1;

-- name: SiteReading :one
-- SiteReading returns the site's own settings for reading: its name and
-- description, its three switches, each 0 or 1, and when any of them last
-- changed.
SELECT site_name, site_description, reader, chorus, members_only, changed_at FROM site_settings WHERE id = 1;

-- name: SetSiteReading :execrows
-- SetSiteReading replaces the site's own settings for reading, and when
-- they changed, never moving that back, and returns how many rows it
-- changed: 1, as the migration makes the one row.
UPDATE site_settings
SET site_name = sqlc.arg(site_name), site_description = sqlc.arg(site_description), reader = sqlc.arg(reader),
    chorus = sqlc.arg(chorus), members_only = sqlc.arg(members_only),
    changed_at = max(changed_at, sqlc.arg(changed_at))
WHERE id = 1;

-- name: SiteAPI :one
-- SiteAPI returns the site's switch for the API, 0 or 1.
SELECT api FROM site_settings WHERE id = 1;

-- name: SetSiteAPI :exec
-- SetSiteAPI sets the site's switch for the API. No page lists what it
-- changes, so changed_at stays.
UPDATE site_settings SET api = ? WHERE id = 1;

-- name: SiteApps :one
SELECT apps FROM site_settings WHERE id = 1;

-- name: SetSiteApps :exec
UPDATE site_settings SET apps = sqlc.arg(apps), changed_at = max(changed_at, sqlc.arg(changed_at)) WHERE id = 1;

-- name: SiteChanged :exec
-- SiteChanged records that what the site's own pages list changed at
-- changed_at: a blog joined or left them with no post of its own
-- changing, as when its visibility or its writer's state changes. It
-- never moves changed_at back.
UPDATE site_settings SET changed_at = max(changed_at, sqlc.arg(changed_at)) WHERE id = 1;

-- name: CountAccountsAndBlogs :one
-- CountAccountsAndBlogs returns how many accounts and how many blogs the
-- database holds, in any state, as pisati serve counts them once as it
-- starts.
SELECT (SELECT count(*) FROM users) AS accounts, (SELECT count(*) FROM blogs) AS blogs;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
