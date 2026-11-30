-- name: SiteSettings :one
-- SiteSettings returns the site's settings, from their one row.
SELECT signup_mode, invite_makers, blogs_per_account, default_visibility FROM site_settings WHERE id = 1;

-- name: SetSiteSettings :execrows
-- SetSiteSettings replaces the site's settings, and returns how many rows
-- it changed: 1, as the migration makes the one row.
UPDATE site_settings SET signup_mode = ?, invite_makers = ? WHERE id = 1;

-- name: SetBlogSiteSettings :execrows
-- SetBlogSiteSettings replaces the site's settings for blogs: how many an
-- account may have, and the visibility a new one starts with. It returns
-- how many rows it changed: 1, as the migration makes the one row.
UPDATE site_settings SET blogs_per_account = ?, default_visibility = ? WHERE id = 1;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
